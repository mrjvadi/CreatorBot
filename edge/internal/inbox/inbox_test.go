package inbox

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mrjvadi/edge/internal/proxy"
)

const (
	host    = "abcdefghij.bots.test"
	id      = "AbCdEfGhIjKlMnOpQrStUvWx"
	webhook = "/pay/h/nowpayments/" + id
	secret  = "gateway-secret"
)

// fakeMain stands in for edged and the bot behind it.
type fakeMain struct {
	mu     sync.Mutex
	status int  // what it answers; 0 is 200
	own    bool // the answer is the proxy's, not the bot's
	got    []received
}

type received struct {
	uri, host, body, sign, at, xff string
}

func (f *fakeMain) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.own {
		w.Header().Set(proxy.HeaderPayFrom, "bot")
	}
	if f.status != 0 {
		w.WriteHeader(f.status)
		return
	}
	f.got = append(f.got, received{r.URL.RequestURI(), r.Host, string(body), r.Header.Get("X-Nowpayments-Sig"),
		r.Header.Get(proxy.HeaderReceived), r.Header.Get("X-Forwarded-For")})
	_, _ = io.WriteString(w, "bot says ok")
}

func (f *fakeMain) set(status int, own bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.status, f.own = status, own
}

func (f *fakeMain) calls() []received {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]received(nil), f.got...)
}

type rig struct {
	t    *testing.T
	main *fakeMain
	web  *httptest.Server
	dir  string
	down bool // the main server cannot be reached
	mu   sync.Mutex
	box  *Inbox
	logs *strings.Builder
}

func newRig(t *testing.T) *rig {
	r := &rig{t: t, main: &fakeMain{}, dir: t.TempDir(), logs: &strings.Builder{}}
	r.web = httptest.NewServer(r.main)
	t.Cleanup(r.web.Close)
	r.open()
	r.box.MainTakesPayments(true)
	r.box.Confirm(host)
	return r
}

type syncWriter struct {
	mu sync.Mutex
	w  *strings.Builder
}

func (s *syncWriter) Write(b []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.w.Write(b)
}

// open is a start of the edge on the same disk.
func (r *rig) open() {
	box, err := New(Options{Dir: r.dir, Target: r.web.URL, Log: slog.New(slog.NewTextHandler(&syncWriter{w: r.logs}, nil)),
		Dial: func(ctx context.Context, network, address string) (net.Conn, error) {
			r.mu.Lock()
			down := r.down
			r.mu.Unlock()
			if down {
				return nil, &net.OpError{Op: "dial", Err: os.ErrDeadlineExceeded}
			}
			return (&net.Dialer{}).DialContext(ctx, network, address)
		}})
	if err != nil {
		r.t.Fatal(err)
	}
	box.tick, box.spacing = 5*time.Millisecond, time.Millisecond
	r.box = box
}

func (r *rig) setDown(yes bool) {
	r.mu.Lock()
	r.down = yes
	r.mu.Unlock()
	r.box.client.CloseIdleConnections()
}

func (r *rig) call(method, uri, body string, header ...string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "https://"+host+uri, strings.NewReader(body))
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	if !proxy.AllowedRequest(req) {
		r.t.Fatalf("%s %s is not allowed", method, uri)
	}
	w := httptest.NewRecorder()
	r.box.ServeHTTP(w, req)
	return w
}

// due makes every kept call due now and runs the sender until f is true.
func (r *rig) sendUntil(f func() bool) {
	r.t.Helper()
	r.box.store.wake(host)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); r.box.Run(ctx) }()
	defer func() { cancel(); <-done }()
	for end := time.Now().Add(5 * time.Second); !f(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			r.t.Fatalf("not reached; waiting %d", r.box.Snapshot().Waiting)
		}
	}
}

func (r *rig) empty() bool { return r.box.Snapshot().Waiting == 0 }

func (r *rig) files() []string {
	got, _ := filepath.Glob(filepath.Join(r.dir, "*"+suffix))
	return got
}

func sign(body string) string {
	m := hmac.New(sha256.New, []byte(secret))
	m.Write([]byte(body))
	return hex.EncodeToString(m.Sum(nil))
}
