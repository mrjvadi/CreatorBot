package inbox

import (
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/mrjvadi/edge/internal/proxy"
)

func TestTheDirectWayGivesTheBotsOwnAnswer(t *testing.T) {
	r := newRig(t)
	w := r.call("POST", webhook, "a=1", proxy.HeaderReceived, "2001-01-01T00:00:00Z", "X-Forwarded-For", "6.6.6.6")
	if w.Code != 200 || w.Body.String() != "bot says ok" || w.Header().Get(proxy.HeaderPayFrom) != "" {
		t.Fatalf("%d %q %v", w.Code, w.Body, w.Header())
	}
	got := r.main.calls()
	if len(got) != 1 || got[0].at != "" || got[0].xff != "192.0.2.1" || got[0].host != host || len(r.files()) != 0 {
		t.Fatalf("%+v", got)
	}
}

func TestKeptWhileTheBotIsDownThenDeliveredOnceInOrderWithTheSameBytes(t *testing.T) {
	r := newRig(t)
	r.main.set(502, true)
	bodies := []string{`{"order_id":"one", "n": 1}`, `{"order_id":"two"}`}
	for _, b := range bodies {
		w := r.call("POST", webhook+"?a=%2F&b=1", b, "X-Nowpayments-Sig", sign(b), "Cookie", "s=1")
		if w.Code != 200 {
			t.Fatalf("the gateway got %d", w.Code)
		}
	}
	// The gateway's own retry while one waits.
	r.call("POST", webhook+"?a=%2F&b=1", bodies[0], "X-Nowpayments-Sig", sign(bodies[0]))
	if n := r.box.Snapshot().Waiting; n != 2 {
		t.Fatalf("waiting %d", n)
	}
	for _, path := range r.files() {
		raw, _ := os.ReadFile(path)
		info, _ := os.Stat(path)
		if strings.Contains(string(raw), "order_id") || info.Mode().Perm() != 0o600 {
			t.Fatalf("not sealed, or %v", info.Mode())
		}
	}
	r.main.set(0, false)
	r.sendUntil(r.empty)
	got := r.main.calls()
	if len(got) != 2 {
		t.Fatalf("%+v", got)
	}
	for i, c := range got {
		if c.body != bodies[i] || c.sign != sign(c.body) || c.uri != webhook+"?a=%2F&b=1" || c.host != host {
			t.Fatalf("call %d: %+v", i, c)
		}
		if _, err := time.Parse(time.RFC3339, c.at); err != nil {
			t.Fatalf("no time: %+v", c)
		}
	}
	if s := r.box.Snapshot(); s.Delivered != 2 || s.GivenUp != 0 || len(r.files()) != 0 {
		t.Fatalf("%+v", s)
	}
	for _, secretThing := range []string{id, "order_id", sign(bodies[0]), "a=%2F"} {
		if strings.Contains(r.logs.String(), secretThing) {
			t.Fatalf("logged %q", secretThing)
		}
	}
}

func TestOnlyTheHeadersASignatureNeedsAreKept(t *testing.T) {
	h := http.Header{}
	for _, name := range []string{"Content-Type", "User-Agent", "Authorization", "X-Api-Key", "X-Signature",
		"X-Webhook-Signature", "X-Nowpayments-Sig", "X-Rialit-Event", "X-Rialit-Delivery", "Cookie", "X-Forwarded-For"} {
		h.Set(name, "v")
	}
	got := kept(h)
	if len(got) != 9 || got.Get("Cookie") != "" || got.Get("X-Forwarded-For") != "" {
		t.Fatalf("%v", got)
	}
}

func TestTheMainServerAwayAndTheEdgeRestarted(t *testing.T) {
	r := newRig(t)
	r.setDown(true)
	w := r.call("GET", "/pay/r/"+id+"?Status=OK", "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), host) || !strings.Contains(w.Body.String(), "بررسی") {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if w := r.call("POST", "/pay/deposit/"+id, `{"sms":"x"}`, "X-Api-Key", "k"); w.Code != 200 {
		t.Fatalf("%d", w.Code)
	}
	r.open() // restart: the main server is still away, its names are remembered
	if w := r.call("POST", "/pay/deposit/"+id, `{"sms":"y"}`); w.Code != 200 || r.box.Snapshot().Waiting != 3 {
		t.Fatalf("%d %+v", w.Code, r.box.Snapshot())
	}
	r.setDown(false)
	r.sendUntil(r.empty)
	if got := r.main.calls(); len(got) != 3 || got[0].uri != "/pay/r/"+id+"?Status=OK" || got[2].body != `{"sms":"y"}` {
		t.Fatalf("%+v", got)
	}
}

func TestOnlyTheBotsOwnWordDropsACall(t *testing.T) {
	r := newRig(t)
	r.main.set(502, true)
	r.call("POST", webhook, "x")
	tries := func() int {
		r.box.store.mu.Lock()
		defer r.box.store.mu.Unlock()
		if len(r.box.store.items) == 0 {
			return -1
		}
		return r.box.store.items[0].tries
	}
	for _, a := range []struct {
		status int
		own    bool
	}{{404, true}, {400, true}, {500, false}, {429, false}} {
		r.main.set(a.status, a.own)
		before := tries()
		r.sendUntil(func() bool { return tries() > before })
	}
	r.main.set(404, false) // the bot itself does not know it
	r.sendUntil(r.empty)
	if s := r.box.Snapshot(); s.Delivered != 1 {
		t.Fatalf("%+v", s)
	}
}

func TestA404OfTheProxyOnTheDirectWayIsKept(t *testing.T) {
	r := newRig(t)
	r.main.set(404, true)
	if w := r.call("POST", webhook, "x"); w.Code != 200 || r.box.Snapshot().Waiting != 1 {
		t.Fatalf("%d %+v", w.Code, r.box.Snapshot())
	}
	r.main.set(404, false)
	if w := r.call("POST", webhook, "y"); w.Code != 404 || r.box.Snapshot().Waiting != 1 {
		t.Fatalf("the bot's own 404: %d", w.Code)
	}
}

func TestNothingIsKeptForAStrangersNameOrAnOlderMainServer(t *testing.T) {
	r := newRig(t)
	r.setDown(true)
	req := httptest.NewRequest("POST", "https://other.bots.test"+webhook, strings.NewReader("x"))
	w := httptest.NewRecorder()
	r.box.ServeHTTP(w, req)
	if w.Code != 502 || len(r.files()) != 0 {
		t.Fatalf("unknown host: %d", w.Code)
	}
	r.box.MainTakesPayments(false)
	if w := r.call("POST", webhook, "x"); w.Code != 502 || len(r.files()) != 0 {
		t.Fatalf("older main server: %d", w.Code)
	}
}

func TestAFloodAFullDiskAndAnOversizedBodyAreRefused(t *testing.T) {
	r := newRig(t)
	r.setDown(true)
	for i := range perMinute {
		if w := r.call("POST", webhook, strconv.Itoa(i)); w.Code != 200 {
			t.Fatalf("call %d: %d", i, w.Code)
		}
	}
	if w := r.call("POST", webhook, "one more"); w.Code != 503 || w.Header().Get("Retry-After") == "" {
		t.Fatalf("flood: %d", w.Code)
	}
	if w := r.call("POST", webhook, "0"); w.Code != 200 {
		t.Fatalf("a repeat of a kept call: %d", w.Code)
	}
	s := r.box.Snapshot()
	if s.Waiting != perMinute || s.LastRefused.IsZero() || s.LastRefusedHost != host {
		t.Fatalf("%+v", s)
	}
	r.open()
	r.box.store.max = r.box.store.size
	r.setDown(true)
	if w := r.call("POST", webhook, "full"); w.Code != 503 || r.box.Snapshot().Waiting != perMinute {
		t.Fatalf("full: %d", w.Code)
	}
	req := httptest.NewRequest("POST", "https://"+host+webhook, strings.NewReader(strings.Repeat("a", proxy.MaxPayBody+1)))
	req.ContentLength = -1
	w := httptest.NewRecorder()
	r.box.ServeHTTP(w, req)
	if w.Code != 413 {
		t.Fatalf("oversize: %d", w.Code)
	}
}

func TestAfterThreeDaysACallIsGivenUp(t *testing.T) {
	r := newRig(t)
	r.setDown(true)
	r.call("POST", webhook, "x")
	r.box.store.now = func() time.Time { return time.Now().Add(keepFor + time.Minute) }
	r.sendUntil(r.empty)
	r.open()
	s := r.box.Snapshot()
	if s.GivenUp != 1 || s.LastGivenUpHost != host || s.LastGivenUp.IsZero() || len(r.files()) != 0 {
		t.Fatalf("%+v", s)
	}
}
