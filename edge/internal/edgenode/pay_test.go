package edgenode

import (
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"

	"github.com/mrjvadi/edge/internal/inbox"
	"github.com/mrjvadi/edge/internal/proxy"
	"github.com/mrjvadi/edge/internal/tunnel"
)

type oneBot struct{ upstream string }

func (o oneBot) Allow(context.Context, string) (bool, error) { return true, nil }

func (o oneBot) Route(context.Context, string) (creatorv1.EdgeRoute, error) {
	return creatorv1.EdgeRoute{Found: true, Upstream: o.upstream, Instance: "i1"}, nil
}

// The edge's forwarder against the main server's real proxy: a bot that is
// down, then up.
func TestAPaymentCallSurvivesABotRestartThroughTheMainServersProxy(t *testing.T) {
	var up atomic.Bool
	var delivered atomic.Int64
	bot := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !up.Load() {
			panic(http.ErrAbortHandler)
		}
		body, _ := io.ReadAll(r.Body)
		if string(body) == `{"a":1}` && r.URL.Path == "/pay/deposit/AbCdEfGhIjKlMnOpQrStUvWx" &&
			r.Header.Get(proxy.HeaderReceived) != "" {
			delivered.Add(1)
		}
	}))
	defer bot.Close()
	log := slog.New(slog.DiscardHandler)
	main := proxy.New(oneBot{upstream: bot.URL}, log, 1<<20, nil)
	main.CustomerOnly = true
	main.TrustedProxies = []netip.Prefix{netip.MustParsePrefix("127.0.0.0/8")}
	edged := httptest.NewServer(main)
	defer edged.Close()
	dial := func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, edged.Listener.Addr().String())
	}
	box, err := inbox.New(inbox.Options{Dir: t.TempDir(), Target: mainURL(tunnel.SubPort), Dial: dial, Log: log})
	if err != nil {
		t.Fatal(err)
	}
	box.MainTakesPayments(true)
	box.Confirm("abcdefghij.bots.test")
	front := forward(dial, box, log)
	call := func() int {
		req := httptest.NewRequest("POST", "https://abcdefghij.bots.test/pay/deposit/AbCdEfGhIjKlMnOpQrStUvWx",
			strings.NewReader(`{"a":1}`))
		req.ContentLength = -1
		w := httptest.NewRecorder()
		front.ServeHTTP(w, req)
		return w.Code
	}
	if code := call(); code != 200 || box.Snapshot().Waiting != 1 {
		t.Fatalf("bot down: %d %+v", code, box.Snapshot())
	}
	up.Store(true)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); box.Run(ctx) }()
	defer func() { cancel(); <-done }()
	for end := time.Now().Add(20 * time.Second); box.Snapshot().Waiting != 0; time.Sleep(50 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("not delivered")
		}
	}
	if delivered.Load() != 1 || box.Snapshot().Delivered != 1 {
		t.Fatalf("delivered %d", delivered.Load())
	}
}
