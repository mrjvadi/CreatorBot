package netguard

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestOnlyPublicAddressesAreAllowed(t *testing.T) {
	for _, s := range []string{
		"127.0.0.1", "127.9.9.9", "0.0.0.0", "10.1.2.3", "172.16.0.1", "172.31.255.255", "192.168.1.1",
		"169.254.169.254", "169.254.0.1", "100.64.0.1", "100.100.100.200", "224.0.0.1", "239.1.1.1", "255.255.255.255",
		"240.0.0.1", "192.0.0.8", "198.18.0.1", "203.0.113.5",
		"::1", "::", "fe80::1", "fc00::1", "fd00:ec2::254", "ff02::1", "::ffff:8.8.8.8", "::ffff:127.0.0.1",
		"64:ff9b::7f00:1", "64:ff9b::808:808", "64:ff9b:1::1", "2002:7f00:1::1", "2001::1", "2001:db8::1", "::7f00:1", "100::1",
	} {
		if Public(netip.MustParseAddr(s)) {
			t.Errorf("%s must be refused", s)
		}
	}
	for _, s := range []string{"8.8.8.8", "1.1.1.1", "93.184.216.34", "2606:4700:4700::1111", "2a00:1450:4001::200e"} {
		if !Public(netip.MustParseAddr(s)) {
			t.Errorf("%s must be allowed", s)
		}
	}
}

type fakeDNS map[string][]netip.Addr

func (f fakeDNS) LookupNetIP(_ context.Context, _, host string) ([]netip.Addr, error) {
	return f[host], nil
}

func TestANameWithAnyPrivateAddressAndForeignPortsAreRefused(t *testing.T) {
	g := &Guard{Resolver: fakeDNS{
		"mixed.test": {netip.MustParseAddr("8.8.8.8"), netip.MustParseAddr("10.0.0.1")},
		"meta.test":  {netip.MustParseAddr("169.254.169.254")},
	}}
	for _, addr := range []string{"mixed.test:80", "meta.test:443", "127.0.0.1:80", "[::1]:443", "8.8.8.8:22", "8.8.8.8:5432", "localhost.test:80", "[::ffff:8.8.8.8]:80"} {
		_, err := g.DialContext(context.Background(), "tcp", addr)
		if !errors.Is(err, ErrForbidden) && !errors.Is(err, ErrResolve) {
			t.Errorf("%s: err = %v", addr, err)
		}
	}
}

// loopbackOnly lets a test serve on 127.0.0.1; everything else is refused.
func loopbackOnly(ports ...uint16) func(netip.AddrPort) bool {
	return func(a netip.AddrPort) bool {
		for _, p := range ports {
			if a.Port() == p && a.Addr().IsLoopback() {
				return true
			}
		}
		return false
	}
}

func portOf(t *testing.T, raw string) uint16 {
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	n, err := strconv.Atoi(u.Port())
	if err != nil {
		t.Fatal(err)
	}
	return uint16(n)
}

func TestEveryRedirectIsCheckedAgainWithRealSockets(t *testing.T) {
	var secretHit atomic.Bool
	secret := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { secretHit.Store(true) }))
	defer secret.Close()
	var hops atomic.Int32
	var public *httptest.Server
	public = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/to-private":
			http.Redirect(w, r, secret.URL, http.StatusFound)
		case "/to-file":
			w.Header().Set("Location", "file:///etc/passwd")
			w.WriteHeader(http.StatusFound)
		case "/loop":
			hops.Add(1)
			http.Redirect(w, r, public.URL+"/loop", http.StatusFound)
		case "/binary":
			w.Header().Set("Content-Type", "application/zip")
		default:
			w.Header().Set("Content-Type", "text/plain")
			_, _ = io.WriteString(w, strings.Repeat("a", 100))
		}
	}))
	defer public.Close()
	f := NewFetcher(&Guard{Allow: loopbackOnly(portOf(t, public.URL))}, 5*time.Second)
	for _, path := range []string{"/to-private", "/to-file", "/loop"} {
		if _, err := f.Get(context.Background(), public.URL+path, 1000); err == nil {
			t.Errorf("%s must fail", path)
		}
	}
	if secretHit.Load() {
		t.Error("the private server was reached through a redirect")
	}
	if n := hops.Load(); n > MaxRedirects+1 {
		t.Errorf("followed %d redirects", n)
	}
	if _, err := f.Get(context.Background(), public.URL+"/binary", 10, "text/"); !errors.Is(err, ErrType) {
		t.Errorf("type cap: %v", err)
	}
	p, err := f.Get(context.Background(), public.URL, 10, "text/")
	if err != nil || len(p.Body) != 10 {
		t.Errorf("size cap: %d %v", len(p.Body), err)
	}
	for _, bad := range []string{"file:///etc/passwd", "gopher://x", "ftp://example.com", "http://user:pw@example.com"} {
		if _, err := f.Get(context.Background(), bad, 10); !errors.Is(err, ErrForbidden) {
			t.Errorf("%s: %v", bad, err)
		}
	}
}

func TestATimeCapEndsASlowPage(t *testing.T) {
	block := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-block }))
	defer func() { close(block); srv.Close() }()
	f := NewFetcher(&Guard{Allow: loopbackOnly(portOf(t, srv.URL))}, 100*time.Millisecond)
	if _, err := f.Get(context.Background(), srv.URL, 10); err == nil {
		t.Fatal("must time out")
	}
}

func TestTheProxyUsesTheSameGuard(t *testing.T) {
	var secretHit atomic.Bool
	secret := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { secretHit.Store(true) }))
	defer secret.Close()
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "page") }))
	defer web.Close()
	tlsWeb := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "secure") }))
	defer tlsWeb.Close()
	g := &Guard{Allow: loopbackOnly(portOf(t, web.URL), portOf(t, tlsWeb.URL))}
	px := httptest.NewServer(NewProxy(g, slog.New(slog.DiscardHandler)))
	defer px.Close()
	proxyURL, _ := url.Parse(px.URL)
	tr := tlsWeb.Client().Transport.(*http.Transport).Clone()
	tr.Proxy = http.ProxyURL(proxyURL)
	c := &http.Client{Transport: tr, Timeout: 5 * time.Second}
	for u, want := range map[string]string{web.URL: "page", tlsWeb.URL: "secure"} {
		res, err := c.Get(u)
		if err != nil {
			t.Fatal(u, err)
		}
		b, _ := io.ReadAll(res.Body)
		_ = res.Body.Close()
		if string(b) != want {
			t.Errorf("%s = %q", u, b)
		}
	}
	res, err := c.Get(secret.URL)
	if err == nil {
		_ = res.Body.Close()
		if res.StatusCode != http.StatusForbidden {
			t.Errorf("private http through proxy: %d", res.StatusCode)
		}
	}
	// CONNECT to a refused address.
	conn, err := net.Dial("tcp", proxyURL.Host)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_, _ = io.WriteString(conn, "CONNECT "+strings.TrimPrefix(secret.URL, "http://")+" HTTP/1.1\r\nHost: x\r\n\r\n")
	buf := make([]byte, 64)
	n, _ := conn.Read(buf)
	if !strings.Contains(string(buf[:n]), "403") {
		t.Errorf("CONNECT answered %q", buf[:n])
	}
	if secretHit.Load() {
		t.Error("the private server was reached through the proxy")
	}
}
