// Package proxy is edged's reverse proxy: host → creator route → the
// instance's public upstream, and nothing else (DESIGN §۴).
package proxy

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/http/httputil"
	"net/netip"
	"net/url"
	"strings"
	"time"

	"github.com/mrjvadi/edge/internal/lookup"
)

// Handler routes every request by Host.
type Handler struct {
	Lookup       lookup.Lookup
	Log          *slog.Logger
	MaxBodyBytes int64
	// Transport is the upstream transport; nil means a sane default.
	Transport http.RoundTripper
	// TrustedProxies, when set, means TLS ends at a proxy in front: client
	// address and scheme are taken from its headers, but only when the peer is
	// one of these networks. Empty means the peer is the client.
	TrustedProxies []netip.Prefix
	// CustomerOnly serves nothing but what the list in subonly.go allows.
	CustomerOnly bool

	rp *httputil.ReverseProxy
}

type ctxKey struct{}

type target struct {
	url       *url.URL
	instance  string
	canonical string
	in        *http.Request // as the client sent it, before the rewrite
}

// New builds the handler.
func New(l lookup.Lookup, log *slog.Logger, maxBody int64, rt http.RoundTripper) *Handler {
	if rt == nil {
		rt = &http.Transport{
			Proxy:                 nil, // never through an environment proxy
			DialContext:           (&net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
			MaxIdleConnsPerHost:   32,
			IdleConnTimeout:       90 * time.Second,
			ResponseHeaderTimeout: 60 * time.Second,
			TLSHandshakeTimeout:   5 * time.Second,
		}
	}
	h := &Handler{Lookup: l, Log: log, MaxBodyBytes: maxBody, Transport: rt}
	h.rp = &httputil.ReverseProxy{
		Rewrite:   h.rewrite,
		Transport: rt,
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			var mbe *http.MaxBytesError
			if errors.As(err, &mbe) {
				Plain(w, http.StatusRequestEntityTooLarge, "Request Entity Too Large")
				return
			}
			h.Log.Warn("upstream failed", "host", r.Host, "err", err)
			Plain(w, http.StatusBadGateway, "Bad Gateway")
		},
	}
	h.rp.ModifyResponse = func(res *http.Response) error {
		if !h.CustomerOnly {
			return nil
		}
		if IsPay(res.Request.Context().Value(ctxKey{}).(target).in) {
			res.Header.Set(HeaderPayFrom, "bot")
		}
		return scrub(res)
	}
	return h
}

// NormalizeHost lower-cases and strips a port and a trailing dot.
func NormalizeHost(hostport string) string {
	h := strings.ToLower(strings.TrimSpace(hostport))
	if hh, _, err := net.SplitHostPort(h); err == nil {
		h = hh
	}
	return strings.TrimSuffix(strings.Trim(h, "[]"), ".")
}

// ValidateUpstream accepts only an http:// URL with a host, nothing else.
func ValidateUpstream(s string) (*url.URL, error) {
	u, err := url.Parse(s)
	if err != nil {
		return nil, fmt.Errorf("upstream is not a URL")
	}
	if u.Scheme != "http" || u.Hostname() == "" || u.User != nil {
		return nil, fmt.Errorf("upstream must be http://host[:port]")
	}
	return u, nil
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	sw := &statusWriter{ResponseWriter: w, status: 200}
	host := NormalizeHost(r.Host)
	instance := ""
	defer func() {
		// Host, instance, status, duration: never cookies, query or bodies.
		h.Log.Debug("request", "host", host, "instance", instance, "status", sw.status, "duration", time.Since(start).String())
	}()

	if host == "" || h.CustomerOnly && !AllowedRequest(r) {
		Plain(sw, http.StatusNotFound, "Not Found")
		return
	}
	route, err := h.Lookup.Route(r.Context(), host)
	if err != nil {
		h.Log.Warn("route lookup failed", "host", host, "err", err)
		Plain(sw, http.StatusBadGateway, "Bad Gateway")
		return
	}
	if !route.Found || route.Upstream == "" {
		Plain(sw, http.StatusNotFound, "Not Found")
		return
	}
	u, err := ValidateUpstream(route.Upstream)
	if err != nil {
		h.Log.Error("route has an unusable upstream", "host", host, "instance", route.Instance, "err", err)
		Plain(sw, http.StatusBadGateway, "Bad Gateway")
		return
	}
	instance = route.Instance
	limit := h.MaxBodyBytes
	if h.CustomerOnly && IsPay(r) {
		limit = MaxPayBody
	}
	if limit > 0 {
		r.Body = http.MaxBytesReader(sw, r.Body, limit)
	}
	ctx := context.WithValue(r.Context(), ctxKey{}, target{url: u, instance: route.Instance, canonical: route.Canonical, in: r})
	h.rp.ServeHTTP(sw, r.WithContext(ctx))
}

func (h *Handler) rewrite(pr *httputil.ProxyRequest) {
	t := pr.In.Context().Value(ctxKey{}).(target)
	pr.SetURL(t.url) // scheme/host from the route, path joined; Host header stays the target's
	out := pr.Out
	// RFC 7239 §8.1: forwarding headers from outside are not to be believed.
	for _, k := range []string{"Forwarded", "X-Forwarded-For", "X-Forwarded-Host", "X-Forwarded-Proto",
		"X-Forwarded-Port", "X-Forwarded-Server", "X-Forwarded-Prefix", "X-Real-Ip", "X-Platform-Instance", "X-Platform-Canonical"} {
		out.Header.Del(k)
	}
	// Only an edge at the far end of the tunnel may say when a call came.
	if !h.CustomerOnly {
		out.Header.Del(HeaderReceived)
	}
	inHost := pr.In.Host
	clientIP, proto := h.client(pr.In)
	if len(h.TrustedProxies) > 0 && clientIP != "" {
		out.Header.Set("X-Real-IP", clientIP)
	}
	if clientIP != "" {
		out.Header.Set("X-Forwarded-For", clientIP)
	}
	out.Header.Set("X-Forwarded-Proto", proto)
	out.Header.Set("X-Forwarded-Host", inHost)
	out.Header.Set("Forwarded", forwarded(clientIP, inHost, proto))
	out.Header.Set("X-Platform-Instance", t.instance)
	out.Header.Set("X-Platform-Canonical", t.canonical)
}

func forwarded(ip, host, proto string) string {
	var parts []string
	if ip != "" {
		f := ip
		if strings.Contains(ip, ":") {
			f = `"[` + ip + `]"`
		}
		parts = append(parts, "for="+f)
	}
	parts = append(parts, "proto="+proto, "host="+quote(host))
	return strings.Join(parts, ";")
}

func quote(s string) string {
	if strings.ContainsAny(s, `;,= "[]:`) {
		return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
	}
	return s
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (s *statusWriter) WriteHeader(c int) { s.status = c; s.ResponseWriter.WriteHeader(c) }

// Unwrap lets http.ResponseController (and the proxy's upgrade path) reach
// the real writer for Hijack and Flush.
func (s *statusWriter) Unwrap() http.ResponseWriter { return s.ResponseWriter }

// Plain writes an edge-generated page with security headers. Product
// responses never pass through here.
func Plain(w http.ResponseWriter, code int, msg string) {
	h := w.Header()
	h.Set("Content-Type", "text/plain; charset=utf-8")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	fmt.Fprintln(w, msg)
}
