package bottext

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/mrjvadi/products/kit/panelapi/panelapitest"
)

type panel struct {
	t     *testing.T
	mux   *http.ServeMux
	store *MemStore
	clock *clock
	audit []AuditEntry
	allow bool
}

func newPanel(t *testing.T) *panel {
	t.Helper()
	c := newClock()
	p := &panel{t: t, mux: http.NewServeMux(), store: NewMemStore(c.now), clock: c, allow: true}
	err := newBook(t, p.store, Options{Now: c.now}).Routes(p.mux, Access{
		Can:   func(*http.Request) bool { return p.allow },
		Actor: func(*http.Request) int64 { return 7 },
		Audit: func(_ context.Context, _ int64, e []AuditEntry) { p.audit = append(p.audit, e...) },
	})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func (p *panel) call(method, path, body string, want int) []byte {
	p.t.Helper()
	w := httptest.NewRecorder()
	p.mux.ServeHTTP(w, httptest.NewRequest(method, path, strings.NewReader(body)))
	if w.Code != want {
		p.t.Fatalf("%s %s: %d %s", method, path, w.Code, w.Body)
	}
	if w.Header().Get("Cache-Control") != "no-store" {
		p.t.Fatalf("%s %s may be cached", method, path)
	}
	return w.Body.Bytes()
}

func (p *panel) save(version int, key, value string, want int) []byte {
	p.t.Helper()
	body, err := json.Marshal(map[string]any{"version": version, "changes": []map[string]any{{"key": key, "value": value}}})
	if err != nil {
		p.t.Fatal(err)
	}
	return p.call("PUT", "/api/texts", string(body), want)
}

func TestOnlyASettingsAdminReadsOrWritesTexts(t *testing.T) {
	p := newPanel(t)
	p.allow = false
	for _, r := range [][2]string{{"GET", "/api/texts"}, {"PUT", "/api/texts"}, {"DELETE", "/api/texts/welcome?version=0"},
		{"POST", "/api/texts/preview"}, {"GET", "/api/texts/welcome/history"}, {"POST", "/api/texts/welcome/restore"}} {
		p.call(r[0], r[1], `{}`, http.StatusForbidden)
	}
}

func TestRoutesAreRefusedWithoutPermissionOrAudit(t *testing.T) {
	if err := newBook(t, NewMemStore(newClock().now), Options{}).Routes(http.NewServeMux(), Access{}); err == nil {
		t.Fatal("mounted without a permission check")
	}
}

func TestAWriteIsVersionedAuditedAndKeptInHistory(t *testing.T) {
	p := newPanel(t)
	panelapitest.NoNulls(t, "list", p.call("GET", "/api/texts", "", 200), "texts[].value", "buttons[].value")
	p.save(0, "welcome", "نسخهٔ یک", 200)
	p.save(0, "welcome", "دیرتر رسید", http.StatusConflict)
	p.save(1, "welcome", "نسخهٔ دو", 200)
	if len(p.audit) != 2 || *p.audit[1].Old.Value != "نسخهٔ یک" || *p.audit[1].New.Value != "نسخهٔ دو" {
		t.Fatalf("%+v", p.audit)
	}
	var h struct{ Items []Revision }
	if err := json.Unmarshal(p.call("GET", "/api/texts/welcome/history", "", 200), &h); err != nil || len(h.Items) != 2 || h.Items[0].Actor != 7 {
		t.Fatalf("%+v %v", h, err)
	}
	p.call("POST", "/api/texts/welcome/restore", `{"version":2,"revision":`+strconv.FormatInt(h.Items[1].ID, 10)+`}`, 200)
	p.call("DELETE", "/api/texts/welcome", "", http.StatusBadRequest)
	p.call("DELETE", "/api/texts/welcome?version=2", "", http.StatusConflict)
	p.call("DELETE", "/api/texts/welcome?version=3", "", 200)
	snap, err := p.store.Load(context.Background())
	if err != nil || len(snap.Overrides) != 0 || snap.Version != 4 {
		t.Fatalf("%+v %v", snap, err)
	}
}

func TestOnlyTheLastVersionsAreKept(t *testing.T) {
	p := newPanel(t)
	for i := range HistoryKept + 3 {
		override(t, p.store, "welcome", strconv.Itoa(i))
	}
	revs, err := p.store.History(context.Background(), "welcome")
	if err != nil || len(revs) != HistoryKept || *revs[0].Value != strconv.Itoa(HistoryKept+2) {
		t.Fatal(len(revs), err)
	}
}

func TestARefusedWriteSaysWhyAndChangesNothing(t *testing.T) {
	p := newPanel(t)
	body := p.save(0, "pay", "بدون مبلغ", http.StatusBadRequest)
	if !strings.Contains(string(body), `"error":"missing_value"`) || !strings.Contains(string(body), `"key":"pay"`) {
		t.Fatalf("%s", body)
	}
	p.save(0, "secret.token", "x", http.StatusBadRequest)
	p.call("GET", "/api/texts/secret.token/history", "", http.StatusNotFound)
	p.call("PUT", "/api/texts", `{"version":0,"changes":[{"key":"btn.paid","value":"x","data":"admin"}]}`, http.StatusBadRequest)
	if len(p.audit) != 0 {
		t.Fatal(p.audit)
	}
}

func TestPreviewStoresNothingAndShowsDraftsWithSamples(t *testing.T) {
	p := newPanel(t)
	out := p.call("POST", "/api/texts/preview", `{"drafts":[{"key":"welcome","value":"درود {first_name}"},{"key":"btn.buy","value":"/x"}],"preset":""}`, 200)
	var got preview
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatal(err)
	}
	if plain(got.Texts["welcome"].Nodes) != "درود سارا" || got.Buttons["btn.buy"].Problem == nil || got.Buttons["btn.buy"].Label != "خرید" {
		t.Fatalf("%s", out)
	}
	panelapitest.NoNulls(t, "preview", out)
	snap, err := p.store.Load(context.Background())
	if err != nil || snap.Version != 0 {
		t.Fatal(snap, err)
	}
}

func TestPreviewsAndWritesAreRateLimited(t *testing.T) {
	p := newPanel(t)
	for range previewsPerMinute {
		p.call("POST", "/api/texts/preview", `{}`, 200)
	}
	p.call("POST", "/api/texts/preview", `{}`, http.StatusTooManyRequests)
	for range writesPerMinute {
		p.call("PUT", "/api/texts", `{"version":99}`, http.StatusConflict)
	}
	p.call("PUT", "/api/texts", `{"version":99}`, http.StatusTooManyRequests)
}

func TestABodyOverTheLimitIsRefused(t *testing.T) {
	p := newPanel(t)
	p.save(0, "welcome", strings.Repeat("x", 70<<10), http.StatusBadRequest)
}

type failingStore struct{ *MemStore }

func (failingStore) Load(context.Context) (Snapshot, error) {
	return Snapshot{}, context.DeadlineExceeded
}

func TestAnInternalErrorIsNeverEchoed(t *testing.T) {
	c := newClock()
	mux := http.NewServeMux()
	err := newBook(t, failingStore{NewMemStore(c.now)}, Options{}).Routes(mux, Access{
		Can: func(*http.Request) bool { return true }, Actor: func(*http.Request) int64 { return 1 },
		Audit: func(context.Context, int64, []AuditEntry) {},
	})
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest("GET", "/api/texts", nil))
	if w.Code != 500 || strings.TrimSpace(w.Body.String()) != `{"error":"failed"}` {
		t.Fatal(w.Code, w.Body)
	}
}
