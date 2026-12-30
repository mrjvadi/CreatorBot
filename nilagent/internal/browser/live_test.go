package browser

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
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/mrjvadi/platform-sdk-go/netguard"
)

// TestLiveBrowserReachesOnlyWhatTheGuardAllows needs a headless-shell started
// on the host network with --proxy-server=http://$LIVE_PROXY_ADDR and
// --proxy-bypass-list=<-loopback> (nilagent/README.md).
func TestLiveBrowserReachesOnlyWhatTheGuardAllows(t *testing.T) {
	cdpURL, proxyAddr := os.Getenv("LIVE_BROWSER_URL"), os.Getenv("LIVE_PROXY_ADDR")
	if cdpURL == "" || proxyAddr == "" {
		t.Skip("LIVE browser not given: set LIVE_BROWSER_URL and LIVE_PROXY_ADDR")
	}
	var secretHits atomic.Int32
	secret := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		secretHits.Add(1)
		_, _ = io.WriteString(w, "TOPSECRET")
	}))
	defer secret.Close()
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/redirect" {
			http.Redirect(w, r, secret.URL, http.StatusFound)
			return
		}
		w.Header().Set("Content-Type", "text/html")
		_, _ = io.WriteString(w, `<title>js</title><body><div id=x></div><img src="`+secret.URL+`/img"><iframe src="`+secret.URL+`"></iframe>
<script>document.getElementById('x').innerText='rendered by script';fetch('`+secret.URL+`',{mode:'no-cors'})</script></body>`)
	}))
	defer web.Close()
	u, _ := url.Parse(web.URL)
	port, _ := strconv.Atoi(u.Port())
	guard := &netguard.Guard{Allow: func(a netip.AddrPort) bool { return a.Addr().IsLoopback() && int(a.Port()) == port }}
	l, err := net.Listen("tcp", proxyAddr)
	if err != nil {
		t.Fatal(err)
	}
	px := &http.Server{Handler: netguard.NewProxy(guard, slog.New(slog.DiscardHandler))}
	go func() { _ = px.Serve(l) }()
	defer px.Close()

	b := New(cdpURL)
	ctx := context.Background()
	if err := b.Ping(ctx); err != nil {
		t.Fatal(err)
	}
	p, err := b.Render(ctx, web.URL)
	if err != nil || p.Title != "js" || !strings.Contains(p.Text, "rendered by script") {
		t.Fatal(p, err)
	}
	shot, err := b.Screenshot(ctx, web.URL)
	if err != nil || len(shot) < 1000 || string(shot[:2]) != "\xff\xd8" {
		t.Fatal(len(shot), err)
	}
	for _, target := range []string{secret.URL, web.URL + "/redirect"} {
		if p, err := b.Render(ctx, target); err == nil && strings.Contains(p.Text, "TOPSECRET") {
			t.Error("the browser read a refused address through", target)
		}
	}
	if _, err := b.Render(ctx, "file:///etc/passwd"); !errors.Is(err, netguard.ErrForbidden) {
		t.Error("file url:", err)
	}
	if n := secretHits.Load(); n != 0 {
		t.Errorf("the refused server was reached %d times", n)
	}
}
