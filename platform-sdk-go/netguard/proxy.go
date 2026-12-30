package netguard

import (
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"sync"
	"time"
)

// Limits of one proxied connection.
const (
	tunnelBytes = 20 << 20
	tunnelTime  = 60 * time.Second
	tunnels     = 48
)

// Proxy is the forward proxy the browser reaches the web through: CONNECT for
// https and absolute-form requests for http, both on the guarded dialer.
type Proxy struct {
	guard *Guard
	rt    *http.Transport
	slots chan struct{}
	log   *slog.Logger
}

// NewProxy builds a Proxy.
func NewProxy(g *Guard, log *slog.Logger) *Proxy {
	return &Proxy{guard: g, rt: g.Transport(), slots: make(chan struct{}, tunnels), log: log}
}

// ServeHTTP handles one proxied request.
func (p *Proxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	select {
	case p.slots <- struct{}{}:
		defer func() { <-p.slots }()
	default:
		http.Error(w, "busy", http.StatusServiceUnavailable)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), tunnelTime)
	defer cancel()
	if r.Method == http.MethodConnect {
		p.tunnel(ctx, w, r)
		return
	}
	p.forward(ctx, w, r)
}

func (p *Proxy) forward(ctx context.Context, w http.ResponseWriter, r *http.Request) {
	if !r.URL.IsAbs() || r.URL.Scheme != "http" || CheckURL(r.URL) != nil {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	out := r.Clone(ctx)
	out.RequestURI = ""
	dropHopHeaders(out.Header)
	// RoundTrip follows no redirect: the browser does, and comes back here.
	res, err := p.rt.RoundTrip(out)
	if err != nil {
		p.log.Debug("proxy refused", "host", r.URL.Host, "err", err)
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	defer func() { _ = res.Body.Close() }()
	dropHopHeaders(res.Header)
	for k, v := range res.Header {
		w.Header()[k] = v
	}
	w.WriteHeader(res.StatusCode)
	_, _ = io.Copy(w, io.LimitReader(res.Body, tunnelBytes))
}

func dropHopHeaders(h http.Header) {
	for _, k := range []string{"Connection", "Proxy-Connection", "Proxy-Authorization", "Proxy-Authenticate", "Keep-Alive", "Te", "Trailer", "Transfer-Encoding", "Upgrade"} {
		h.Del(k)
	}
}

func (p *Proxy) tunnel(ctx context.Context, w http.ResponseWriter, r *http.Request) {
	upstream, err := p.guard.DialContext(ctx, "tcp", r.Host)
	if err != nil {
		p.log.Debug("proxy refused", "host", r.Host, "err", err)
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	defer func() { _ = upstream.Close() }()
	hj, ok := w.(http.Hijacker)
	if !ok {
		http.Error(w, "unsupported", http.StatusInternalServerError)
		return
	}
	client, buffered, err := hj.Hijack()
	if err != nil {
		return
	}
	defer func() { _ = client.Close() }()
	deadline := time.Now().Add(tunnelTime)
	_ = client.SetDeadline(deadline)
	_ = upstream.SetDeadline(deadline)
	if _, err := io.WriteString(client, "HTTP/1.1 200 Connection Established\r\n\r\n"); err != nil {
		return
	}
	relay(client, buffered, upstream)
}

// relay copies both directions until either ends.
func relay(client net.Conn, fromClient io.Reader, upstream net.Conn) {
	var wg sync.WaitGroup
	wg.Add(2)
	pipe := func(dst net.Conn, src io.Reader) {
		defer wg.Done()
		_, _ = io.Copy(dst, io.LimitReader(src, tunnelBytes))
		_ = dst.SetDeadline(time.Now())
	}
	go pipe(upstream, fromClient)
	go pipe(client, upstream)
	wg.Wait()
}
