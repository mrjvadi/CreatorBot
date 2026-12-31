package main

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
	"github.com/mrjvadi/platform-sdk-go/identity"
	"github.com/mrjvadi/platform-sdk-go/natsx"
)

const secret = "test-master-secret"

// testKeys are the fake per-service identities for this package's tests.
var testKeys, testSeeds = func() (map[string]*identity.Signer, map[string][]byte) {
	out := map[string]*identity.Signer{}
	seeds := map[string][]byte{}
	for _, id := range []string{"edge", "creator"} {
		sg, seed, _, err := identity.Generate(id)
		if err != nil {
			panic(err)
		}
		out[id], seeds[id] = sg, seed
	}
	return out, seeds
}()

func testRegistry() identity.Registry {
	reg, err := identity.ParseRegistry("edge=" + base64.StdEncoding.EncodeToString(testKeys["edge"].Public()) +
		",creator=" + base64.StdEncoding.EncodeToString(testKeys["creator"].Public()))
	if err != nil {
		panic(err)
	}
	return reg
}

// setEdgeIdentity provisions the edge identity through the environment, the
// way production does.
func setEdgeIdentity(t *testing.T) {
	t.Helper()
	t.Setenv("SERVICE_IDENTITY_ID", "edge")
	t.Setenv("SERVICE_SIGNING_KEY", base64.StdEncoding.EncodeToString(testSeeds["edge"]))
	t.Setenv("SERVICE_PUBLIC_KEYS", testRegistry().Format())
}

func quiet() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, &slog.HandlerOptions{Level: slog.LevelError}))
}

func freeAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().String()
}

func broker(t *testing.T) string {
	t.Helper()
	bin, err := exec.LookPath("nats-server")
	if err != nil {
		t.Skip("nats-server is not on PATH")
	}
	addr := freeAddr(t)
	host, port, _ := net.SplitHostPort(addr)
	cmd := exec.Command(bin, "-a", host, "-p", port)
	cmd.Stdout, cmd.Stderr = io.Discard, io.Discard
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	url := "nats://" + addr
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); {
		if c, err := natsx.Connect(url, "probe", quiet()); err == nil {
			c.Close()
			return url
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("nats-server did not come up")
	return ""
}

// ── a fake creator ─────────────────────────────────────────────────────────

type fakeCreator struct {
	allow       func(host string) (bool, bool) // allowed, fail
	route       func(host string) (creatorv1.EdgeRoute, bool)
	allowCalls  atomic.Int64
	routeCalls  atomic.Int64
	badCallerOK atomic.Int64

	mu      sync.Mutex
	nodes   creatorv1.EdgeNodes
	mainKey string
	reports []creatorv1.EdgeStatus
}

func (f *fakeCreator) setNodes(n creatorv1.EdgeNodes) {
	f.mu.Lock()
	defer f.mu.Unlock()
	n.Edges = append([]creatorv1.EdgeNode(nil), n.Edges...)
	f.nodes = n
}

// key is edged's tunnel key as it last gave it.
func (f *fakeCreator) key() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.mainKey
}

func (f *fakeCreator) serve(t *testing.T, url string) {
	t.Helper()
	conn, err := natsx.Connect(url, "fake-creator", quiet(), natsx.WithIdentity(testKeys["creator"], testRegistry()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(conn.Close)
	check := func(c creatorv1.Caller) bool {
		return c.ServiceID == "edge"
	}
	fail := errorsv1.Fail[struct{}](errorsv1.New(errorsv1.CodeUnavailable, "boom"))
	if err := conn.QueueRespond(creatorv1.SubjEdgeNodes, "t", func(_ context.Context, b []byte) (any, error) {
		req, err := natsx.Decode[creatorv1.EdgeNodesRequest](b)
		if err != nil || !check(req.Caller) {
			return errorsv1.Fail[struct{}](errorsv1.New(errorsv1.CodePermissionDenied, "no")), nil
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		f.mainKey = req.MainKey
		return errorsv1.Ok(f.nodes), nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := conn.QueueRespond(creatorv1.SubjEdgeReport, "t", func(_ context.Context, b []byte) (any, error) {
		req, err := natsx.Decode[creatorv1.EdgeReport](b)
		if err != nil || !check(req.Caller) {
			return errorsv1.Fail[struct{}](errorsv1.New(errorsv1.CodePermissionDenied, "no")), nil
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		f.reports = append(f.reports, req.Edges...)
		return errorsv1.Ok(creatorv1.EdgeReported{Saved: true}), nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := conn.QueueRespond(creatorv1.SubjEdgeAllow, "t", func(_ context.Context, b []byte) (any, error) {
		f.allowCalls.Add(1)
		req, err := natsx.Decode[creatorv1.EdgeHostRequest](b)
		if err != nil || !check(req.Caller) {
			return errorsv1.Fail[struct{}](errorsv1.New(errorsv1.CodePermissionDenied, "no")), nil
		}
		ok, bad := f.allow(req.Host)
		if bad {
			return fail, nil
		}
		return errorsv1.Ok(creatorv1.EdgeAllow{Allowed: ok}), nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := conn.QueueRespond(creatorv1.SubjEdgeRoute, "t", func(_ context.Context, b []byte) (any, error) {
		f.routeCalls.Add(1)
		req, err := natsx.Decode[creatorv1.EdgeHostRequest](b)
		if err != nil || !check(req.Caller) {
			return errorsv1.Fail[struct{}](errorsv1.New(errorsv1.CodePermissionDenied, "no")), nil
		}
		r, bad := f.route(req.Host)
		if bad {
			return fail, nil
		}
		return errorsv1.Ok(r), nil
	}); err != nil {
		t.Fatal(err)
	}
}

// ── a running edge ─────────────────────────────────────────────────────────

type edge struct {
	httpAddr, httpsAddr, healthAddr string
	certDir                         string
	pool                            *x509.CertPool
}

func startEdge(t *testing.T, natsURL, hmac string, mut func(*config)) *edge {
	t.Helper()
	if hmac != "" {
		setEdgeIdentity(t)
	} else {
		t.Setenv("SERVICE_SIGNING_KEY", "")
		t.Setenv("SERVICE_PUBLIC_KEYS", "")
	}
	e := &edge{httpAddr: freeAddr(t), httpsAddr: freeAddr(t), healthAddr: freeAddr(t), certDir: t.TempDir()}
	cfg := config{
		NATSURL: natsURL, ServiceID: "edge", CertDir: e.certDir, ACMEMode: "local", TLSMode: tlsDirect,
		BotsDomain: "bots.test", HTTPAddr: e.httpAddr, HTTPSAddr: e.httpsAddr, HealthAddr: e.healthAddr,
		MaxBody: 1024, Instance: "t", LogLevel: slog.LevelDebug,
	}
	if mut != nil {
		mut(&cfg)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- run(ctx, cfg, quiet(), nil) }()
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(20 * time.Second):
			t.Error("edge did not shut down")
		}
	})
	for deadline := time.Now().Add(15 * time.Second); ; {
		resp, err := http.Get("http://" + e.healthAddr + "/readyz")
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == 200 {
				break
			}
		}
		select {
		case err := <-done:
			t.Fatalf("edge exited: %v", err)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("edge never became ready")
		}
		time.Sleep(50 * time.Millisecond)
	}
	pem, err := os.ReadFile(filepath.Join(e.certDir, "local-ca", "ca.crt"))
	if err != nil {
		t.Fatal(err)
	}
	e.pool = x509.NewCertPool()
	if !e.pool.AppendCertsFromPEM(pem) {
		t.Fatal("bad CA pem")
	}
	return e
}

func (e *edge) tlsConfig(host string) *tls.Config {
	return &tls.Config{RootCAs: e.pool, ServerName: host, MinVersion: tls.VersionTLS12}
}

func (e *edge) client() *http.Client {
	return &http.Client{
		Timeout: 15 * time.Second,
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return (&net.Dialer{}).DialContext(ctx, "tcp", e.httpsAddr)
			},
			TLSClientConfig:   &tls.Config{RootCAs: e.pool, MinVersion: tls.VersionTLS12},
			DisableKeepAlives: true,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

func (e *edge) handshake(host string) (*tls.Conn, error) {
	d := &tls.Dialer{Config: e.tlsConfig(host)}
	c, err := d.DialContext(context.Background(), "tcp", e.httpsAddr)
	if err != nil {
		return nil, err
	}
	return c.(*tls.Conn), nil
}

func hasStoredCert(dir, host string) bool {
	found := false
	_ = filepath.Walk(filepath.Join(dir, "certificates"), func(p string, _ os.FileInfo, _ error) error {
		if strings.Contains(p, host) {
			found = true
		}
		return nil
	})
	return found
}

// recorder is an upstream that remembers the last request's headers.
type recorder struct {
	srv  *httptest.Server
	mu   sync.Mutex
	last http.Header
	host string
	body int
}

func newRecorder(t *testing.T) *recorder {
	r := &recorder{}
	r.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		if q.Header.Get("Upgrade") == "websocket" {
			conn, rw, err := w.(http.Hijacker).Hijack()
			if err != nil {
				return
			}
			defer conn.Close()
			rw.WriteString("HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n\r\n")
			rw.Flush()
			buf := make([]byte, 4)
			if _, err := io.ReadFull(rw, buf); err == nil {
				conn.Write([]byte(strings.ToUpper(string(buf))))
			}
			return
		}
		n, _ := io.Copy(io.Discard, q.Body)
		r.mu.Lock()
		r.last, r.host, r.body = q.Header.Clone(), q.Host, int(n)
		r.mu.Unlock()
		w.Header().Set("X-Product", "yes")
		fmt.Fprint(w, "hello from product")
	}))
	t.Cleanup(r.srv.Close)
	return r
}

func standard(up string) *fakeCreator {
	return &fakeCreator{
		allow: func(h string) (bool, bool) {
			return h == "app.example.com" || h == "err.example.com" || h == "s.example.com" || h == "x.example.com", false
		},
		route: func(h string) (creatorv1.EdgeRoute, bool) {
			switch {
			case h == "app.example.com" || strings.HasSuffix(h, ".bots.test"):
				return creatorv1.EdgeRoute{Found: true, Host: h, Instance: "inst-1", Server: "s1", Upstream: up, Canonical: "https://app.example.com"}, false
			case h == "err.example.com":
				return creatorv1.EdgeRoute{}, true
			case h == "s.example.com":
				return creatorv1.EdgeRoute{Found: true, Host: h, Instance: "inst-2", Upstream: "https://secure.internal:8082"}, false
			}
			return creatorv1.EdgeRoute{Found: false}, false
		},
	}
}

// ── tests ──────────────────────────────────────────────────────────────────

func TestAllowedHostGetsACertificateAndIsProxied(t *testing.T) {
	url := broker(t)
	up := newRecorder(t)
	fc := standard(up.srv.URL)
	fc.serve(t, url)
	e := startEdge(t, url, secret, nil)

	req, _ := http.NewRequest("GET", "https://app.example.com/a/b?q=1", nil)
	req.Header.Set("X-Forwarded-For", "6.6.6.6")
	req.Header.Set("X-Forwarded-Host", "evil.example")
	req.Header.Set("X-Forwarded-Proto", "gopher")
	req.Header.Set("X-Real-IP", "7.7.7.7")
	req.Header.Set("Forwarded", "for=8.8.8.8;host=evil")
	req.Header.Set("X-Platform-Instance", "spoofed")
	resp, err := e.client().Do(req)
	if err != nil {
		t.Fatal(err) // includes chain verification against the local CA
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 || string(b) != "hello from product" || resp.Header.Get("X-Product") != "yes" {
		t.Fatalf("status=%d body=%q", resp.StatusCode, b)
	}
	if resp.TLS == nil || len(resp.TLS.VerifiedChains) == 0 {
		t.Fatal("no verified chain")
	}
	h := up.last
	if got := h.Get("X-Forwarded-For"); got != "127.0.0.1" {
		t.Errorf("X-Forwarded-For=%q", got)
	}
	if h.Get("X-Forwarded-Proto") != "https" || h.Get("X-Forwarded-Host") != "app.example.com" {
		t.Errorf("proto=%q host=%q", h.Get("X-Forwarded-Proto"), h.Get("X-Forwarded-Host"))
	}
	if f := h.Get("Forwarded"); f != "for=127.0.0.1;proto=https;host=app.example.com" {
		t.Errorf("Forwarded=%q", f)
	}
	if h.Get("X-Real-Ip") != "" {
		t.Errorf("X-Real-IP leaked: %q", h.Get("X-Real-Ip"))
	}
	if h.Get("X-Platform-Instance") != "inst-1" || h.Get("X-Platform-Canonical") != "https://app.example.com" {
		t.Errorf("platform headers: %q %q", h.Get("X-Platform-Instance"), h.Get("X-Platform-Canonical"))
	}
	if len(h.Values("X-Forwarded-For")) != 1 {
		t.Errorf("several XFF: %v", h.Values("X-Forwarded-For"))
	}
	if up.host != strings.TrimPrefix(up.srv.URL, "http://") {
		t.Errorf("upstream saw Host %q", up.host)
	}
}

func TestDeniedHostGetsNoCertificateAndDecisionsAreCached(t *testing.T) {
	url := broker(t)
	fc := standard("http://127.0.0.1:1")
	fc.serve(t, url)
	e := startEdge(t, url, secret, nil)

	for i := 0; i < 3; i++ {
		if c, err := e.handshake("evil.example.com"); err == nil {
			c.Close()
			t.Fatal("handshake for a denied host succeeded")
		}
	}
	if hasStoredCert(e.certDir, "evil.example.com") {
		t.Fatal("a certificate was stored for a denied host")
	}
	if n := fc.allowCalls.Load(); n != 1 {
		t.Fatalf("negative answer not cached: %d edge.allow calls", n)
	}
	// A positive answer is cached too, and the issued cert is reused.
	for i := 0; i < 3; i++ {
		c, err := e.handshake("x.example.com")
		if err != nil {
			t.Fatal(err)
		}
		c.Close()
	}
	if n := fc.allowCalls.Load(); n != 2 {
		t.Fatalf("expected 2 edge.allow calls in total, got %d", n)
	}
}

func TestCreatorUnreachableMeansDenied(t *testing.T) {
	url := broker(t) // nobody answers edge.allow
	e := startEdge(t, url, secret, nil)
	start := time.Now()
	if c, err := e.handshake("app.example.com"); err == nil {
		c.Close()
		t.Fatal("handshake succeeded without creator")
	}
	if time.Since(start) > 10*time.Second {
		t.Fatalf("took %v", time.Since(start))
	}
	if hasStoredCert(e.certDir, "app.example.com") {
		t.Fatal("certificate stored")
	}
}

func TestCreatorErrorOnAllowMeansDenied(t *testing.T) {
	url := broker(t)
	fc := &fakeCreator{allow: func(string) (bool, bool) { return false, true }, route: func(string) (creatorv1.EdgeRoute, bool) { return creatorv1.EdgeRoute{}, true }}
	fc.serve(t, url)
	e := startEdge(t, url, secret, nil)
	if c, err := e.handshake("app.example.com"); err == nil {
		c.Close()
		t.Fatal("handshake succeeded")
	}
}

func TestRoutingFailures(t *testing.T) {
	url := broker(t)
	up := newRecorder(t)
	fc := standard(up.srv.URL)
	fc.allow = func(string) (bool, bool) { return true, false }
	fc.serve(t, url)
	e := startEdge(t, url, secret, nil)
	c := e.client()

	get := func(host string) (*http.Response, string) {
		resp, err := c.Get("https://" + host + "/")
		if err != nil {
			t.Fatalf("%s: %v", host, err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp, string(b)
	}
	if resp, body := get("unknown.example.com"); resp.StatusCode != 404 || len(body) > 40 || resp.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Errorf("unknown host: %d %q %v", resp.StatusCode, body, resp.Header)
	}
	if resp, _ := get("err.example.com"); resp.StatusCode != 502 {
		t.Errorf("creator error: %d", resp.StatusCode)
	}
	if resp, _ := get("s.example.com"); resp.StatusCode != 502 {
		t.Errorf("https upstream must be refused: %d", resp.StatusCode)
	}
	if resp, _ := get("app.example.com"); resp.StatusCode != 200 {
		t.Errorf("control: %d", resp.StatusCode)
	}
	// Route answers are cached: three more requests, no more NATS calls.
	before := fc.routeCalls.Load()
	for i := 0; i < 3; i++ {
		get("app.example.com")
		get("unknown.example.com")
	}
	if got := fc.routeCalls.Load(); got != before {
		t.Errorf("route not cached: %d -> %d", before, got)
	}
	// Edge-generated pages carry no HSTS; product responses are untouched.
	resp, _ := get("app.example.com")
	if resp.Header.Get("Strict-Transport-Security") != "" {
		t.Error("edge must not add HSTS")
	}
}

func TestBodyIsCapped(t *testing.T) {
	url := broker(t)
	up := newRecorder(t)
	fc := standard(up.srv.URL)
	fc.serve(t, url)
	e := startEdge(t, url, secret, nil) // MAX_BODY_BYTES = 1024

	post := func(n int) int {
		resp, err := e.client().Post("https://app.example.com/up", "application/octet-stream", strings.NewReader(strings.Repeat("a", n)))
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		io.Copy(io.Discard, resp.Body)
		return resp.StatusCode
	}
	if c := post(512); c != 200 {
		t.Errorf("small body: %d", c)
	}
	if c := post(4096); c != 413 {
		t.Errorf("big body: %d", c)
	}
}

func TestWebSocketUpgradePassesThrough(t *testing.T) {
	url := broker(t)
	up := newRecorder(t)
	fc := standard(up.srv.URL)
	fc.serve(t, url)
	e := startEdge(t, url, secret, nil)

	cfg := e.tlsConfig("app.example.com")
	cfg.NextProtos = []string{"http/1.1"}
	conn, err := tls.Dial("tcp", e.httpsAddr, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(10 * time.Second))
	fmt.Fprint(conn, "GET /ws HTTP/1.1\r\nHost: app.example.com\r\nConnection: Upgrade\r\nUpgrade: websocket\r\nSec-WebSocket-Version: 13\r\nSec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\n\r\n")
	br := bufio.NewReader(conn)
	line, err := br.ReadString('\n')
	if err != nil || !strings.Contains(line, "101") {
		t.Fatalf("status line %q err=%v", line, err)
	}
	for {
		l, err := br.ReadString('\n')
		if err != nil {
			t.Fatal(err)
		}
		if l == "\r\n" {
			break
		}
	}
	fmt.Fprint(conn, "ping")
	got := make([]byte, 4)
	if _, err := io.ReadFull(br, got); err != nil || string(got) != "PING" {
		t.Fatalf("echo %q err=%v", got, err)
	}
}

func TestPort80RedirectsAndServesChallenges(t *testing.T) {
	url := broker(t)
	fc := standard("http://127.0.0.1:1")
	fc.serve(t, url)
	e := startEdge(t, url, secret, nil)
	c := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }, Timeout: 10 * time.Second}

	resp, err := c.Get("http://" + e.httpAddr + "/some/path?x=1")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	loc := resp.Header.Get("Location")
	if resp.StatusCode != http.StatusPermanentRedirect || !strings.HasPrefix(loc, "https://127.0.0.1/some/path?x=1") {
		t.Fatalf("status=%d location=%q", resp.StatusCode, loc)
	}

	// A challenge another replica (or this one) put in storage is answered.
	dir := filepath.Join(e.certDir, "acme", "edged-local-ca", "challenge_tokens")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	chal, _ := json.Marshal(map[string]any{
		"type": "http-01", "token": "tok123", "keyAuthorization": "tok123.thumb",
		"identifier": map[string]string{"type": "dns", "value": "chal.example.com"},
	})
	if err := os.WriteFile(filepath.Join(dir, "chal.example.com.json"), chal, 0o644); err != nil {
		t.Fatal(err)
	}
	req, _ := http.NewRequest("GET", "http://"+e.httpAddr+"/.well-known/acme-challenge/tok123", nil)
	req.Host = "chal.example.com"
	resp, err = c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || string(b) != "tok123.thumb" {
		t.Fatalf("challenge: %d %q", resp.StatusCode, b)
	}
	// Wrong host for that token: not answered (falls through to the redirect).
	req.Host = "other.example.com"
	resp, _ = c.Do(req)
	resp.Body.Close()
	if resp.StatusCode == 200 {
		t.Fatal("challenge answered for the wrong host")
	}
}

func TestWildcardServesDefaultSubdomainsWithoutAsking(t *testing.T) {
	url := broker(t)
	up := newRecorder(t)
	fc := standard(up.srv.URL)
	fc.serve(t, url)
	e := startEdge(t, url, secret, nil)

	conn, err := e.handshake("abc123.bots.test")
	if err != nil {
		t.Fatal(err)
	}
	leaf := conn.ConnectionState().PeerCertificates[0]
	conn.Close()
	if !contains(leaf.DNSNames, "*.bots.test") {
		t.Fatalf("leaf names %v", leaf.DNSNames)
	}
	resp, err := e.client().Get("https://abc123.bots.test/")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("status %d", resp.StatusCode)
	}
	if n := fc.allowCalls.Load(); n != 0 {
		t.Fatalf("edge.allow was called %d times for a default subdomain", n)
	}
	// Two labels below the bots domain are not covered by the wildcard: denied, not issued.
	if c, err := e.handshake("a.b.bots.test"); err == nil {
		c.Close()
		t.Fatal("nested name under the bots domain got a certificate")
	}
	if n := fc.allowCalls.Load(); n != 0 {
		t.Fatalf("names under the bots domain must not reach creator: %d", n)
	}
}

func TestNoIdentityDeniesEverything(t *testing.T) {
	url := broker(t)
	up := newRecorder(t)
	fc := standard(up.srv.URL)
	fc.serve(t, url)
	e := startEdge(t, url, "", nil)

	if c, err := e.handshake("app.example.com"); err == nil {
		c.Close()
		t.Fatal("handshake succeeded with no identity")
	}
	// Even a default subdomain cannot be routed: nothing is forwarded.
	resp, err := e.client().Get("https://abc.bots.test/")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode == 200 {
		t.Fatal("proxied without an identity")
	}
	if fc.allowCalls.Load()+fc.routeCalls.Load() != 0 {
		t.Fatal("edge asked creator without a key")
	}
}

func TestHealth(t *testing.T) {
	url := broker(t)
	standard("http://127.0.0.1:1").serve(t, url)
	e := startEdge(t, url, secret, nil)
	for _, p := range []string{"/healthz", "/readyz"} {
		resp, err := http.Get("http://" + e.healthAddr + p)
		if err != nil || resp.StatusCode != 200 {
			t.Fatalf("%s: %v %v", p, err, resp)
		}
		resp.Body.Close()
	}
	// The admin/panel surface is not on the public listeners.
	resp, err := e.client().Get("https://abc.bots.test/healthz")
	if err == nil {
		defer resp.Body.Close()
		if resp.Header.Get("Content-Type") == "application/json" {
			t.Fatal("health served on the public listener")
		}
	}
}

func contains(s []string, v string) bool {
	for _, x := range s {
		if x == v {
			return true
		}
	}
	return false
}
