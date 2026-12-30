package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"

	"github.com/mrjvadi/edge/internal/edgenode"
	"github.com/mrjvadi/edge/internal/edgetls"
	"github.com/mrjvadi/edge/internal/tunnel"
)

// sub is a path of the shape the VPN product gives a subscription.
const sub = "/s/AbCdEfGhIjKlMnOpQrStUvWxYz012345"

func freeUDP(t *testing.T) int {
	t.Helper()
	c, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	return c.LocalAddr().(*net.UDPAddr).Port
}

// testEdge is one edge server in this process: a real tunnel end, the real
// public handlers, on loopback ports.
type testEdge struct {
	key   tunnel.Key
	port  int
	state string
	https string
	link  *tunnel.Link
}

func newEdge(t *testing.T) *testEdge {
	t.Helper()
	dir := t.TempDir()
	key, err := tunnel.LoadOrCreateKey(filepath.Join(dir, "tunnel.key"))
	if err != nil {
		t.Fatal(err)
	}
	return &testEdge{key: key, port: freeUDP(t), state: dir}
}

func (e *testEdge) start(t *testing.T, mainKey string) {
	t.Helper()
	link, err := tunnel.Up(context.Background(), tunnel.Config{Key: e.key, Peer: mainKey, Local: tunnel.EdgeAddr, ListenPort: e.port})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(link.Close)
	node, err := edgenode.New(edgenode.Options{Main: link.Dial, StateDir: e.state, ACMEMode: edgetls.ModeLocal, Log: quiet()})
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = node.HTTPS.ServeTLS(ln, "", "") }()
	t.Cleanup(func() { _ = node.HTTPS.Close() })
	e.https, e.link = ln.Addr().String(), link
	// edgenode says what it is here; without an answer the edge is not alive.
	inside, err := link.Listen(tunnel.StatusPort)
	if err != nil {
		t.Fatal(err)
	}
	status := &http.Server{ReadHeaderTimeout: time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"version":"test"}`)
	})}
	go func() { _ = status.Serve(inside) }()
	t.Cleanup(func() { _ = status.Close() })
}

// node is the edge as creator would list it.
func (e *testEdge) node(id string) creatorv1.EdgeNode {
	return creatorv1.EdgeNode{ID: id, Address: "127.0.0.1", Port: e.port, PublicKey: e.key.Public(), Serve: true}
}

// platform starts edged serving the given edges and returns its health address.
func platform(t *testing.T, fc *fakeCreator, natsURL string, edges ...*testEdge) string {
	t.Helper()
	cfg := config{
		NATSURL: natsURL, Secret: secret, ServiceID: "edge", TLSMode: tlsTunnel,
		CertDir: t.TempDir(), HealthAddr: freeAddr(t), MaxBody: 1024, Instance: "t",
	}
	key, err := tunnel.LoadOrCreateKey(keyPath(cfg.CertDir))
	if err != nil {
		t.Fatal(err)
	}
	list := creatorv1.EdgeNodes{BotsDomain: "bots.test"}
	for i, e := range edges {
		e.start(t, key.Public())
		list.Edges = append(list.Edges, e.node("e"+strconv.Itoa(i+1)))
	}
	fc.setNodes(list)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- run(ctx, cfg, quiet(), nil) }()
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(20 * time.Second):
			t.Error("edged did not shut down")
		}
	})
	for _, e := range edges {
		for deadline := time.Now().Add(20 * time.Second); !e.link.Alive(); time.Sleep(100 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatal("no handshake")
			}
		}
	}
	return cfg.HealthAddr
}

// visit is a customer's app: TLS to the edge with the host's name, trusting ca.
func visit(t *testing.T, e *testEdge, ca *testEdge, host, method, path string, hdr map[string]string) (int, http.Header, string, error) {
	t.Helper()
	pem, err := os.ReadFile(filepath.Join(ca.state, "local-ca", "ca.crt"))
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AppendCertsFromPEM(pem)
	tr := &http.Transport{
		DisableKeepAlives: true,
		TLSClientConfig:   &tls.Config{RootCAs: roots, ServerName: host, MinVersion: tls.VersionTLS12},
		DialContext: func(ctx context.Context, n, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, n, e.https)
		},
	}
	req, err := http.NewRequest(method, "https://"+host+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	res, err := (&http.Client{Transport: tr, Timeout: 20 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}).Do(req)
	if err != nil {
		return 0, nil, "", err
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, res.Header, string(b), nil
}

func TestASubscriptionGoesThroughAnEdgeAndNothingElseDoes(t *testing.T) {
	url := broker(t)
	up := newRecorder(t)
	fc := standard(up.srv.URL)
	named := fc.allow
	fc.allow = func(h string) (bool, bool) { // creator says yes to a bot's own address too
		if h == "abcdefghij.bots.test" {
			return true, false
		}
		return named(h)
	}
	fc.serve(t, url)
	e := newEdge(t)
	platform(t, fc, url, e)

	code, _, body, err := visit(t, e, e, "app.example.com", "GET", sub+"?lang=fa", map[string]string{
		"X-Forwarded-For": "203.0.113.9", "X-Platform-Instance": "spoofed", "Forwarded": "for=8.8.8.8",
	})
	if err != nil || code != 200 || body != "hello from product" {
		t.Fatalf("%d %q %v", code, body, err)
	}
	for k, want := range map[string]string{
		"X-Forwarded-For": "127.0.0.1", "X-Real-Ip": "127.0.0.1", "X-Forwarded-Proto": "https",
		"X-Forwarded-Host": "app.example.com", "X-Platform-Instance": "inst-1",
	} {
		if got := up.last.Get(k); got != want {
			t.Errorf("%s = %q, want %q", k, got, want)
		}
	}
	for _, c := range []struct{ method, path string }{
		{"GET", "/"}, {"GET", "/api/v1/services"}, {"GET", "/ask?domain=app.example.com"}, {"GET", "/storage/list?key=acme"},
		{"GET", "/healthz"}, {"GET", sub + "%2Ffeed"}, {"POST", sub},
	} {
		if code, _, _, err := visit(t, e, e, "app.example.com", c.method, c.path, nil); err != nil || code != 404 {
			t.Errorf("%s %s: %d %v", c.method, c.path, code, err)
		}
	}
	if code, _, _, err := visit(t, e, e, "abcdefghij.bots.test", "GET", sub, nil); err != nil || code != 200 {
		t.Errorf("default host: %d %v", code, err)
	}
	for _, host := range []string{"evil.example.com", "a.b.bots.test", "bots.test"} {
		if _, _, _, err := visit(t, e, e, host, "GET", sub, nil); err == nil {
			t.Errorf("%s got a certificate", host)
		}
	}
}

func TestEdgesShareCertificates(t *testing.T) {
	url := broker(t)
	up := newRecorder(t)
	fc := standard(up.srv.URL)
	fc.serve(t, url)
	first, second := newEdge(t), newEdge(t)
	platform(t, fc, url, first, second)

	if code, _, _, err := visit(t, first, first, "app.example.com", "GET", sub, nil); err != nil || code != 200 {
		t.Fatalf("first edge: %d %v", code, err)
	}
	// The second edge has a test CA of its own: only the certificate the first
	// one stored on the main server verifies against the first one's CA.
	if code, _, _, err := visit(t, second, first, "app.example.com", "GET", sub, nil); err != nil || code != 200 {
		t.Fatalf("second edge did not use the stored certificate: %d %v", code, err)
	}
}

func TestNoAnswerSaysWhereTheProductRuns(t *testing.T) {
	url := broker(t)
	var inside string
	product := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Server", "inst-x/1.0")
		w.Header().Set("Via", "1.1 cb-edged")
		w.Header().Set("X-Powered-By", "inst-x")
		w.Header().Set("Location", inside+"/s/elsewhere")
		w.WriteHeader(http.StatusFound)
	}))
	inside = product.URL
	fc := standard(inside)
	fc.serve(t, url)
	e := newEdge(t)
	platform(t, fc, url, e)
	secrets := []string{strings.TrimPrefix(inside, "http://"), "inst-x", "cb-edged", tunnel.MainAddr.String()}

	check := func(what string) {
		_, hdr, body, err := visit(t, e, e, "app.example.com", "GET", sub, nil)
		if err != nil {
			t.Fatal(err)
		}
		var all strings.Builder
		_ = hdr.Write(&all)
		all.WriteString(body)
		for _, s := range secrets {
			if strings.Contains(all.String(), s) {
				t.Errorf("%s: the answer names %q: %s", what, s, all.String())
			}
		}
	}
	check("redirect")
	product.Close()
	check("product down")
}

func TestEdgedFollowsCreatorsList(t *testing.T) {
	poll, report := pollEvery, reportEvery
	pollEvery, reportEvery = 100*time.Millisecond, 200*time.Millisecond
	t.Cleanup(func() { pollEvery, reportEvery = poll, report })
	url := broker(t)
	up := newRecorder(t)
	fc := standard(up.srv.URL)
	fc.serve(t, url)
	first := newEdge(t)
	platform(t, fc, url, first)
	wait := func(what string, ok func() bool) {
		t.Helper()
		for deadline := time.Now().Add(30 * time.Second); !ok(); time.Sleep(100 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatal(what)
			}
		}
	}
	get := func(e *testEdge) int {
		code, _, _, err := visit(t, e, first, "app.example.com", "GET", sub, nil)
		if err != nil {
			return 0
		}
		return code
	}
	if got := get(first); got != 200 {
		t.Fatalf("first edge: %d", got)
	}
	wait("the request is not reported", func() bool {
		fc.mu.Lock()
		defer fc.mu.Unlock()
		var reqs, bytes int64
		alive := false
		for _, s := range fc.reports {
			reqs, bytes, alive = reqs+s.SubRequests, bytes+s.SubBytes, s.Alive
		}
		return alive && reqs == 1 && bytes == int64(len("hello from product"))
	})

	// An edge added later is dialled without a restart.
	second := newEdge(t)
	mainKey := fc.key()
	second.start(t, mainKey)
	list := creatorv1.EdgeNodes{BotsDomain: "bots.test", Edges: []creatorv1.EdgeNode{first.node("e1"), second.node("e2")}}
	fc.setNodes(list)
	wait("the new edge is not served", func() bool { return second.link.Alive() && get(second) == 200 })

	// Switched off, it answers that it is unavailable; removed, it is dropped.
	list.Edges[1].Serve = false
	fc.setNodes(list)
	wait("the paused edge still serves", func() bool { return get(second) == 503 })
	fc.setNodes(creatorv1.EdgeNodes{BotsDomain: "bots.test", Edges: list.Edges[:1]})
	// The edge is no longer heard by the platform, nor the platform by it.
	wait("the removed edge still serves", func() bool { c := get(second); return c != 200 && c != 503 })
	if got := get(first); got != 200 {
		t.Fatalf("the other edge: %d", got)
	}
}
