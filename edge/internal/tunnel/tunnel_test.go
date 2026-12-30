package tunnel

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"testing"
	"time"
)

func freeUDP(t *testing.T) int {
	t.Helper()
	c, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	return c.LocalAddr().(*net.UDPAddr).Port
}

func key(t *testing.T, name string) Key {
	t.Helper()
	k, err := LoadOrCreateKey(filepath.Join(t.TempDir(), name))
	if err != nil {
		t.Fatal(err)
	}
	return k
}

// pair brings up an edge and the main server dialling it.
func pair(t *testing.T, edgeKey, mainKey Key, edgeExpects string) (edge, main *Link) {
	t.Helper()
	ctx := context.Background()
	port := freeUDP(t)
	edge, err := Up(ctx, Config{Key: edgeKey, Peer: edgeExpects, Local: EdgeAddr, ListenPort: port})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(edge.Close)
	main, err = Up(ctx, Config{Key: mainKey, Peer: edgeKey.Public(), Local: MainAddr,
		Endpoint: net.JoinHostPort("127.0.0.1", itoa(port))})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(main.Close)
	return edge, main
}

func get(t *testing.T, edge, main *Link) (string, error) {
	t.Helper()
	ln, err := main.Listen(SubPort)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{ReadHeaderTimeout: time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "from main, asked by "+r.RemoteAddr[:len(EdgeAddr.String())])
	})}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	c := &http.Client{Timeout: 4 * time.Second, Transport: &http.Transport{DialContext: edge.Dial}}
	resp, err := c.Get("http://" + net.JoinHostPort(MainAddr.String(), itoa(SubPort)) + "/")
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	return string(b), err
}

func TestTheEdgeReachesTheMainServerThroughTheLink(t *testing.T) {
	e, m := key(t, "edge"), key(t, "main")
	edge, main := pair(t, e, m, m.Public())
	// The main side dials, so the edge can talk back once it has been heard.
	for deadline := time.Now().Add(10 * time.Second); !edge.Alive(); time.Sleep(100 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("no handshake")
		}
	}
	got, err := get(t, edge, main)
	if err != nil || got != "from main, asked by "+EdgeAddr.String() {
		t.Fatalf("%q %v", got, err)
	}
}

func TestAnotherKeyIsNotLetIn(t *testing.T) {
	e, m, stranger := key(t, "edge"), key(t, "main"), key(t, "stranger")
	edge, main := pair(t, e, stranger, m.Public())
	if _, err := get(t, edge, main); err == nil || edge.Alive() {
		t.Fatalf("a stranger's key got through (%v)", err)
	}
}

func TestTheKeyIsKeptAndPrivate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state", "key")
	first, err := LoadOrCreateKey(path)
	if err != nil {
		t.Fatal(err)
	}
	again, err := LoadOrCreateKey(path)
	if err != nil || again.Public() != first.Public() {
		t.Fatalf("the key changed: %v", err)
	}
	if st, err := os.Stat(path); err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("mode: %v %v", st.Mode(), err)
	}
	if !ValidPublicKey(first.Public()) || ValidPublicKey("nonsense") {
		t.Fatal("public key form")
	}
}

func itoa(n int) string { return strconv.Itoa(n) }

// A container may be started before the network or the DNS record that leads
// to its edge: the link comes up once the name resolves, with nothing restarted.
func TestAnEdgeNameThatResolvesLateIsStillDialled(t *testing.T) {
	var resolvable atomic.Bool
	realLookup, realEvery := lookupIP, resolveEvery
	lookupIP = func(context.Context, string, string) ([]netip.Addr, error) {
		if !resolvable.Load() {
			return nil, errors.New("no such host")
		}
		return []netip.Addr{netip.MustParseAddr("127.0.0.1")}, nil
	}
	resolveEvery = 100 * time.Millisecond
	t.Cleanup(func() { lookupIP, resolveEvery = realLookup, realEvery })

	e, m := key(t, "edge"), key(t, "main")
	ctx := context.Background()
	port := freeUDP(t)
	edge, err := Up(ctx, Config{Key: e, Peer: m.Public(), Local: EdgeAddr, ListenPort: port})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(edge.Close)
	main, err := Up(ctx, Config{Key: m, Peer: e.Public(), Local: MainAddr,
		Endpoint: net.JoinHostPort("edge.invalid", itoa(port))})
	if err != nil {
		t.Fatalf("an unresolved name must not fail the link: %v", err)
	}
	// Registered after the package variables, so it runs before they go back.
	t.Cleanup(main.Close)
	if main.Alive() {
		t.Fatal("alive with nowhere to send")
	}
	resolvable.Store(true)
	for deadline := time.Now().Add(20 * time.Second); !edge.Alive(); time.Sleep(100 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("never dialled")
		}
	}
}
