// Package outproxy is the proxy an instance on the restricted network reaches
// customers' panels through: it authenticates the instance, picks the edge the
// instance is tied to and asks that edge for the connection (SPEC-FLEET.md,
// "Requests out"). It never connects anywhere itself, so there is no direct
// way to fall back to, but for the panels the operator listed as standing on
// this very server (Here), which an edge refuses to reach.
package outproxy

import (
	"bufio"
	"context"
	"crypto/hmac"
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	productv1 "github.com/mrjvadi/platform-contracts/product/v1"

	"github.com/mrjvadi/edge/internal/exit"
	"github.com/mrjvadi/edge/internal/relay"
)

// Route is where one instance's connections leave.
type Route struct {
	// Address is what panels see; Stay is the owner's choice to keep it.
	Address string
	Stay    bool
	// Dial connects to the edge's exit, or is nil while no edge serves the
	// instance.
	Dial func(ctx context.Context) (net.Conn, error)
	// Deny and DenyDomain are the platform's own, sent to the edge.
	Deny, DenyDomain string
	// Used counts one connection made.
	Used func()
}

// Routes knows the instances' ties.
type Routes interface {
	// Route is false for an instance that has none.
	Route(instance string) (Route, bool)
	// Stay passes an instance's choice to the registry.
	Stay(ctx context.Context, instance string, stay bool) error
}

// Info is what an instance is told about its way out (GET /exit).
type Info struct {
	Address string `json:"address"`
	Stay    bool   `json:"stay"`
	Up      bool   `json:"up"`
}

const (
	connections = 32             // per instance
	dailyBytes  = int64(1) << 30 // per instance
	openTimeout = 15 * time.Second
	// reachTimeout bounds reaching the edge itself. It is well under what an
	// instance waits for a panel, so a silent edge is answered as "no outgoing
	// server" and not taken for a panel that does not answer.
	reachTimeout = 4 * time.Second
)

// Proxy is the handler.
type Proxy struct {
	key    []byte
	routes Routes
	log    *slog.Logger
	now    func() time.Time
	here   *Here

	mu    sync.Mutex
	day   string
	usage map[string]*usage
}

type usage struct {
	open  int
	bytes int64
}

// New builds the proxy; key is the secret instances' passwords come from.
func New(key []byte, routes Routes, here *Here, log *slog.Logger) *Proxy {
	return &Proxy{key: key, routes: routes, here: here, log: log, now: time.Now, usage: map[string]*usage{}}
}

// instance is who is asking, or "" when the credential is wrong.
func (p *Proxy) instance(r *http.Request) string {
	raw, ok := strings.CutPrefix(r.Header.Get("Proxy-Authorization"), "Basic ")
	if !ok {
		return ""
	}
	pair, err := base64.StdEncoding.DecodeString(raw)
	if err != nil {
		return ""
	}
	// Instance ids hold a colon and passwords never do: split at the last one.
	i := strings.LastIndexByte(string(pair), ':')
	if i <= 0 {
		return ""
	}
	name, password := string(pair)[:i], string(pair)[i+1:]
	if !hmac.Equal([]byte(password), []byte(productv1.OutgoingPassword(p.key, name))) {
		return ""
	}
	return name
}

func (p *Proxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	inst := p.instance(r)
	if inst == "" {
		w.Header().Set("Proxy-Authenticate", "Basic")
		http.Error(w, "unauthorized", http.StatusProxyAuthRequired)
		return
	}
	switch {
	case r.Method == http.MethodConnect:
		p.connect(w, r, inst)
	case r.URL.Path == "/exit" && !r.URL.IsAbs() && r.Method == http.MethodGet:
		p.info(w, r, inst)
	case r.URL.Path == "/exit" && !r.URL.IsAbs() && r.Method == http.MethodPost:
		p.stay(w, r, inst)
	default:
		http.Error(w, "forbidden", http.StatusForbidden)
	}
}

func (p *Proxy) info(w http.ResponseWriter, r *http.Request, inst string) {
	route, ok := p.routes.Route(inst)
	if !ok {
		refuse(w)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(Info{Address: route.Address, Stay: route.Stay, Up: reachable(r.Context(), route)})
}

// reach opens a connection to the edge's way out.
func reach(ctx context.Context, route Route) (net.Conn, error) {
	ctx, cancel := context.WithTimeout(ctx, reachTimeout)
	defer cancel()
	return route.Dial(ctx)
}

// reachable asks the edge now: a tunnel is thought alive for minutes after its
// other end is gone.
func reachable(ctx context.Context, route Route) bool {
	if route.Dial == nil {
		return false
	}
	conn, err := reach(ctx, route)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

func (p *Proxy) stay(w http.ResponseWriter, r *http.Request, inst string) {
	var in struct {
		Stay bool `json:"stay"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 256)).Decode(&in); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	if err := p.routes.Stay(r.Context(), inst, in.Stay); err != nil {
		p.log.Warn("an instance's choice was not saved", "instance", inst, "err", err)
		http.Error(w, "unavailable", http.StatusBadGateway)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func refuse(w http.ResponseWriter) {
	w.Header().Set(productv1.HeaderOutgoingReason, productv1.OutgoingNoExit)
	http.Error(w, "no outgoing server", http.StatusServiceUnavailable)
}

// take opens one connection in the instance's allowance.
func (p *Proxy) take(inst string) (*usage, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if day := p.now().UTC().Format(time.DateOnly); day != p.day {
		p.day = day
		for _, u := range p.usage {
			u.bytes = 0
		}
	}
	u := p.usage[inst]
	if u == nil {
		u = &usage{}
		p.usage[inst] = u
	}
	if u.open >= connections || u.bytes >= dailyBytes {
		return nil, false
	}
	u.open++
	return u, true
}

func (p *Proxy) done(u *usage) {
	p.mu.Lock()
	defer p.mu.Unlock()
	u.open--
}

func (p *Proxy) count(u *usage) func(int) bool {
	return func(n int) bool {
		p.mu.Lock()
		defer p.mu.Unlock()
		u.bytes += int64(n)
		return u.bytes < dailyBytes
	}
}

func (p *Proxy) connect(w http.ResponseWriter, r *http.Request, inst string) {
	route, ok := p.routes.Route(inst)
	here := p.here.has(inst, r.Host)
	if !ok || (route.Dial == nil && !here) {
		refuse(w)
		return
	}
	u, ok := p.take(inst)
	if !ok {
		p.log.Warn("an instance is at its limit", "instance", inst)
		http.Error(w, "too many", http.StatusTooManyRequests)
		return
	}
	defer p.done(u)
	limits := relay.Limits{Idle: relay.DefaultIdle, Max: relay.DefaultMax, Count: p.count(u)}
	if here {
		conn, err := p.here.dial(r.Context(), r.Host)
		if err != nil {
			http.Error(w, http.StatusText(http.StatusBadGateway), http.StatusBadGateway)
			return
		}
		relay.Serve(w, conn, nil, limits)
		return
	}
	conn, from, status := p.open(r.Context(), route, r.Host)
	switch status {
	case http.StatusOK:
	case 0:
		refuse(w)
		return
	default:
		http.Error(w, http.StatusText(status), status)
		return
	}
	route.Used()
	relay.Serve(w, conn, from, limits)
}

// open asks the edge for a connection to host. The status is 0 when the edge
// itself did not answer.
func (p *Proxy) open(ctx context.Context, route Route, host string) (net.Conn, io.Reader, int) {
	ctx, cancel := context.WithTimeout(ctx, openTimeout)
	defer cancel()
	conn, err := reach(ctx, route)
	if err != nil {
		return nil, nil, 0
	}
	req := &http.Request{Method: http.MethodConnect, URL: &url.URL{Opaque: host}, Host: host, Header: http.Header{}}
	req.Header.Set(exit.HeaderDeny, route.Deny)
	req.Header.Set(exit.HeaderDenyDomain, route.DenyDomain)
	deadline, _ := ctx.Deadline()
	_ = conn.SetDeadline(deadline)
	br := bufio.NewReader(conn)
	if err := req.Write(conn); err == nil {
		res, rerr := http.ReadResponse(br, req)
		if rerr == nil && res.StatusCode == http.StatusOK {
			_ = conn.SetDeadline(time.Time{})
			return conn, br, http.StatusOK
		}
		if rerr == nil {
			_ = conn.Close()
			return nil, nil, res.StatusCode
		}
	}
	_ = conn.Close()
	return nil, nil, 0
}
