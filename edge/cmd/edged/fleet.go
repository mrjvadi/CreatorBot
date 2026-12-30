package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"

	"github.com/mrjvadi/edge/internal/proxy"
	"github.com/mrjvadi/edge/internal/tunnel"
)

// The edges edged serves are creator's list: asked on a timer and when
// creator says it changed, and kept on disk so a restart while creator is
// away serves the same ones.

// registry is what edged asks creator.
type registry interface {
	Nodes(ctx context.Context, mainKey string) (creatorv1.EdgeNodes, error)
	Report(ctx context.Context, r creatorv1.EdgeReport) error
	Stay(ctx context.Context, instance string, stay bool) error
}

// Replaced by tests.
var (
	pollEvery   = 5 * time.Second
	reportEvery = 10 * time.Second
)

// served is one edge: its tunnel, the two servers inside it and its counters.
type served struct {
	node    creatorv1.EdgeNode
	link    *tunnel.Link
	servers []*http.Server
	// serve is false while the edge is paused or takes no subscriptions.
	serve       atomic.Bool
	reqs, bytes atomic.Int64
	// out is false while the edge takes no requests out; panel counts the
	// connections made through it.
	out   atomic.Bool
	panel atomic.Int64
}

func (s *served) close() {
	for _, srv := range s.servers {
		_ = srv.Close()
	}
	s.link.Close()
}

type fleet struct {
	key     tunnel.Key
	cache   string // the last list, on disk
	reg     registry
	sub     http.Handler
	control func(edge string) http.Handler
	certs   *expiry // nil without a certificate store
	log     *slog.Logger
	kick    chan struct{}

	botsDomain atomic.Value // string

	mu    sync.Mutex
	edges map[string]*served
	exits map[string]creatorv1.EdgeExit // by instance
}

func newFleet(key tunnel.Key, cfg config, reg registry, sub http.Handler, log *slog.Logger) *fleet {
	f := &fleet{key: key, cache: filepath.Join(cfg.CertDir, "edges.json"), reg: reg, sub: sub, log: log,
		kick: make(chan struct{}, 1), edges: map[string]*served{}}
	f.botsDomain.Store("")
	return f
}

func (f *fleet) domain() string { return f.botsDomain.Load().(string) }

// changed asks for the list again now.
func (f *fleet) changed() {
	select {
	case f.kick <- struct{}{}:
	default:
	}
}

// run keeps the tunnels matching creator's list and reports on them.
func (f *fleet) run(ctx context.Context) {
	f.restore(ctx)
	f.sync(ctx)
	poll, report := time.NewTicker(pollEvery), time.NewTicker(reportEvery)
	defer poll.Stop()
	defer report.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-poll.C:
			f.sync(ctx)
		case <-f.kick:
			f.sync(ctx)
		case <-report.C:
			f.report(ctx)
		}
	}
}

func (f *fleet) restore(ctx context.Context) {
	raw, err := os.ReadFile(f.cache)
	if err != nil {
		return
	}
	var list creatorv1.EdgeNodes
	if json.Unmarshal(raw, &list) != nil {
		f.log.Warn("the kept list of edges is unreadable; waiting for creator")
		return
	}
	f.apply(ctx, list)
}

func (f *fleet) sync(ctx context.Context) {
	list, err := f.reg.Nodes(ctx, f.key.Public())
	if err != nil {
		if ctx.Err() == nil {
			f.log.Warn("creator did not give the list of edges; keeping the present ones", "err", err)
		}
		return
	}
	f.apply(ctx, list)
	raw, err := json.Marshal(list)
	if err == nil {
		err = os.WriteFile(f.cache, raw, 0o600)
	}
	if err != nil {
		f.log.Warn("the list of edges is not kept for a restart", "err", err)
	}
}

// apply starts, stops and switches the tunnels.
func (f *fleet) apply(ctx context.Context, list creatorv1.EdgeNodes) {
	f.botsDomain.Store(list.BotsDomain)
	f.mu.Lock()
	defer f.mu.Unlock()
	want := map[string]creatorv1.EdgeNode{}
	for _, n := range list.Edges {
		want[n.ID] = n
	}
	for id, s := range f.edges {
		n, ok := want[id]
		if ok && n.Address == s.node.Address && n.Port == s.node.Port && n.PublicKey == s.node.PublicKey {
			continue
		}
		s.close()
		delete(f.edges, id)
		f.log.Info("edge no longer served", "edge", id)
	}
	for id, n := range want {
		s := f.edges[id]
		if s == nil {
			var err error
			if s, err = f.start(ctx, n); err != nil {
				// One edge that cannot be dialled must not take the others down.
				f.log.Error("edge is not served: the tunnel did not start", "edge", id, "err", err)
				continue
			}
			f.edges[id] = s
			f.log.Info("serving edge", "edge", id, "address", n.Address)
		}
		s.serve.Store(n.Serve)
		s.out.Store(n.Out)
	}
	f.exits = map[string]creatorv1.EdgeExit{}
	for _, x := range list.Exits {
		f.exits[x.Instance] = x
	}
}

// start dials one edge and, inside the tunnel, serves subscriptions on one
// port and the edge's questions on another.
func (f *fleet) start(ctx context.Context, n creatorv1.EdgeNode) (*served, error) {
	link, err := tunnel.Up(ctx, tunnel.Config{Key: f.key, Peer: n.PublicKey, Local: tunnel.MainAddr,
		Endpoint: net.JoinHostPort(n.Address, strconv.Itoa(n.Port))})
	if err != nil {
		return nil, err
	}
	s := &served{node: n, link: link}
	for _, l := range []struct {
		port int
		srv  *http.Server
	}{
		{tunnel.SubPort, publicServer(f.counted(s))},
		{tunnel.ControlPort, &http.Server{Handler: f.control(n.ID), ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 30 * time.Second}},
	} {
		ln, err := link.Listen(l.port)
		if err != nil {
			s.close()
			return nil, fmt.Errorf("listen %d: %w", l.port, err)
		}
		s.servers = append(s.servers, l.srv)
		go func() {
			if err := l.srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) && ctx.Err() == nil {
				f.log.Warn("a server inside the tunnel stopped", "edge", n.ID, "err", err)
			}
		}()
	}
	return s, nil
}

// report sends creator what is known of each edge, with the traffic since the
// last report it took.
func (f *fleet) report(ctx context.Context) {
	f.mu.Lock()
	list := make([]*served, 0, len(f.edges))
	for _, s := range f.edges {
		list = append(list, s)
	}
	f.mu.Unlock()
	if len(list) == 0 {
		return
	}
	out := make([]creatorv1.EdgeStatus, len(list))
	var wg sync.WaitGroup
	for i, s := range list {
		wg.Add(1)
		go func() {
			defer wg.Done()
			st := creatorv1.EdgeStatus{ID: s.node.ID}
			// A tunnel is thought alive for minutes after its other end is
			// gone, so what is reported is whether the edge answers now.
			if s.link.Alive() {
				st.Version, st.RTTMs, st.Inbox, st.Alive = ping(ctx, s.link)
			}
			st.SubRequests, st.SubBytes = s.reqs.Swap(0), s.bytes.Swap(0)
			st.PanelRequests = s.panel.Swap(0)
			out[i] = st
		}()
	}
	wg.Wait()
	r := creatorv1.EdgeReport{Edges: out}
	if f.certs != nil {
		r.Certificate = f.certs.near(ctx)
	}
	if err := f.reg.Report(ctx, r); err != nil {
		for i, s := range list {
			s.reqs.Add(out[i].SubRequests)
			s.bytes.Add(out[i].SubBytes)
			s.panel.Add(out[i].PanelRequests)
		}
		if ctx.Err() == nil {
			f.log.Warn("report not taken; the counts go with the next one", "err", err)
		}
	}
}

// ping asks the edge its version through the tunnel and times the answer.
func ping(ctx context.Context, link *tunnel.Link) (version string, ms int, inbox *creatorv1.EdgeInbox, ok bool) {
	client := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{DialContext: link.Dial, DisableKeepAlives: true}}
	at := time.Now()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		"http://"+tunnel.EdgeAddr.String()+":"+strconv.Itoa(tunnel.StatusPort)+"/status", nil)
	if err != nil {
		return "", 0, nil, false
	}
	res, err := client.Do(req)
	if err != nil {
		return "", 0, nil, false
	}
	defer res.Body.Close()
	var body struct {
		Version string               `json:"version"`
		Inbox   *creatorv1.EdgeInbox `json:"inbox"`
	}
	if res.StatusCode != http.StatusOK || json.NewDecoder(res.Body).Decode(&body) != nil {
		return "", 0, nil, false
	}
	return body.Version, int(max(time.Since(at).Milliseconds(), 1)), body.Inbox, true
}

// counted serves subscriptions for one edge: refused while it is switched
// off, and counted.
func (f *fleet) counted(s *served) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.serve.Load() {
			proxy.Plain(w, http.StatusServiceUnavailable, "Service Unavailable")
			return
		}
		if !proxy.AllowedRequest(r) || proxy.IsPay(r) {
			f.sub.ServeHTTP(w, r) // its 404, or a payment call: not a subscription
			return
		}
		c := &counter{ResponseWriter: w}
		f.sub.ServeHTTP(c, r)
		s.reqs.Add(1)
		s.bytes.Add(c.n)
	})
}

type counter struct {
	http.ResponseWriter
	n int64
}

func (c *counter) Write(b []byte) (int, error) {
	n, err := c.ResponseWriter.Write(b)
	c.n += int64(n)
	return n, err
}

func (c *counter) Unwrap() http.ResponseWriter { return c.ResponseWriter }

// alive is how many edges are served and how many of them are heard.
func (f *fleet) alive() (all, heard int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, s := range f.edges {
		all++
		if s.link.Alive() {
			heard++
		}
	}
	return all, heard
}

func (f *fleet) close() {
	f.mu.Lock()
	defer f.mu.Unlock()
	for id, s := range f.edges {
		s.close()
		delete(f.edges, id)
	}
}
