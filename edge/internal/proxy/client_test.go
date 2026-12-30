package proxy

import (
	"net/http"
	"net/netip"
	"testing"
)

func TestOnlyATrustedProxyIsBelievedAboutTheClient(t *testing.T) {
	trusted := []netip.Prefix{netip.MustParsePrefix("172.20.0.0/16")}
	cases := []struct {
		name, peer, xff, proto string
		wantIP, wantProto      string
	}{
		{"proxy", "172.20.0.5:4000", "203.0.113.9", "https", "203.0.113.9", "https"},
		{"stranger spoofs", "10.0.0.2:4000", "1.2.3.4", "https", "10.0.0.2", "http"},
		{"client's own claim is left of the real one", "172.20.0.5:4000", "6.6.6.6, 203.0.113.9", "https", "203.0.113.9", "https"},
		{"two of our proxies", "172.20.0.5:4000", "203.0.113.9, 172.20.0.7", "https", "203.0.113.9", "https"},
		{"garbage", "172.20.0.5:4000", "nonsense", "gopher", "172.20.0.5", "http"},
		{"no header", "172.20.0.5:4000", "", "", "172.20.0.5", "http"},
		{"mapped v4 peer", "[::ffff:172.20.0.5]:4000", "2001:db8::1", "https", "2001:db8::1", "https"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := &http.Request{RemoteAddr: c.peer, Header: http.Header{}}
			if c.xff != "" {
				r.Header.Set("X-Forwarded-For", c.xff)
			}
			if c.proto != "" {
				r.Header.Set("X-Forwarded-Proto", c.proto)
			}
			ip, proto := (&Handler{TrustedProxies: trusted}).client(r)
			if ip != c.wantIP || proto != c.wantProto {
				t.Fatalf("got %s %s, want %s %s", ip, proto, c.wantIP, c.wantProto)
			}
		})
	}
}
