package hub

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/micro"

	"github.com/mrjvadi/platform-sdk-go/redisx"

	"github.com/mrjvadi/panel/internal/baseprog"
)

// memStore is an in-memory stand-in for the panel's Redis. TTLs are recorded
// but not enforced; tests move counters by changing the hub's clock.
type memStore struct {
	mu     sync.Mutex
	kv     map[string]string
	hashes map[string]map[string]string
	ttl    map[string]time.Duration
}

func newMemStore() *memStore {
	return &memStore{kv: map[string]string{}, hashes: map[string]map[string]string{}, ttl: map[string]time.Duration{}}
}

func (m *memStore) Get(_ context.Context, k string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	v, ok := m.kv[k]
	if !ok {
		return "", redisx.ErrNil
	}
	return v, nil
}
func (m *memStore) GetDel(ctx context.Context, k string) (string, error) {
	v, err := m.Get(ctx, k)
	if err == nil {
		_ = m.Del(ctx, k)
	}
	return v, err
}
func (m *memStore) Set(_ context.Context, k, v string, ttl time.Duration) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.kv[k], m.ttl[k] = v, ttl
	return nil
}
func (m *memStore) Del(_ context.Context, ks ...string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, k := range ks {
		delete(m.kv, k)
	}
	return nil
}
func (m *memStore) Incr(_ context.Context, k string, by int64, ttl time.Duration) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	n, _ := strconv.ParseInt(m.kv[k], 10, 64)
	n += by
	if _, had := m.kv[k]; !had {
		m.ttl[k] = ttl
	}
	m.kv[k] = strconv.FormatInt(n, 10)
	return n, nil
}
func (m *memStore) HSet(_ context.Context, k string, f map[string]string, _ time.Duration) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.hashes[k] == nil {
		m.hashes[k] = map[string]string{}
	}
	for a, b := range f {
		m.hashes[k][a] = b
	}
	return nil
}
func (m *memStore) HGetAll(_ context.Context, k string) (map[string]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := map[string]string{}
	for a, b := range m.hashes[k] {
		out[a] = b
	}
	return out, nil
}
func (m *memStore) HDel(_ context.Context, k string, fs ...string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, f := range fs {
		delete(m.hashes[k], f)
	}
	return nil
}

// narrowStore has only the old authStore methods: tokens must switch off.
type narrowStore struct{ *memStore }

func (narrowStore) HSet() {}

type bus struct {
	mu    sync.Mutex
	calls []string
	data  map[string][]byte
	reply func(subj string, data []byte) (*nats.Msg, error)
}

func (b *bus) RequestWithContext(_ context.Context, subj string, data []byte) (*nats.Msg, error) {
	b.mu.Lock()
	b.calls = append(b.calls, subj)
	if b.data == nil {
		b.data = map[string][]byte{}
	}
	b.data[subj] = data
	f := b.reply
	b.mu.Unlock()
	return f(subj, data)
}
func (b *bus) count() int { b.mu.Lock(); defer b.mu.Unlock(); return len(b.calls) }

func busMsg(s string) *nats.Msg { return &nats.Msg{Data: []byte(s), Header: nats.Header{}} }

func busErr(code, text string) *nats.Msg {
	h := nats.Header{}
	h.Set(micro.ErrorCodeHeader, code)
	h.Set(micro.ErrorHeader, text)
	return &nats.Msg{Header: h}
}

type svcHarness struct {
	*harness
	store *memStore
	bus   *bus
	logs  *bytes.Buffer
}

func newSvcHarness(t *testing.T) *svcHarness {
	t.Helper()
	h, _, _ := consoleHarness(t)
	st := newMemStore()
	b := &bus{reply: func(subj string, data []byte) (*nats.Msg, error) {
		switch subj {
		case "svc.v1.currency.symbols":
			return busMsg(`{"count":2,"symbols":[{"symbol":"usd","label":"دلار آمریکا"},{"symbol":"bitcoin","label":"بیت‌کوین"}]}`), nil
		case "svc.v1.currency.symbol":
			return busMsg(`{"symbol":"USD","price":177250,"currency":"IRT"}`), nil
		case "svc.v1.news.latest":
			return busMsg(`{"count":1,"articles":[{"title":"تیتر"}]}`), nil
		case "svc.v1.weather.current":
			return busMsg(`{"current":{"temperature":11.4,"weather_code":0}}`), nil
		}
		return nil, nats.ErrNoResponders
	}}
	disc := func(context.Context) ([]baseprog.Service, error) {
		return []baseprog.Service{
			{Name: "currency", Instances: 2, Endpoints: []string{"svc.v1.currency.symbol", "svc.v1.currency.symbols", "svc.v1.currency.providers"}},
			{Name: "futurefeed", Instances: 1, Description: "یک سرویس تازه", Endpoints: []string{"svc.v1.futurefeed.status"}},
		}, nil
	}
	gw := baseprog.NewGateway(b, disc)
	h.h.cfg.PanelAuth = st
	h.h.cfg.BaseProgDiscovery = disc
	h.h.cfg.BaseProg = gw
	h.h.cfg.ServiceKeys = baseprog.NewResolver(gw, st)
	logs := &bytes.Buffer{}
	h.h.log = slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	return &svcHarness{harness: h, store: st, bus: b, logs: logs}
}

func (s *svcHarness) createToken(t *testing.T, user int64, name string) (id, secret string) {
	t.Helper()
	s.store.mu.Lock()
	delete(s.store.kv, "apitoken:creating:"+strconv.FormatInt(user, 10)) // its 5 s TTL is not enforced here
	s.store.mu.Unlock()
	w := s.do("POST", "/api/tokens", s.login(user), origin, `{"name":"`+name+`"}`)
	expect(t, w, http.StatusCreated)
	var out struct{ ID, Token string }
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || !strings.HasPrefix(out.Token, "cb_") || len(out.Token) != 46 {
		t.Fatalf("create: %s", w.Body.String())
	}
	return out.ID, out.Token
}

func (s *svcHarness) api(method, path, token string, extra map[string]string) *httptest.ResponseRecorder {
	hdr := map[string]string{}
	if token != "" {
		hdr["X-API-Key"] = token
	}
	for k, v := range extra {
		hdr[k] = v
	}
	return s.do(method, path, nil, hdr, "")
}

func TestTokenLifecycle(t *testing.T) {
	s := newSvcHarness(t)
	c := s.login(100)
	expect(t, s.do("GET", "/api/tokens", nil, nil, ""), http.StatusUnauthorized)
	expect(t, s.do("POST", "/api/tokens", c, map[string]string{"Origin": "https://evil.example"}, `{"name":"x"}`), http.StatusForbidden)

	w := s.do("POST", "/api/tokens", c, origin, `{"name":"ربات من"}`)
	expect(t, w, http.StatusCreated)
	var created map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &created)
	for _, k := range []string{"id", "name", "prefix", "created_at", "last_used_at", "requests_today", "total_requests", "token"} {
		if _, ok := created[k]; !ok {
			t.Errorf("create reply lacks %q: %s", k, w.Body.String())
		}
	}
	secret := created["token"].(string)
	if created["prefix"] != secret[:7] || created["name"] != "ربات من" || created["last_used_at"] != nil {
		t.Fatalf("%v", created)
	}

	// The list never contains the secret; only its hash is stored.
	w = s.do("GET", "/api/tokens", c, nil, "")
	expect(t, w, 200)
	if strings.Contains(w.Body.String(), secret) || strings.Contains(w.Body.String(), `"token"`) {
		t.Fatalf("list leaks the secret: %s", w.Body.String())
	}
	var list struct {
		Tokens []map[string]any `json:"tokens"`
		Max    int              `json:"max"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &list)
	if len(list.Tokens) != 1 || list.Max != 10 {
		t.Fatalf("%s", w.Body.String())
	}
	for k, v := range s.store.kv {
		if strings.Contains(v, secret) || strings.Contains(k, secret) {
			t.Fatalf("the secret itself is stored under %s", k)
		}
	}
	for _, h := range s.store.hashes {
		for _, v := range h {
			if strings.Contains(v, secret) {
				t.Fatal("the secret is in an index")
			}
		}
	}
	if _, err := s.store.Get(context.Background(), keyTokenByHash(hashToken(secret))); err != nil {
		t.Fatal("not stored by SHA-256")
	}

	// Another person sees nothing and cannot revoke it: 404, same as a missing id.
	id := created["id"].(string)
	other := s.login(200)
	w = s.do("GET", "/api/tokens", other, nil, "")
	if !strings.Contains(w.Body.String(), `"tokens":[]`) {
		t.Fatalf("%s", w.Body.String())
	}
	expect(t, s.do("DELETE", "/api/tokens/"+id, other, origin, ""), http.StatusNotFound)
	expect(t, s.do("DELETE", "/api/tokens/nonexistent", c, origin, ""), http.StatusNotFound)
	expect(t, s.do("DELETE", "/api/tokens/"+id, c, map[string]string{"Origin": "https://evil.example"}, ""), http.StatusForbidden)
	expect(t, s.api("GET", "/api/v1/currency/symbols", secret, nil), 200)

	expect(t, s.do("DELETE", "/api/tokens/"+id, c, origin, ""), http.StatusNoContent)
	expect(t, s.api("GET", "/api/v1/currency/symbols", secret, nil), http.StatusUnauthorized)
	w = s.do("GET", "/api/tokens", c, nil, "")
	if !strings.Contains(w.Body.String(), `"tokens":[]`) {
		t.Fatalf("%s", w.Body.String())
	}
}

func TestTokenNameAndCap(t *testing.T) {
	s := newSvcHarness(t)
	c := s.login(100)
	for name, body := range map[string]string{
		"empty": `{"name":""}`, "blank": `{"name":"   "}`, "long": `{"name":"` + strings.Repeat("ا", 41) + `"}`,
		"control": `{"name":"a\u0000b"}`, "bidi": `{"name":"a‮b"}`, "no body": ``, "not json": `name`,
	} {
		expect(t, s.do("POST", "/api/tokens", c, origin, body), http.StatusBadRequest)
		if t.Failed() {
			t.Fatal(name)
		}
	}
	expect(t, s.do("POST", "/api/tokens", c, origin, `{"name":"`+strings.Repeat("ا", 40)+`"}`), http.StatusCreated)
	// The creation guard is one at a time; later hubs' clocks move on.
	for i := 1; i < 10; i++ {
		s.store.mu.Lock()
		delete(s.store.kv, "apitoken:creating:100")
		s.store.mu.Unlock()
		expect(t, s.do("POST", "/api/tokens", c, origin, `{"name":"t`+strconv.Itoa(i)+`"}`), http.StatusCreated)
	}
	s.store.mu.Lock()
	delete(s.store.kv, "apitoken:creating:100")
	s.store.mu.Unlock()
	w := s.do("POST", "/api/tokens", c, origin, `{"name":"eleventh"}`)
	expect(t, w, http.StatusConflict)
	if !strings.Contains(w.Body.String(), `"reason":"token_limit"`) {
		t.Fatal(w.Body.String())
	}
	// Two creations at once for one person: the second is told to wait.
	s.store.mu.Lock()
	s.store.kv["apitoken:creating:100"] = "1"
	s.store.mu.Unlock()
	w = s.do("POST", "/api/tokens", c, origin, `{"name":"x"}`)
	expect(t, w, http.StatusTooManyRequests)
	if w.Header().Get("Retry-After") == "" {
		t.Fatal("no Retry-After")
	}
}

func TestTokensAreOffWithoutAFullStore(t *testing.T) {
	h, _, _ := consoleHarness(t)
	c := h.login(100)
	expect(t, h.do("GET", "/api/tokens", c, nil, ""), http.StatusServiceUnavailable)
	expect(t, h.do("POST", "/api/tokens", c, origin, `{"name":"x"}`), http.StatusServiceUnavailable)
	expect(t, h.do("DELETE", "/api/tokens/abc", c, origin, ""), http.StatusServiceUnavailable)
	w := h.do("GET", "/api/services", c, nil, "")
	expect(t, w, 200)
	if !strings.Contains(w.Body.String(), `"tokens_enabled":false`) {
		t.Fatal(w.Body.String())
	}
	// The public API answers 503 cleanly, not 500 and not 401.
	w = h.do("GET", "/api/v1/currency/symbols", nil, map[string]string{"X-API-Key": "cb_" + strings.Repeat("a", 43)}, "")
	expect(t, w, http.StatusServiceUnavailable)
	// A store that only has the old methods also turns tokens off.
	h.h.cfg.PanelAuth = narrowAuth{newMemStore()}
	expect(t, h.do("GET", "/api/tokens", c, nil, ""), http.StatusServiceUnavailable)
}

type narrowAuth struct{ m *memStore }

func (n narrowAuth) Incr(c context.Context, k string, b int64, t time.Duration) (int64, error) {
	return n.m.Incr(c, k, b, t)
}
func (n narrowAuth) GetDel(c context.Context, k string) (string, error) { return n.m.GetDel(c, k) }
func (n narrowAuth) Get(c context.Context, k string) (string, error)    { return n.m.Get(c, k) }
func (n narrowAuth) Set(c context.Context, k, v string, t time.Duration) error {
	return n.m.Set(c, k, v, t)
}

func TestPublicAPIAuthenticationShapeIsConstant(t *testing.T) {
	s := newSvcHarness(t)
	id, secret := s.createToken(t, 100, "a")
	revoked := func() string {
		_, sec := s.createToken(t, 300, "r")
		s.store.mu.Lock()
		delete(s.store.kv, "apitoken:creating:300")
		s.store.mu.Unlock()
		return sec
	}()
	// revoke it
	tokens, _ := s.h.ownerTokens(context.Background(), s.store, 300)
	expect(t, s.do("DELETE", "/api/tokens/"+tokens[0].ID, s.login(300), origin, ""), http.StatusNoContent)
	_ = id

	var first string
	for name, hdr := range map[string]map[string]string{
		"none":      nil,
		"unknown":   {"X-API-Key": "cb_" + strings.Repeat("A", 43)},
		"revoked":   {"X-API-Key": revoked},
		"short":     {"X-API-Key": "cb_abc"},
		"no prefix": {"X-API-Key": strings.Repeat("A", 46)},
		"bearer":    {"Authorization": "Bearer cb_" + strings.Repeat("B", 43)},
		"basic":     {"Authorization": "Basic " + secret},
	} {
		w := s.do("GET", "/api/v1/currency/symbols", nil, hdr, "")
		expect(t, w, http.StatusUnauthorized)
		if first == "" {
			first = w.Body.String()
		}
		if w.Body.String() != first {
			t.Errorf("%s: 401 body differs: %q vs %q", name, w.Body.String(), first)
		}
		if w.Header().Get("Content-Type") != "application/json; charset=utf-8" {
			t.Errorf("%s: %s", name, w.Header().Get("Content-Type"))
		}
	}
	if s.bus.count() != 0 {
		t.Fatalf("an unauthenticated request reached the bus")
	}
	// Both header forms work.
	expect(t, s.do("GET", "/api/v1/currency/symbols", nil, map[string]string{"X-API-Key": secret}, ""), 200)
	expect(t, s.do("GET", "/api/v1/currency/symbols", nil, map[string]string{"Authorization": "Bearer " + secret}, ""), 200)
	expect(t, s.do("GET", "/api/v1/currency/symbols", nil, map[string]string{"Authorization": "bearer " + secret}, ""), 200)
}

func TestSessionAndTokenDoNotCrossOver(t *testing.T) {
	s := newSvcHarness(t)
	_, secret := s.createToken(t, 100, "a")
	c := s.login(100)

	// A login cookie does not authenticate the public API.
	expect(t, s.do("GET", "/api/v1/currency/symbols", c, nil, ""), http.StatusUnauthorized)
	// A token does not authenticate any session route, under any header.
	for _, p := range []string{"/api/me", "/api/tokens", "/api/services", "/api/instances", "/api/admin/services/keys", "/api/wallet"} {
		for _, hdr := range []map[string]string{{"X-API-Key": secret}, {"Authorization": "Bearer " + secret}, {"Cookie": "panel_session=" + secret}} {
			w := s.do("GET", p, nil, hdr, "")
			if w.Code != http.StatusUnauthorized {
				t.Errorf("%s with %v: %d", p, hdr, w.Code)
			}
		}
	}
	expect(t, s.do("POST", "/api/tokens", nil, map[string]string{"X-API-Key": secret, "Origin": public, "Content-Type": "application/json"}, `{"name":"x"}`), http.StatusUnauthorized)
	// The bot-scoped entry cookie is not a login either.
	w := s.do("GET", "/api/tokens", &http.Cookie{Name: "panel_bot_entry", Value: "x.y.z"}, nil, "")
	expect(t, w, http.StatusUnauthorized)
}

func TestPublicAPICallsAndShapes(t *testing.T) {
	s := newSvcHarness(t)
	_, secret := s.createToken(t, 100, "a")

	w := s.api("GET", "/api/v1/currency/symbol?symbol=usd&currency=IRT", secret, nil)
	expect(t, w, 200)
	if w.Body.String() != `{"symbol":"USD","price":177250,"currency":"IRT"}` || !strings.HasPrefix(w.Header().Get("Content-Type"), "application/json") {
		t.Fatalf("%s %s", w.Header().Get("Content-Type"), w.Body.String())
	}
	if w.Header().Get("Access-Control-Allow-Origin") != "*" || w.Header().Get("Access-Control-Allow-Credentials") != "" || w.Header().Get("X-RateLimit-Limit") != "60" || w.Header().Get("X-RateLimit-Remaining") != "59" {
		t.Fatalf("%v", w.Header())
	}
	var sent map[string]any
	_ = json.Unmarshal(s.bus.data["svc.v1.currency.symbol"], &sent)
	if sent["symbol"] != "usd" || sent["currency"] != "IRT" || len(sent) != 2 {
		t.Fatalf("upstream got %v", sent)
	}

	// POST with a JSON body; limit typed from the docs on GET.
	w = s.do("POST", "/api/v1/news/latest", nil, map[string]string{"X-API-Key": secret, "Content-Type": "application/json"}, `{"limit":3}`)
	expect(t, w, 200)
	expect(t, s.api("GET", "/api/v1/news/latest?limit=3&has_content=true", secret, nil), 200)
	_ = json.Unmarshal(s.bus.data["svc.v1.news.latest"], &sent)
	if sent["limit"] != float64(3) || sent["has_content"] != true {
		t.Fatalf("%v", sent)
	}

	// Bad parameters never reach the upstream.
	before := s.bus.count()
	expect(t, s.api("GET", "/api/v1/currency/symbol", secret, nil), http.StatusBadRequest)
	expect(t, s.api("GET", "/api/v1/currency/symbol?symbol=usd&x=1", secret, nil), http.StatusBadRequest)
	expect(t, s.do("POST", "/api/v1/currency/symbol", nil, map[string]string{"X-API-Key": secret}, strings.Repeat("a", 17000)), http.StatusRequestEntityTooLarge)
	if s.bus.count() != before {
		t.Fatal("a refused request was forwarded")
	}

	// Only documented endpoints, only valid names: 404 and no request on the bus.
	for _, p := range []string{"currency/latest", "currency/providers", "currency/keys", "currency/symbol-create", "nope/x", "chart/stats", "currency/symbol%2Fx", "currency/SYMBOL", "currency/*", "currency/%3E"} {
		w := s.api("GET", "/api/v1/"+p, secret, nil)
		if w.Code != http.StatusNotFound {
			t.Errorf("%s: %d %s", p, w.Code, w.Body.String())
		}
	}
	if s.bus.count() != before {
		t.Fatal("an undocumented endpoint was requested on the bus")
	}
	expect(t, s.api("GET", "/api/v1/currency", secret, nil), http.StatusNotFound)
	expect(t, s.api("GET", "/api/v1/", secret, nil), http.StatusNotFound)
	expect(t, s.api("GET", "/api/v1/a/b/c", secret, nil), http.StatusNotFound)

	// Methods and CORS.
	w = s.do("OPTIONS", "/api/v1/currency/symbol", nil, nil, "")
	expect(t, w, http.StatusNoContent)
	if !strings.Contains(w.Header().Get("Access-Control-Allow-Headers"), "X-API-Key") {
		t.Fatal(w.Header())
	}
	expect(t, s.api("DELETE", "/api/v1/currency/symbol?symbol=usd", secret, nil), http.StatusMethodNotAllowed)
	expect(t, s.api("PUT", "/api/v1/currency/symbol", secret, nil), http.StatusMethodNotAllowed)
}

func TestPublicAPIUpstreamErrorsAreMapped(t *testing.T) {
	s := newSvcHarness(t)
	_, secret := s.createToken(t, 100, "a")
	cases := []struct {
		reply  func() (*nats.Msg, error)
		status int
	}{
		{func() (*nats.Msg, error) { return busErr("404", `not found: unknown symbol "zzz"`), nil }, 404},
		{func() (*nats.Msg, error) { return busErr("400", `bad request: bad`), nil }, 400},
		{func() (*nats.Msg, error) { return busErr("500", "mongo: server selection 10.0.0.9:27017"), nil }, 502},
		{func() (*nats.Msg, error) { return nil, nats.ErrNoResponders }, 503},
		{func() (*nats.Msg, error) { return nil, errors.New("tcp 10.0.0.9 reset") }, 502},
	}
	for _, c := range cases {
		s.bus.mu.Lock()
		s.bus.reply = func(string, []byte) (*nats.Msg, error) { return c.reply() }
		s.bus.mu.Unlock()
		w := s.api("GET", "/api/v1/currency/symbol?symbol=zzz", secret, nil)
		if w.Code != c.status {
			t.Errorf("want %d: %d %s", c.status, w.Code, w.Body.String())
		}
		var e map[string]string
		if json.Unmarshal(w.Body.Bytes(), &e) != nil || e["error"] == "" {
			t.Errorf("not an error object: %s", w.Body.String())
		}
		if strings.Contains(w.Body.String(), "10.0.0.9") || strings.Contains(w.Body.String(), "mongo") {
			t.Errorf("internals leaked: %s", w.Body.String())
		}
	}
}

func TestPerTokenAndPerUserLimitsHoldBeforeTheUpstream(t *testing.T) {
	s := newSvcHarness(t)
	_, secret := s.createToken(t, 100, "a")
	// 60 per minute by default.
	for i := 0; i < 60; i++ {
		expect(t, s.api("GET", "/api/v1/currency/symbols", secret, nil), 200)
	}
	calls := s.bus.count()
	w := s.api("GET", "/api/v1/currency/symbols", secret, nil)
	expect(t, w, http.StatusTooManyRequests)
	if w.Header().Get("Retry-After") == "" || w.Header().Get("X-RateLimit-Remaining") != "0" {
		t.Fatalf("%v", w.Header())
	}
	if s.bus.count() != calls {
		t.Fatal("the limit was checked after the upstream call")
	}
	// The next minute starts fresh.
	s.now = s.now.Add(time.Minute)
	expect(t, s.api("GET", "/api/v1/currency/symbols", secret, nil), 200)

	// The operator's offer sets the minute limit of one service.
	if err := s.store.Set(context.Background(), baseprog.OfferKey("news"), `{"price_minor_per_1000":0,"requests_per_minute":2,"base_url":"https://x.example"}`, 0); err != nil {
		t.Fatal(err)
	}
	expect(t, s.api("GET", "/api/v1/news/latest", secret, nil), 200)
	expect(t, s.api("GET", "/api/v1/news/latest", secret, nil), 200)
	expect(t, s.api("GET", "/api/v1/news/latest", secret, nil), http.StatusTooManyRequests)

	// 10 000 a day per user, across all of the user's tokens.
	_, second := s.createToken(t, 100, "b")
	day := s.h.day()
	s.store.mu.Lock()
	s.store.kv[keyUserDay(100, day)] = "9999"
	s.store.mu.Unlock()
	s.now = s.now.Add(time.Minute)
	expect(t, s.api("GET", "/api/v1/currency/symbols", second, nil), 200)
	before := s.bus.count()
	w = s.api("GET", "/api/v1/currency/symbols", secret, nil)
	expect(t, w, http.StatusTooManyRequests)
	if w.Header().Get("Retry-After") == "" || s.bus.count() != before {
		t.Fatal("daily limit")
	}
	// Another person is not affected.
	_, third := s.createToken(t, 200, "c")
	expect(t, s.api("GET", "/api/v1/currency/symbols", third, nil), 200)
}

func TestFailedAuthenticationsAreLimitedButValidTokensAlwaysWork(t *testing.T) {
	s := newSvcHarness(t)
	_, secret := s.createToken(t, 100, "a")
	bad := map[string]string{"X-API-Key": "cb_" + strings.Repeat("Z", 43)}
	for i := 0; i < ipFailLimit; i++ {
		expect(t, s.do("GET", "/api/v1/currency/symbols", nil, bad, ""), http.StatusUnauthorized)
	}
	w := s.do("GET", "/api/v1/currency/symbols", nil, bad, "")
	expect(t, w, http.StatusTooManyRequests)
	if w.Header().Get("Retry-After") == "" {
		t.Fatal("no Retry-After")
	}
	// A valid token from the same (shared) address still works.
	expect(t, s.api("GET", "/api/v1/currency/symbols", secret, nil), 200)
	if ttl := s.store.ttl["apiv1:authfail:192.0.2.1"]; ttl != time.Minute {
		t.Fatalf("fail counter ttl %v", ttl)
	}
}

func TestLifetimeCountersHaveNoExpiry(t *testing.T) {
	s := newSvcHarness(t)
	id, secret := s.createToken(t, 100, "a")
	expect(t, s.api("GET", "/api/v1/currency/symbols", secret, nil), 200)
	if ttl, ok := s.store.ttl[keyTokenTotal(id)]; !ok || ttl != 0 {
		t.Fatalf("total counter ttl %v (present %v): it must not expire", ttl, ok)
	}
	if ttl := s.store.ttl[keyTokenLast(id)]; ttl != 0 {
		t.Fatalf("last-used ttl %v", ttl)
	}
	if ttl := s.store.ttl[keyTokenDay(id, s.h.day())]; ttl != 36*time.Hour {
		t.Fatalf("day counter ttl %v", ttl)
	}
}

func TestTokenAndQueryNeverReachTheLog(t *testing.T) {
	s := newSvcHarness(t)
	_, secret := s.createToken(t, 100, "a")
	s.api("GET", "/api/v1/currency/symbol?symbol=SECRETQUERYMARK", secret, nil)
	s.api("GET", "/api/v1/currency/symbol?symbol=x", "cb_"+strings.Repeat("Q", 43), nil)
	s.bus.mu.Lock()
	s.bus.reply = func(string, []byte) (*nats.Msg, error) { return busErr("500", "boom"), nil }
	s.bus.mu.Unlock()
	s.api("GET", "/api/v1/currency/symbol?symbol=SECRETQUERYMARK", secret, nil)
	out := s.logs.String()
	for _, leak := range []string{secret, secret[3:], "SECRETQUERYMARK", strings.Repeat("Q", 43), hashToken(secret)} {
		if strings.Contains(out, leak) {
			t.Fatalf("log contains %q: %s", leak, out)
		}
	}
}

func TestServicesGuide(t *testing.T) {
	s := newSvcHarness(t)
	expect(t, s.do("GET", "/api/services", nil, nil, ""), http.StatusUnauthorized)
	expect(t, s.do("GET", "/api/services/currency", nil, nil, ""), http.StatusUnauthorized)
	// The platform's admin: the only one who sees an undocumented service.
	c := s.login(900)

	w := s.do("GET", "/api/services", c, nil, "")
	expect(t, w, 200)
	var list struct {
		Services []struct {
			Name, Title, State string
			Documented         bool
			Endpoints          []string
			KeysCount          int `json:"keys_count"`
			Rpm                int `json:"requests_per_minute"`
		}
		APIBase       string `json:"api_base"`
		TokensEnabled bool   `json:"tokens_enabled"`
		Limits        map[string]int
	}
	if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	if list.APIBase != "https://panel.example/api/v1" || !list.TokensEnabled || list.Limits["max_tokens"] != 10 || list.Limits["requests_per_day"] != 10000 {
		t.Fatalf("%s", w.Body.String())
	}
	if len(list.Services) != 11 || list.Services[0].Name != "currency" || list.Services[10].Name != "futurefeed" {
		t.Fatalf("services: %+v", list.Services)
	}
	cur := list.Services[0]
	if cur.State != "available" || !cur.Documented || cur.Title == "" || len(cur.Endpoints) != 3 || cur.KeysCount != 2 || cur.Rpm != 60 {
		t.Fatalf("%+v", cur)
	}
	if news := list.Services[1]; news.Name != "news" || news.State != "unavailable" {
		t.Fatalf("a documented service that is not on the bus is unavailable: %+v", news)
	}
	if ff := list.Services[10]; ff.Documented || ff.State != "available" || len(ff.Endpoints) != 1 || ff.Endpoints[0] != "status" {
		t.Fatalf("%+v", ff)
	}

	w = s.do("GET", "/api/services/currency", c, nil, "")
	expect(t, w, 200)
	var d struct {
		Endpoints []struct {
			Name, Path string
			SampleResp json.RawMessage `json:"sample_response"`
			Params     []map[string]any
		}
		Keys []struct {
			Key, Placeholder, Source string
			Value                    *string
		}
		KeysTotal int  `json:"keys_total"`
		KeysNext  *int `json:"keys_next"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &d); err != nil {
		t.Fatal(err)
	}
	if len(d.Endpoints) != 3 || d.Endpoints[1].Path != "/api/v1/currency/symbol" || len(d.Endpoints[1].SampleResp) < 10 || d.Endpoints[1].SampleResp[0] != '{' {
		t.Fatalf("%s", w.Body.String())
	}
	if len(d.Keys) != 2 || d.Keys[0].Key != "currency.usd" || d.Keys[0].Value == nil || *d.Keys[0].Value != "۱۷۷٬۲۵۰" || d.KeysTotal != 2 || d.KeysNext != nil {
		t.Fatalf("%s", w.Body.String())
	}

	// A service with no docs: shown with endpoint names, and no way to call it.
	w = s.do("GET", "/api/services/futurefeed", c, nil, "")
	expect(t, w, 200)
	if !strings.Contains(w.Body.String(), `"documented":false`) || !strings.Contains(w.Body.String(), `"status"`) || !strings.Contains(w.Body.String(), "هنوز مستندی ندارد") {
		t.Fatal(w.Body.String())
	}
	expect(t, s.api("GET", "/api/v1/futurefeed/status", func() string { _, sec := s.createToken(t, 100, "z"); return sec }(), nil), http.StatusNotFound)

	expect(t, s.do("GET", "/api/services/nope", c, nil, ""), http.StatusNotFound)
	expect(t, s.do("GET", "/api/services/nope/keys", c, nil, ""), http.StatusNotFound)
	expect(t, s.do("GET", "/api/services/..%2Fadmin", c, nil, ""), http.StatusNotFound)
}

func TestServiceKeysPagingAndSearch(t *testing.T) {
	s := newSvcHarness(t)
	s.bus.mu.Lock()
	s.bus.reply = func(subj string, data []byte) (*nats.Msg, error) {
		if subj == "svc.v1.weather.current" {
			return busMsg(`{"current":{"temperature":3.2,"weather_code":3}}`), nil
		}
		return nil, nats.ErrNoResponders
	}
	s.bus.mu.Unlock()
	s.h.cfg.BaseProgDiscovery = func(context.Context) ([]baseprog.Service, error) {
		return []baseprog.Service{{Name: "weather", Instances: 1}}, nil
	}
	c := s.login(100)
	w := s.do("GET", "/api/services/weather/keys?limit=5", c, nil, "")
	expect(t, w, 200)
	var page struct {
		Keys []struct {
			Key   string
			Value *string
		}
		Total int
		Next  *int
	}
	_ = json.Unmarshal(w.Body.Bytes(), &page)
	if len(page.Keys) != 5 || page.Total != len(baseprog.Cities) || page.Next == nil || *page.Next != 5 || page.Keys[0].Key != "weather.tehran" {
		t.Fatalf("%s", w.Body.String())
	}
	if page.Keys[0].Value == nil || *page.Keys[0].Value != "۳ درجه، ابری" {
		t.Fatalf("%s", w.Body.String())
	}
	w = s.do("GET", "/api/services/weather/keys?offset="+strconv.Itoa(len(baseprog.Cities)-2)+"&limit=50", c, nil, "")
	_ = json.Unmarshal(w.Body.Bytes(), &page)
	if len(page.Keys) != 2 || page.Next != nil {
		t.Fatalf("%s", w.Body.String())
	}
	w = s.do("GET", "/api/services/weather/keys?q=مشهد", c, nil, "")
	_ = json.Unmarshal(w.Body.Bytes(), &page)
	if len(page.Keys) != 1 || page.Keys[0].Key != "weather.mashhad" || page.Total != 1 {
		t.Fatalf("%s", w.Body.String())
	}
	expect(t, s.do("GET", "/api/services/weather/keys?q="+strings.Repeat("a", 65), c, nil, ""), http.StatusBadRequest)
	w = s.do("GET", "/api/services/weather/keys?offset=-4&limit=abc", c, nil, "")
	expect(t, w, 200)
}

func TestOperatorKeysAreAdminOnlyAndSameOrigin(t *testing.T) {
	s := newSvcHarness(t)
	user, admin := s.login(100), s.login(900)
	body := `{"key":"futurefeed.status","service":"futurefeed","endpoint":"status","path":"state","format":"text","title":"وضعیت"}`
	s.bus.mu.Lock()
	s.bus.reply = func(subj string, data []byte) (*nats.Msg, error) {
		if subj == "svc.v1.futurefeed.status" {
			return busMsg(`{"state":"<b>ok</b> سالم"}`), nil
		}
		return nil, nats.ErrNoResponders
	}
	s.bus.mu.Unlock()
	for _, p := range []struct{ m, path string }{{"GET", "/api/admin/services/keys"}, {"POST", "/api/admin/services/keys"}, {"POST", "/api/admin/services/keys/test"}, {"DELETE", "/api/admin/services/keys?key=a.b"}} {
		expect(t, s.do(p.m, p.path, user, origin, body), http.StatusForbidden)
		expect(t, s.do(p.m, p.path, nil, origin, body), http.StatusUnauthorized)
	}
	expect(t, s.do("POST", "/api/admin/services/keys", admin, map[string]string{"Origin": "https://evil.example"}, body), http.StatusForbidden)

	w := s.do("POST", "/api/admin/services/keys/test", admin, origin, body)
	expect(t, w, 200)
	if !strings.Contains(w.Body.String(), `"value":"ok سالم"`) {
		t.Fatal(w.Body.String())
	}
	expect(t, s.do("POST", "/api/admin/services/keys", admin, origin, body), http.StatusCreated)
	w = s.do("GET", "/api/admin/services/keys", admin, nil, "")
	expect(t, w, 200)
	if !strings.Contains(w.Body.String(), `"futurefeed.status"`) {
		t.Fatal(w.Body.String())
	}
	// It appears as a key of its service in the guide, with its live value, to
	// an admin only: nobody documented the service it calls.
	expect(t, s.do("GET", "/api/services/futurefeed", user, nil, ""), http.StatusNotFound)
	w = s.do("GET", "/api/services/futurefeed", admin, nil, "")
	if !strings.Contains(w.Body.String(), `"placeholder":"{{futurefeed.status}}"`) || !strings.Contains(w.Body.String(), `"value":"ok سالم"`) {
		t.Fatal(w.Body.String())
	}
	// Refusals: bad key, write-like endpoint, builtin clash.
	for _, bad := range []string{
		`{"key":"futurefeed.x","service":"other","endpoint":"status","path":"a","format":"text","title":"t"}`,
		`{"key":"futurefeed.x","service":"futurefeed","endpoint":"delete-all","path":"a","format":"text","title":"t"}`,
		`{"key":"currency.dollar","service":"currency","endpoint":"symbol","path":"a","format":"text","title":"t"}`,
		`{"key":"futurefeed.x","service":"futurefeed","endpoint":"status","path":"a","format":"html","title":"t"}`,
		`not json`,
	} {
		w := s.do("POST", "/api/admin/services/keys", admin, origin, bad)
		expect(t, w, http.StatusBadRequest)
	}
	expect(t, s.do("DELETE", "/api/admin/services/keys?key=futurefeed.status", admin, origin, ""), http.StatusNoContent)
	expect(t, s.do("DELETE", "/api/admin/services/keys?key=***", admin, origin, ""), http.StatusBadRequest)
	w = s.do("GET", "/api/admin/services/keys", admin, nil, "")
	if strings.Contains(w.Body.String(), "futurefeed") {
		t.Fatal(w.Body.String())
	}
}

func TestExistingRoutesAreUntouchedByTheAPIPrefix(t *testing.T) {
	s := newSvcHarness(t)
	c := s.login(100)
	expect(t, s.do("GET", "/api/me", c, nil, ""), 200)
	expect(t, s.do("GET", "/api/config", nil, nil, ""), 200)
	expect(t, s.do("GET", "/api/instances", c, nil, ""), 200)
	expect(t, s.do("GET", "/api/v1/zzz", c, nil, ""), http.StatusNotFound)
	expect(t, s.do("GET", "/api/v2/x", c, nil, ""), http.StatusNotFound)
	if ct := s.do("GET", "/api/v1/x/y", nil, nil, "").Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Fatalf("content type %q", ct)
	}
}

// walkNullLists fails for any list field the guide reads with .length or .map
// that the API wrote as null. The page crashes on that, so it is a bug even
// when the list is genuinely empty.
func walkNullLists(t *testing.T, path string, v any, nulls *[]string) {
	t.Helper()
	switch x := v.(type) {
	case map[string]any:
		for k, val := range x {
			if val == nil {
				switch k {
				case "endpoints", "services", "keys", "params", "errors", "endpoint_docs":
					*nulls = append(*nulls, path+"."+k)
				}
				continue
			}
			walkNullLists(t, path+"."+k, val, nulls)
		}
	case []any:
		for i, val := range x {
			walkNullLists(t, path+"["+strconv.Itoa(i)+"]", val, nulls)
		}
	}
}

func TestGuideNeverSendsNullLists(t *testing.T) {
	s := newSvcHarness(t)
	c := s.login(900)

	w := s.do("GET", "/api/services", c, nil, "")
	expect(t, w, 200)
	var nulls []string
	var list map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil {
		t.Fatalf("services list is not JSON: %s", w.Body.String())
	}
	walkNullLists(t, "list", list, &nulls)

	services, _ := list["services"].([]any)
	if len(services) == 0 {
		t.Fatalf("no services listed: %s", w.Body.String())
	}
	names := make([]string, 0, len(services))
	noKeys := map[string]bool{}
	for _, raw := range services {
		svc, _ := raw.(map[string]any)
		name, _ := svc["name"].(string)
		names = append(names, name)
		if n, _ := svc["keys_count"].(float64); n == 0 {
			noKeys[name] = true
		}
	}
	if len(noKeys) == 0 {
		t.Fatal("the fixture must include a service with no keys")
	}

	// A documented service with no keys (chart) and an undocumented one with no
	// keys (futurefeed) both answer with an empty list, not null.
	for _, name := range names {
		w := s.do("GET", "/api/services/"+name, c, nil, "")
		expect(t, w, 200)
		var d map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &d); err != nil {
			t.Fatalf("%s: not JSON: %s", name, w.Body.String())
		}
		walkNullLists(t, name, d, &nulls)
		if noKeys[name] {
			if keys, ok := d["keys"].([]any); !ok || len(keys) != 0 {
				t.Errorf("%s has no keys; keys=%v, want []", name, d["keys"])
			}
			if total, _ := d["keys_total"].(float64); total != 0 {
				t.Errorf("%s: keys_total=%v", name, d["keys_total"])
			}
		}
		// currency.symbols documents no parameters, so an endpoint with an empty
		// params list is always in the walk above.
		eps, _ := d["endpoints"].([]any)
		for _, raw := range eps {
			e, _ := raw.(map[string]any)
			if p, ok := e["params"].([]any); !ok {
				t.Errorf("%s.%v: params is not a list", name, e["name"])
			} else if len(p) == 0 && name == "currency" && e["name"] == "symbols" {
				// the endpoint with no params the walk must cover
			}
		}
	}
	if !strings.Contains(fmt.Sprint(names), "chart") || !strings.Contains(fmt.Sprint(names), "futurefeed") {
		t.Fatalf("names: %v", names)
	}
	if len(nulls) > 0 {
		slices.Sort(nulls)
		t.Fatalf("null list fields: %v", slices.Compact(nulls))
	}
}
