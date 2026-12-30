package exit

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"
)

func ask(t *testing.T, addr, line string, headers ...string) *http.Response {
	t.Helper()
	conn, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	fmt.Fprintf(conn, "%s HTTP/1.1\r\nHost: x\r\n", line)
	for _, h := range headers {
		fmt.Fprintf(conn, "%s\r\n", h)
	}
	_, _ = io.WriteString(conn, "\r\n")
	res, err := http.ReadResponse(bufio.NewReader(conn), &http.Request{Method: http.MethodConnect})
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func TestAnEdgeConnectsOnlyToThePublicInternet(t *testing.T) {
	h := &Handler{Own: func() []netip.Addr { return []netip.Addr{netip.MustParseAddr("93.184.216.34")} }}
	srv := httptest.NewServer(h)
	defer srv.Close()
	addr := srv.Listener.Addr().String()
	for _, target := range []string{
		"127.0.0.1:443", "localhost:2053", "10.0.0.5:2053", "172.17.0.1:2375", "192.168.1.1:80",
		"169.254.169.254:80", "100.64.0.1:443", "224.0.0.1:443", "0.0.0.0:80", "[::1]:443", "[fe80::1]:443",
		"[fd00::1]:443", "[::ffff:10.0.0.1]:443",
		"93.184.216.34:443",        // this machine
		"1.1.1.1:22", "1.1.1.1:25", // closed ports
	} {
		if res := ask(t, addr, "CONNECT "+target); res.StatusCode != http.StatusForbidden {
			t.Errorf("%s: %d", target, res.StatusCode)
		}
	}
	// The main server's own address and the platform's domain come with the request.
	if res := ask(t, addr, "CONNECT 1.0.0.1:443", HeaderDeny+": 1.0.0.1"); res.StatusCode != http.StatusForbidden {
		t.Error("a denied address:", res.StatusCode)
	}
	for _, host := range []string{"bots.example.com:443", "a.Bots.Example.com.:443"} {
		if res := ask(t, addr, "CONNECT "+host, HeaderDenyDomain+": bots.example.com"); res.StatusCode != http.StatusForbidden {
			t.Errorf("%s: %d", host, res.StatusCode)
		}
	}
	if res := ask(t, addr, "GET http://1.1.1.1/"); res.StatusCode != http.StatusForbidden {
		t.Error("a plain request was forwarded:", res.StatusCode)
	}
}
