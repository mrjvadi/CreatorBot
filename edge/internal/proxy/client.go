package proxy

import (
	"net"
	"net/http"
	"net/netip"
	"strings"
)

// client is who sent r and over which scheme. Directly connected, that is the
// peer. Behind a trusted proxy it is what the proxy says; from anyone else the
// forwarding headers are ignored.
func (h *Handler) client(r *http.Request) (ip, proto string) {
	proto = "http"
	if r.TLS != nil {
		proto = "https"
	}
	ip, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return "", proto
	}
	if !h.trusted(ip) {
		return ip, proto
	}
	if p := strings.ToLower(strings.TrimSpace(r.Header.Get("X-Forwarded-Proto"))); p == "http" || p == "https" {
		proto = p
	}
	// The rightmost hop that is not one of our proxies is the client: entries
	// further left are the client's own claims.
	hops := strings.Split(strings.Join(r.Header.Values("X-Forwarded-For"), ","), ",")
	for i := len(hops) - 1; i >= 0; i-- {
		hop, err := netip.ParseAddr(strings.TrimSpace(hops[i]))
		if err != nil {
			break
		}
		ip = hop.Unmap().String()
		if !h.trusted(ip) {
			break
		}
	}
	return ip, proto
}

func (h *Handler) trusted(ip string) bool {
	a, err := netip.ParseAddr(ip)
	if err != nil {
		return false
	}
	a = a.Unmap()
	for _, p := range h.TrustedProxies {
		if p.Contains(a) {
			return true
		}
	}
	return false
}
