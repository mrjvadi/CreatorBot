package edgenode

import (
	"context"
	"crypto/tls"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/caddyserver/certmagic"
)

type counting struct {
	asked int
	yes   map[string]bool
}

func (c *counting) Allow(_ context.Context, host string) (bool, error) {
	c.asked++
	return c.yes[host], nil
}

type from struct {
	net.Conn
	addr string
}

func (f from) RemoteAddr() net.Addr {
	a, _ := net.ResolveTCPAddr("tcp", f.addr)
	return a
}

func client(addr string) context.Context {
	return context.WithValue(context.Background(), certmagic.ClientHelloInfoCtxKey,
		&tls.ClientHelloInfo{Conn: from{addr: addr}})
}

func TestNamesNoBotCanHaveAreNotAskedAbout(t *testing.T) {
	up := &counting{}
	g := newGate(up)
	g.domain.Store("bots.test")
	for _, host := range []string{"www.bots.test", "bots.test", "a.abcdefghij.bots.test", "abcdefghi1.bots.test",
		"1bcdefghij.bots.test", "abcdefghijk.bots.test", "10.0.0.1", "nodot"} {
		if ok, err := g.Allow(context.Background(), host); ok || err != nil {
			t.Errorf("%s: %v %v", host, ok, err)
		}
	}
	if up.asked != 0 {
		t.Fatalf("asked %d times", up.asked)
	}
	for _, host := range []string{"abcdefghij.bots.test", "shop.example.com"} {
		_, _ = g.Allow(context.Background(), host)
	}
	if up.asked != 2 {
		t.Fatalf("possible names asked %d times", up.asked)
	}
}

func TestARefusalIsRememberedForAWhile(t *testing.T) {
	up := &counting{}
	g := newGate(up)
	now := time.Now()
	g.now = func() time.Time { return now }
	for range 5 {
		_, _ = g.Allow(client("192.0.2.1:1"), "evil.example.com")
	}
	if up.asked != 1 {
		t.Fatalf("asked %d times", up.asked)
	}
	now = now.Add(refusalFor + time.Second)
	_, _ = g.Allow(client("192.0.2.1:1"), "evil.example.com")
	if up.asked != 2 {
		t.Fatalf("not asked again: %d", up.asked)
	}
	for i := range maxRefusals + 10 {
		g.refuse(strconv.Itoa(i) + ".example.com")
	}
	if len(g.refused) > maxRefusals {
		t.Fatalf("cache grew to %d", len(g.refused))
	}
}

func TestQuestionsAreLimitedPerClientAndInTotal(t *testing.T) {
	up := &counting{}
	g := newGate(up)
	now := time.Now()
	g.now = func() time.Time { return now }
	name := func(i int) string { return "n" + strconv.Itoa(i) + ".example.com" }
	n := 0
	for range clientBurst * 3 {
		n++
		_, _ = g.Allow(client("192.0.2.1:1"), name(n))
	}
	if up.asked != clientBurst {
		t.Fatalf("one client asked %d times", up.asked)
	}
	if _, err := g.Allow(client("192.0.2.2:1"), name(0)); err != nil {
		t.Fatalf("another client is shut out: %v", err)
	}
	for i := range totalBurst * 3 {
		n++
		_, _ = g.Allow(client("198.51."+strconv.Itoa(i/200)+"."+strconv.Itoa(i%200+1)+":1"), name(n))
	}
	if up.asked > totalBurst {
		t.Fatalf("asked %d times in one moment", up.asked)
	}
}

func TestTheBaseDomainIsLearnedFromTheMainServer(t *testing.T) {
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"bots_domain":"bots.test"}`))
	}))
	defer web.Close()
	got, err := settings(context.Background(), web.Client(), web.URL)
	if err != nil || got.BotsDomain != "bots.test" || got.Pay != "" {
		t.Fatalf("%q %v", got, err)
	}
}
