package inbox

import (
	"bytes"
	"context"
	_ "embed"
	"errors"
	"fmt"
	"html/template"
	"io"
	"log/slog"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"

	"github.com/mrjvadi/edge/internal/proxy"
)

// page is what a payer sees when their return could not reach the bot. It is in
// a file of its own because it is the edge's only text for people.
//
//go:embed page.html
var pageText string

var page = template.Must(template.New("page").Parse(pageText))

const (
	// sendTimeout is how long the bot has to answer before the call is kept.
	sendTimeout = 20 * time.Second
	maxAnswer   = 2 << 20
)

// Options configure New.
type Options struct {
	Dir string
	// Target is where the main server listens, as http://host:port.
	Target string
	Dial   func(ctx context.Context, network, address string) (net.Conn, error)
	Log    *slog.Logger
	Now    func() time.Time // nil means time.Now
}

// Inbox passes payment calls on, and keeps those the bot could not be given.
type Inbox struct {
	store   *store
	hosts   *hosts
	target  string
	client  *http.Client
	log     *slog.Logger
	timeout time.Duration
	tick    time.Duration
	spacing time.Duration
}

// New opens the inbox in o.Dir.
func New(o Options) (*Inbox, error) {
	if o.Now == nil {
		o.Now = time.Now
	}
	s, err := openStore(o.Dir, o.Now, o.Log)
	if err != nil {
		return nil, fmt.Errorf("open the payment inbox: %w", err)
	}
	return &Inbox{
		store: s, hosts: openHosts(filepath.Join(o.Dir, "hosts.json"), o.Log), target: o.Target, log: o.Log,
		timeout: sendTimeout, tick: tickEvery, spacing: spacing,
		client: &http.Client{
			Transport: &http.Transport{DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
				ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
				defer cancel()
				return o.Dial(ctx, network, address)
			}, DisableCompression: true, MaxIdleConnsPerHost: 16, IdleConnTimeout: time.Minute},
			// The bot's redirect is the payer's to follow.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}, nil
}

// Confirm records a name the main server has said is a bot's: only for such a
// name is anything kept.
func (b *Inbox) Confirm(host string) { b.hosts.add(host) }

// Confirmed are the names known to be bots', at most maxHosts of them.
func (b *Inbox) Confirmed() []string { return b.hosts.names() }

// MainTakesPayments records whether the main server has these routes. Until it
// said so, nothing is kept and an edge behaves as before.
func (b *Inbox) MainTakesPayments(yes bool) { b.hosts.setPay(yes) }

// Snapshot counts what the operator sees.
func (b *Inbox) Snapshot() creatorv1.EdgeInbox { return b.store.snapshot() }

type answer struct {
	status  int
	header  http.Header
	body    []byte
	fromBot bool
}

// away reports that the call did not reach a bot that could take it: the main
// server or the proxy in front of the bot said so, or the bot itself is busy.
func (a answer) away() bool {
	switch a.status {
	case http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return true
	case http.StatusNotFound:
		return !a.fromBot
	}
	return false
}

// send gives the main server one call, once.
func (b *Inbox) send(ctx context.Context, c Call, header http.Header) (answer, error) {
	ctx, cancel := context.WithTimeout(ctx, b.timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, c.Method, b.target+c.URI, bytes.NewReader(c.Body))
	if err != nil {
		return answer{}, err
	}
	req.Header, req.Host = header, c.Host
	req.Header.Set("X-Forwarded-Proto", "https")
	res, err := b.client.Do(req)
	if err != nil {
		return answer{}, err
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, maxAnswer+1))
	if err != nil || len(body) > maxAnswer {
		return answer{}, errors.New("inbox: the answer could not be read")
	}
	a := answer{status: res.StatusCode, header: res.Header, body: body, fromBot: res.Header.Get(proxy.HeaderPayFrom) != ""}
	res.Header.Del(proxy.HeaderPayFrom)
	return a, nil
}

var hopByHop = []string{"Connection", "Keep-Alive", "Proxy-Authenticate", "Proxy-Authorization", "Proxy-Connection",
	"Te", "Trailer", "Transfer-Encoding", "Upgrade"}

// forwardable is the caller's headers without what is only between it and the
// edge, and without anything only the edge may say.
func forwardable(r *http.Request) http.Header {
	h := r.Header.Clone()
	for _, name := range strings.Split(h.Get("Connection"), ",") {
		h.Del(strings.TrimSpace(name))
	}
	for name := range h {
		if strings.HasPrefix(http.CanonicalHeaderKey(name), "X-Edge-") {
			delete(h, name)
		}
	}
	for _, name := range append([]string{"Forwarded", "X-Forwarded-For", "X-Forwarded-Host", "X-Real-Ip"}, hopByHop...) {
		h.Del(name)
	}
	if ip, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		h.Set("X-Forwarded-For", ip)
	}
	return h
}

// ServeHTTP is for requests proxy.AllowedRequest let through on a payment route.
func (b *Inbox) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	received := time.Now()
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, proxy.MaxPayBody))
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			proxy.Plain(w, http.StatusRequestEntityTooLarge, "Request Entity Too Large")
			return
		}
		proxy.Plain(w, http.StatusBadRequest, "Bad Request")
		return
	}
	uri := r.URL.EscapedPath()
	if r.URL.RawQuery != "" {
		uri += "?" + r.URL.RawQuery
	}
	c := Call{Host: proxy.NormalizeHost(r.Host), Method: r.Method, URI: uri, Body: body, Received: received.UTC()}
	header := forwardable(r)
	// A gateway that gives up waiting must not stop the call on its way.
	a, err := b.send(context.WithoutCancel(r.Context()), c, header)
	if err == nil && !a.away() {
		if a.fromBot {
			b.Confirm(c.Host)
			b.store.wake(c.Host)
		}
		relay(w, a)
		return
	}
	c.Header = kept(header)
	b.keep(w, c, a, err)
}

// keep stores what could not be delivered and answers the gateway, or answers
// as before when it may not be kept.
func (b *Inbox) keep(w http.ResponseWriter, c Call, a answer, sendErr error) {
	if !b.hosts.keeps(c.Host) {
		if sendErr != nil {
			proxy.Plain(w, http.StatusBadGateway, "Bad Gateway")
			return
		}
		relay(w, a)
		return
	}
	kind := kindOf(c.URI)
	if err := b.store.put(c); err != nil {
		b.log.Error("a payment call cannot be kept", "host", c.Host, "kind", kind, "count", 1, "err", err)
		w.Header().Set("Retry-After", "60")
		proxy.Plain(w, http.StatusServiceUnavailable, "Service Unavailable")
		return
	}
	b.log.Warn("the bot does not answer; a payment call is kept", "host", c.Host, "kind", kind, "count", 1)
	if kind != "return" {
		proxy.Plain(w, http.StatusOK, "ok")
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; frame-ancestors 'none'")
	if err := page.Execute(w, struct{ Host string }{c.Host}); err != nil {
		b.log.Debug("the waiting page was not sent", "host", c.Host)
	}
}

func relay(w http.ResponseWriter, a answer) {
	h := w.Header()
	for name, values := range a.header {
		h[name] = values
	}
	for _, name := range append([]string{"Server", "Via", "X-Powered-By", "Content-Length"}, hopByHop...) {
		h.Del(name)
	}
	w.WriteHeader(a.status)
	_, _ = w.Write(a.body) // the caller has gone if this fails
}

// kindOf is what the logs call a payment route.
func kindOf(uri string) string {
	path, _, _ := strings.Cut(uri, "?")
	switch {
	case proxy.IsPayReturn(path):
		return "return"
	case strings.HasPrefix(path, "/pay/deposit/"):
		return "sms"
	}
	return "webhook"
}
