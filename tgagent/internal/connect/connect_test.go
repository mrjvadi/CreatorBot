package connect

import (
	"context"
	"io"
	"net"
	"strings"
	"testing"
	"time"
)

func TestBadProxyURLs(t *testing.T) {
	for _, bad := range []string{"http://h:1", "socks5://", "://x"} {
		if _, err := DialerFromProxy(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestDeviceIsHonest(t *testing.T) {
	d := Device()
	if d.DeviceModel != "tgagent" || !strings.HasPrefix(d.AppVersion, "tgagent") {
		t.Fatalf("%+v", d)
	}
}

// A tiny SOCKS5 server proves the dialer really goes through the proxy.
func TestDialerUsesProxy(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skip("no loopback")
	}
	defer ln.Close()
	got := make(chan string, 1)
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		gh := make([]byte, 2)
		io.ReadFull(c, gh) // greeting: ver, nmethods
		io.ReadFull(c, make([]byte, int(gh[1])))
		c.Write([]byte{5, 2})  // choose user/pass auth
		hdr := make([]byte, 2) // auth: ver, ulen
		io.ReadFull(c, hdr)
		user := make([]byte, int(hdr[1])+1)
		io.ReadFull(c, user)
		pl := make([]byte, int(user[len(user)-1]))
		io.ReadFull(c, pl)
		c.Write([]byte{1, 0})
		req := make([]byte, 4)
		io.ReadFull(c, req) // ver cmd rsv atyp
		var host string
		switch req[3] {
		case 1:
			ip := make([]byte, 4)
			io.ReadFull(c, ip)
			host = net.IP(ip).String()
		case 3:
			l := make([]byte, 1)
			io.ReadFull(c, l)
			h := make([]byte, int(l[0]))
			io.ReadFull(c, h)
			host = string(h)
		}
		got <- string(user[:len(user)-1]) + "@" + host
		c.Write([]byte{5, 5, 0, 1, 0, 0, 0, 0, 0, 0}) // connection refused is enough
	}()
	dial, err := DialerFromProxy("socks5://alice:pw@" + ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_, _ = dial(ctx, "tcp", "149.154.167.50:443")
	select {
	case s := <-got:
		if s != "alice@149.154.167.50" {
			t.Fatalf("proxy saw %q", s)
		}
	case <-ctx.Done():
		t.Fatal("proxy never contacted")
	}
}
