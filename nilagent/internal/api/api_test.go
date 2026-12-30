package api

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	panelv1 "github.com/mrjvadi/platform-contracts/panel/v1"
	"github.com/mrjvadi/products/kit/secretbox"

	"github.com/mrjvadi/nilagent/internal/llm"
	"github.com/mrjvadi/nilagent/internal/probe"
	"github.com/mrjvadi/nilagent/internal/providers"
	"github.com/mrjvadi/nilagent/internal/settings"
	"github.com/mrjvadi/nilagent/internal/store"
	"github.com/mrjvadi/nilagent/internal/testdb"
	"github.com/mrjvadi/nilagent/internal/tools"
)

const admin int64 = 7_000_000_001

type model struct{ err error }

func (m *model) Complete(context.Context, llm.Request) (llm.Answer, error) {
	return llm.Answer{Text: "سلام ۱۲"}, m.err
}

func (m *model) Models(context.Context) ([]string, error) { return []string{"aiFree", "other"}, m.err }

type world struct {
	t     *testing.T
	url   string
	store *store.Store
	key   ed25519.PrivateKey
	model *model
	now   time.Time
	api   *API
}

func newWorld(t *testing.T) *world {
	st, err := store.Open(context.Background(), testdb.New(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(st.Close)
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	w := &world{t: t, store: st, key: priv, model: &model{}, now: time.Date(2026, 12, 25, 9, 0, 0, 0, time.UTC)}
	now := func() time.Time { return w.now }
	current := func(ctx context.Context) (settings.Settings, error) {
		return st.Settings(ctx, settings.Default("aiFree"))
	}
	zone, err := time.LoadLocation("Asia/Tehran")
	if err != nil {
		t.Fatal(err)
	}
	box, err := secretbox.New(strings.Repeat("cd", 32))
	if err != nil {
		t.Fatal(err)
	}
	a := &API{Providers: providers.New(st, box), Store: st, Settings: current, Model: w.model, Models: w.model, Tools: &tools.Box{Now: now, Zone: zone},
		Probe:    &probe.Probe{Model: w.model, Now: now, ModelID: func(context.Context) string { return "aiFree" }},
		Identity: func() (string, bool, string) { return "NilAgent", true, "" },
		ReadsAll: func() bool { return false },
		Key:      pub, Admins: []int64{admin}, Zone: zone, Now: now, Log: slog.New(slog.DiscardHandler)}
	w.api = a
	srv := httptest.NewServer(a.Handler())
	t.Cleanup(srv.Close)
	w.url = srv.URL
	return w
}

func (w *world) token(instance string, id int64, at time.Time) string {
	tok, err := panelv1.Sign(w.key, panelv1.Identity{Instance: instance, TelegramID: id, IssuedAt: at, ExpiresAt: at.Add(time.Minute)})
	if err != nil {
		w.t.Fatal(err)
	}
	return tok
}

func (w *world) send(method, path, body, token string) (int, map[string]any, string) {
	req, err := http.NewRequest(method, w.url+path, strings.NewReader(body))
	if err != nil {
		w.t.Fatal(err)
	}
	req.Header.Set(panelv1.HeaderIdentity, token)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		w.t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	raw, _ := io.ReadAll(res.Body)
	var out map[string]any
	_ = json.Unmarshal(raw, &out)
	return res.StatusCode, out, string(raw)
}

func (w *world) do(method, path, body string) (int, map[string]any, string) {
	return w.send(method, path, body, w.token(Instance, admin, w.now))
}

func TestOnlyTheHubsSignedPlatformAdminGetsIn(t *testing.T) {
	w := newWorld(t)
	_, foreign, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	forged, err := panelv1.Sign(foreign, panelv1.Identity{Instance: Instance, TelegramID: admin, IssuedAt: w.now, ExpiresAt: w.now.Add(time.Minute)})
	if err != nil {
		t.Fatal(err)
	}
	refused := map[string]string{
		"no header": "", "another instance": w.token("platform-wallet", admin, w.now),
		"expired": w.token(Instance, admin, w.now.Add(-time.Hour)), "not an admin": w.token(Instance, admin+1, w.now),
		"another key": forged,
	}
	routes := []string{"GET /api/status", "POST /api/check", "GET /api/settings", "PUT /api/settings", "GET /api/models",
		"POST /api/try", "GET /api/people", "PUT /api/people/1", "DELETE /api/people/1/data", "GET /api/runs",
		"GET /api/providers", "POST /api/providers", "PUT /api/providers/1", "DELETE /api/providers/1", "POST /api/providers/1/test",
		"GET /api/groups", "GET /api/groups/-1", "PUT /api/groups/-1", "DELETE /api/groups/-1",
		"GET /api/knowledge", "GET /api/knowledge/1", "PUT /api/knowledge/1", "DELETE /api/knowledge/1", "POST /api/knowledge/1/refresh"}
	for name, tok := range refused {
		for _, route := range routes {
			method, path, _ := strings.Cut(route, " ")
			if code, _, _ := w.send(method, path, `{}`, tok); code != http.StatusForbidden {
				t.Errorf("%s: %s = %d", name, route, code)
			}
		}
	}
	if code, _, _ := w.do("GET", "/api/status", ""); code != http.StatusOK {
		t.Error("the admin is refused:", code)
	}
}

func TestListsAreNeverNullAndStatusHasTheShape(t *testing.T) {
	w := newWorld(t)
	for _, path := range []string{"/api/people", "/api/runs", "/api/knowledge", "/api/learned"} {
		if _, _, raw := w.do("GET", path, ""); !strings.Contains(raw, `"items":[]`) {
			t.Error(path, raw)
		}
	}
	_, got, raw := w.do("GET", "/api/status", "")
	for _, k := range []string{"bot", "model", "search", "browser", "today", "week", "active"} {
		if _, ok := got[k]; !ok {
			t.Error("status misses", k, raw)
		}
	}
	if len(got["week"].([]any)) != 7 || got["model"].(map[string]any)["id"] != "aiFree" {
		t.Error(raw)
	}
	_, got, raw = w.do("POST", "/api/check", "")
	if got["model"].(map[string]any)["ok"] != true || got["search"].(map[string]any)["error"] != "not_configured" || got["browser"].(map[string]any)["ok"] != false {
		t.Error(raw)
	}
}

func TestSettingsAreVersionedAndFieldsNamed(t *testing.T) {
	w := newWorld(t)
	_, got, raw := w.do("GET", "/api/settings", "")
	if got["version"] != float64(0) || !strings.Contains(raw, `"chat_ids":[]`) {
		t.Fatal(raw)
	}
	body := strings.Replace(raw, `"name":"Nil"`, `"name":"Nila"`, 1)
	code, got, raw := w.do("PUT", "/api/settings", body)
	if code != 200 || got["version"] != float64(1) {
		t.Fatal(code, raw)
	}
	if code, got, _ := w.do("PUT", "/api/settings", body); code != 409 || got["error"] == nil {
		t.Error("stale:", code)
	}
	bad := strings.Replace(strings.Replace(body, `"version":0`, `"version":1`, 1), `"max_steps":8`, `"max_steps":99`, 1)
	if code, got, _ := w.do("PUT", "/api/settings", bad); code != 422 || got["field"] != "limits.max_steps" {
		t.Error(code, got)
	}
}

func TestPeopleRunsAndErasing(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	code, got, raw := w.do("PUT", "/api/people/7000000009", `{"allowed":true,"name":"Ali"}`)
	if code != 200 || got["allowed"] != true || got["name"] != "Ali" || got["first_seen"] != nil {
		t.Fatal(code, raw)
	}
	if _, err := w.store.Remember(ctx, 7000000009, "SECRET-MEMORY", w.now); err != nil {
		t.Fatal(err)
	}
	if err := w.store.AddExchange(ctx, store.Talk{Chat: 7000000009, User: 7000000009}, "SECRET-QUESTION", "SECRET-ANSWER", nil, w.now); err != nil {
		t.Fatal(err)
	}
	if err := w.store.AddRun(ctx, store.Run{User: 7000000009, Started: w.now, Outcome: store.Failed, Error: "model_busy"}); err != nil {
		t.Fatal(err)
	}
	var all string
	for _, path := range []string{"/api/people", "/api/runs?outcome=failed", "/api/status", "/api/settings"} {
		_, _, raw := w.do("GET", path, "")
		all += raw
	}
	if strings.Contains(all, "SECRET") || !strings.Contains(all, `"person":{"id":7000000009,"name":"Ali"}`) {
		t.Error("the panel shows texts, or misses the person:", all)
	}
	if code, _, _ := w.do("GET", "/api/runs?outcome=weird", ""); code != 422 {
		t.Error(code)
	}
	if code, _, _ := w.do("DELETE", "/api/people/7000000009/data", ""); code != 200 {
		t.Fatal(code)
	}
	if m, _ := w.store.Memories(ctx, 7000000009); len(m) != 0 {
		t.Error("memories stay")
	}
	if code, _, _ := w.do("DELETE", "/api/people/12/data", ""); code != 404 {
		t.Error(code)
	}
}

func TestTryAnswersAndStoresNothing(t *testing.T) {
	w := newWorld(t)
	code, got, raw := w.do("POST", "/api/try", `{"message":"hi"}`)
	if code != 200 || got["answer"] != "سلام 12" || !strings.Contains(raw, `"sources":[]`) || !strings.Contains(raw, `"tools":[]`) {
		t.Fatal(code, raw)
	}
	_, runs, err := w.store.Runs(context.Background(), "", 10, 0)
	people, total, perr := w.store.People(context.Background(), 10, 0)
	if err != nil || perr != nil || runs != 0 || total != 0 {
		t.Error("try stored something", runs, people)
	}
	if code, got, _ := w.do("POST", "/api/try", `{"message":" "}`); code != 422 || got["field"] != "message" {
		t.Error(code)
	}
	w.model.err = &llm.Error{Class: "busy"}
	if code, got, _ := w.do("POST", "/api/try", `{"message":"hi"}`); code != 502 || got["error"] != "model_busy" {
		t.Error(code, got)
	}
	if code, _, _ := w.do("GET", "/api/models", ""); code != 502 {
		t.Error(code)
	}
}
