package netguard

import (
	"net"
	"net/netip"
	"testing"
	"time"
)

func TestAConnectionOnTheRestrictedAddressIsClosed(t *testing.T) {
	for _, c := range []struct {
		subnet  string
		refused bool
	}{{"", false}, {"10.9.0.0/24", false}, {"127.0.0.0/8", true}} {
		inner, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		ln, err := RefuseOn(inner, c.subnet)
		if err != nil {
			t.Fatal(err)
		}
		accepted := make(chan struct{}, 1)
		go func() {
			if conn, err := ln.Accept(); err == nil {
				accepted <- struct{}{}
				_ = conn.Close()
			}
		}()
		conn, err := net.Dial("tcp", inner.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
		_, _ = conn.Read(make([]byte, 1))
		if got := len(accepted) == 0; got != c.refused {
			t.Errorf("subnet %q: refused %v, want %v", c.subnet, got, c.refused)
		}
		_ = conn.Close()
		_ = ln.Close()
	}
}

func TestABadSubnetIsAnError(t *testing.T) {
	if _, err := RefuseOn(nil, "nope"); err == nil {
		t.Fatal("accepted")
	}
}

func TestPortsAndDenyReplaceTheDefaults(t *testing.T) {
	denied := netip.MustParseAddr("93.184.216.34")
	g := &Guard{Ports: func(p uint16) bool { return p != 22 }, Deny: func(a netip.Addr) bool { return a == denied }}
	for _, c := range []struct {
		addr string
		ok   bool
	}{{"1.1.1.1:2053", true}, {"1.1.1.1:22", false}, {"93.184.216.34:443", false}, {"10.0.0.1:443", false}, {"127.0.0.1:8080", false}} {
		if got := g.allowed(netip.MustParseAddrPort(c.addr)); got != c.ok {
			t.Errorf("%s: %v", c.addr, got)
		}
	}
}
