package hub

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
	panelv1 "github.com/mrjvadi/platform-contracts/panel/v1"
	"github.com/mrjvadi/platform-sdk-go/redisx"

	"github.com/mrjvadi/panel/internal/directory"
	"github.com/mrjvadi/panel/internal/session"
)

const (
	intA = "inst:pur_aaaaaaaaaaaaaaaaaaaaaaaa"
	intB = "inst:pur_bbbbbbbbbbbbbbbbbbbbbbbb"
	pubA = "0f8fad5b-d9cb-469f-a165-70867728950e"
	pubB = "1c8fad5b-d9cb-469f-a165-70867728950e"
)

// memAuth is the panel-auth store in memory, with the harness's clock, so a
// link can be aged without waiting ten minutes.
type memAuth struct {
	mu   sync.Mutex
	now  func() time.Time
	data map[string]memVal
}
type memVal struct {
	v   string
	exp time.Time
}

func (m *memAuth) Incr(_ context.Context, k string, d int64, _ time.Duration) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	v := m.data["n:"+k]
	n := int64(len(v.v)) + d
	m.data["n:"+k] = memVal{v: strings.Repeat("x", int(n))}
	return n, nil
}
func (m *memAuth) get(k string) (string, bool) {
	v, ok := m.data[k]
	if !ok || (!v.exp.IsZero() && !m.now().Before(v.exp)) {
		return "", false
	}
	return v.v, true
}
func (m *memAuth) Get(_ context.Context, k string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if v, ok := m.get(k); ok {
		return v, nil
	}
	return "", redisx.ErrNil
}
func (m *memAuth) GetDel(ctx context.Context, k string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	v, ok := m.get(k)
	delete(m.data, k)
	if !ok {
		return "", redisx.ErrNil
	}
	return v, nil
}
func (m *memAuth) Set(_ context.Context, k, v string, ttl time.Duration) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	e := time.Time{}
	if ttl > 0 {
		e = m.now().Add(ttl)
	}
	m.data[k] = memVal{v: v, exp: e}
	return nil
}

// pubConsole is a console that knows who owns what and speaks internal ids.
type pubConsole struct {
	*fakeConsole
	owner map[string]string // internal id -> "user:N"
	calls []string
}

func (c *pubConsole) inst(id string) creatorv1.Instance {
	return creatorv1.Instance{ID: id, User: c.owner[id], Username: "bot", Health: "healthy", AdminURL: "http://10.0.0.1:8081",
		PublicID: map[string]string{intA: pubA, intB: pubB}[id]}
}
func (c *pubConsole) Instances(_ context.Context, user string) (creatorv1.InstanceList, error) {
	out := creatorv1.InstanceList{Items: []creatorv1.Instance{}}
	for _, id := range []string{intA, intB} {
		if c.owner[id] == user {
			out.Items = append(out.Items, c.inst(id))
		}
	}
	out.Total = len(out.Items)
	return out, nil
}
func (c *pubConsole) Instance(_ context.Context, id, user string) (creatorv1.Instance, error) {
	c.calls = append(c.calls, "instance:"+id)
	if c.owner[id] != user || user == "" {
		return creatorv1.Instance{}, errorsv1.New(errorsv1.CodeNotFound, "instance: not found")
	}
	return c.inst(id), nil
}
func (c *pubConsole) Purchases(_ context.Context, user string) (creatorv1.PurchaseList, error) {
	l := creatorv1.PurchaseList{Items: []creatorv1.Purchase{}}
	for _, id := range []string{intA, intB} {
		if c.owner[id] == user {
			l.Items = append(l.Items, creatorv1.Purchase{ID: "pur_" + id[len("inst:pur_"):], State: "completed", Instance: id, Username: "bot"})
		}
	}
	// A removed bot: its id is not in anyone's list any more.
	l.Items = append(l.Items, creatorv1.Purchase{ID: "pur_gone", State: "refused", Instance: "inst:pur_gone"})
	return l, nil
}
func (c *pubConsole) Domains(_ context.Context, id, user string) (creatorv1.DomainList, error) {
	c.calls = append(c.calls, "domains:"+id)
	if c.owner[id] != user {
		return creatorv1.DomainList{}, errorsv1.New(errorsv1.CodeNotFound, "instance: not found")
	}
	return creatorv1.DomainList{Items: []creatorv1.Domain{{Host: "x.bots.test", Instance: id, Kind: creatorv1.DomainDefault, State: creatorv1.DomainActive}}}, nil
}

type pubH struct {
	*harness
	con  *pubConsole
	dir  *fakeDir
	auth *memAuth
}

func newPubHarness(t *testing.T, withAuth bool) *pubH {
	t.Helper()
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	sessions, _ := session.New([]byte(strings.Repeat("s", 32)), true)
	hs := &harness{t: t, pub: pub, now: time.Date(2026, 9, 21, 12, 0, 0, 0, time.UTC), up: upstream(t)}
	dir := &fakeDir{bots: []directory.Bot{
		{Instance: intA, PublicID: pubA, Product: "uploader", Title: "A", AdminURL: hs.up.URL, Admins: []int64{100}},
		{Instance: intB, PublicID: pubB, Product: "uploader", Title: "B", AdminURL: hs.up.URL, Admins: []int64{200}},
	}}
	con := &pubConsole{fakeConsole: &fakeConsole{}, owner: map[string]string{intA: "user:100", intB: "user:200"}}
	cfg := Config{PublicURL: public, BotToken: botToken, BotUsername: "hubbot", Key: priv, Console: con, Admins: []int64{900}}
	ph := &pubH{harness: hs, con: con, dir: dir}
	if withAuth {
		ph.auth = &memAuth{now: func() time.Time { return hs.now }, data: map[string]memVal{}}
		cfg.PanelAuth = ph.auth
	}
	h, err := New(cfg, sessions, dir, func() time.Time { return hs.now }, nil)
	if err != nil {
		t.Fatal(err)
	}
	hs.h = h
	return ph
}

func walk(v any, f func(string)) {
	switch x := v.(type) {
	case string:
		f(x)
	case []any:
		for _, e := range x {
			walk(e, f)
		}
	case map[string]any:
		for k, e := range x {
			f(k)
			walk(e, f)
		}
	}
}

// ── the translation layer ──────────────────────────────────────────────────

// Every customer endpoint's JSON is walked: not one string may carry "inst:".
func TestCustomerJSONNeverCarriesAnInternalID(t *testing.T) {
	h := newPubHarness(t, true)
	c := h.login(100)
	for _, p := range []string{
		"/api/bots", "/api/instances", "/api/instances/" + pubA, "/api/purchases", "/api/bots/" + pubA + "/domains",
		"/api/instances/" + intA, // an old-form call from an open tab
	} {
		w := h.do("GET", p, c, nil, "")
		if w.Code != 200 {
			t.Fatalf("%s: %d %s", p, w.Code, w.Body)
		}
		var v any
		if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
			t.Fatalf("%s: %v", p, err)
		}
		walk(v, func(s string) {
			if strings.Contains(s, "inst:") {
				t.Errorf("%s: internal id in %q", p, s)
			}
		})
		if strings.Contains(w.Body.String(), "inst:") {
			t.Errorf("%s: raw body has an internal id: %s", p, w.Body)
		}
	}
	// The instance is named by its uuid, and the panel path follows.
	w := h.do("GET", "/api/instances/"+pubA, c, nil, "")
	if !strings.Contains(w.Body.String(), `"id":"`+pubA+`"`) || !strings.Contains(w.Body.String(), `"panel":"/bots/`+pubA+`/"`) {
		t.Fatalf("instance view: %s", w.Body)
	}
	w = h.do("GET", "/api/purchases", c, nil, "")
	if !strings.Contains(w.Body.String(), `"instance":"`+pubA+`"`) {
		t.Fatalf("purchases: %s", w.Body)
	}
}

func TestPublicIDInPathReachesTheConsoleAsTheInternalID(t *testing.T) {
	h := newPubHarness(t, true)
	c := h.login(100)
	expect(t, h.do("GET", "/api/instances/"+pubA, c, nil, ""), 200)
	expect(t, h.do("GET", "/api/bots/"+pubA+"/domains", c, nil, ""), 200)
	if got := strings.Join(h.con.calls, ","); got != "instance:"+intA+",domains:"+intA {
		t.Fatalf("console saw %s", got)
	}
	// Somebody else's uuid is not translated: it is simply not a bot of theirs.
	w := h.do("GET", "/api/instances/"+pubB, c, nil, "")
	expect(t, w, http.StatusNotFound)
	if strings.Contains(w.Body.String(), intB) {
		t.Fatal("leaked the other bot's internal id")
	}
	// Not canonical: not an address at all.
	expect(t, h.do("GET", "/api/instances/"+strings.ToUpper(pubA), c, nil, ""), http.StatusNotFound)
	expect(t, h.do("GET", "/api/instances/"+pubA+"x", c, nil, ""), http.StatusNotFound)
}

// Without public ids (an old creator) nothing is translated and nothing breaks.
func TestOldCreatorWithoutPublicIDsIsUntouched(t *testing.T) {
	h := newPubHarness(t, false)
	for i := range h.dir.bots {
		h.dir.bots[i].PublicID = ""
	}
	h.con.owner = map[string]string{intA: "user:100"}
	w := h.do("GET", "/api/instances/"+intA, h.login(100), nil, "")
	expect(t, w, 200)
	if !strings.Contains(w.Body.String(), intA) {
		t.Fatalf("legacy answer was rewritten: %s", w.Body)
	}
}

func TestAdminEndpointsKeepInternalIDs(t *testing.T) {
	h := newPubHarness(t, true)
	// /api/admin/ is not translated in either direction.
	w := h.do("GET", "/api/admin/instances", h.login(900), nil, "")
	expect(t, w, 200)
}

// ── the proxy and the old links ────────────────────────────────────────────

func TestProxyByPublicIDSignsTheInternalID(t *testing.T) {
	h := newPubHarness(t, true)
	w := h.do("GET", "/bots/"+pubA+"/api/x?y=1", h.login(100), nil, "")
	expect(t, w, 200)
	e := decodeEcho(t, w)
	if e.Path != "/api/x?y=1" {
		t.Fatalf("path %q", e.Path)
	}
	id, err := panelv1.Verify(h.pub, e.Headers[http.CanonicalHeaderKey(panelv1.HeaderIdentity)][0], intA, h.now)
	if err != nil || id.TelegramID != 100 || id.Instance != intA {
		t.Fatalf("identity: %v %+v", err, id)
	}
	if got := e.Headers[http.CanonicalHeaderKey(panelv1.HeaderPrefix)][0]; got != "/bots/"+pubA {
		t.Fatalf("prefix %q", got)
	}
	// Somebody else's uuid, an unknown one, and look-alikes: all not found.
	c := h.login(100)
	for _, ref := range []string{pubB, "2c8fad5b-d9cb-469f-a165-70867728950e", strings.ToUpper(pubA), pubA + "x", pubA + "%2Fx", pubA + "%00"} {
		if w := h.do("GET", "/bots/"+ref+"/", c, nil, ""); w.Code != 404 {
			t.Errorf("/bots/%s/: %d", ref, w.Code)
		}
	}
}

var navigate = map[string]string{"Sec-Fetch-Mode": "navigate"}

func TestOldBotLinksRedirectToThePublicID(t *testing.T) {
	h := newPubHarness(t, true)
	c := h.login(100)
	w := h.do("GET", "/bots/"+intA+"/files/x?tab=2", c, navigate, "")
	expect(t, w, http.StatusFound)
	if loc := w.Header().Get("Location"); loc != "/bots/"+pubA+"/files/x?tab=2" {
		t.Fatalf("location %q", loc)
	}
	expect(t, h.do("HEAD", "/bots/"+intA+"/", c, navigate, ""), http.StatusFound)
	// A write, an asset, an API call from a tab opened before: served as before.
	expect(t, h.do("POST", "/bots/"+intA+"/api/x", c, map[string]string{"Origin": public, "Sec-Fetch-Mode": "navigate"}, "{}"), 200)
	w = h.do("GET", "/bots/"+intA+"/api/codes", c, map[string]string{"Sec-Fetch-Mode": "cors"}, "")
	expect(t, w, 200)
	if got := decodeEcho(t, w).Headers[http.CanonicalHeaderKey(panelv1.HeaderPrefix)][0]; got != "/bots/"+intA {
		t.Fatalf("old prefix kept for the open tab, got %q", got)
	}
	// Not theirs, or logged out: the same answers as before.
	expect(t, h.do("GET", "/bots/"+intB+"/", c, navigate, ""), http.StatusNotFound)
	w = h.do("GET", "/bots/"+intA+"/", nil, navigate, "")
	expect(t, w, http.StatusSeeOther)
	if !strings.HasPrefix(w.Header().Get("Location"), "/login?next=") {
		t.Fatalf("logged out: %q", w.Header().Get("Location"))
	}
}

func TestJumpUsesThePublicIDOnlyForTheOwner(t *testing.T) {
	h := newPubHarness(t, true)
	w := h.do("GET", "/go/"+intA, h.login(100), nil, "")
	expect(t, w, http.StatusSeeOther)
	if w.Header().Get("Location") != "/bots/"+pubA+"/" {
		t.Fatalf("owner: %q", w.Header().Get("Location"))
	}
	for name, ck := range map[string]*http.Cookie{"stranger": h.login(200), "logged out": nil} {
		w = h.do("GET", "/go/"+intA, ck, nil, "")
		if w.Header().Get("Location") != "/bots/"+intA+"/" {
			t.Errorf("%s: %q", name, w.Header().Get("Location"))
		}
	}
	w = h.do("GET", "/go/"+pubA, nil, nil, "")
	if w.Header().Get("Location") != "/bots/"+pubA+"/" {
		t.Fatalf("uuid: %q", w.Header().Get("Location"))
	}
}

// ── one-time entry ─────────────────────────────────────────────────────────

func (h *pubH) mint(user int64, bot string) (token string, w *httptest.ResponseRecorder) {
	h.t.Helper()
	w = h.do("POST", "/api/instances/"+bot+"/entry-link", h.login(user), map[string]string{"Origin": public}, "")
	if w.Code != 200 {
		return "", w
	}
	var v struct {
		URL string `json:"url"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
		h.t.Fatal(err)
	}
	i := strings.Index(v.URL, "#")
	if i < 0 || !strings.HasPrefix(v.URL, public+"/enter/"+bot+"#") {
		h.t.Fatalf("link %q", v.URL)
	}
	return v.URL[i+1:], w
}

func (h *pubH) redeem(token, bot string, origin string) *httptest.ResponseRecorder {
	body, _ := json.Marshal(map[string]string{"token": token, "bot": bot})
	return h.do("POST", "/auth/enter", nil, map[string]string{"Origin": origin}, string(body))
}

func botCookie(w *httptest.ResponseRecorder) *http.Cookie {
	for _, c := range w.Result().Cookies() {
		if c.Name == session.BotName {
			return c
		}
	}
	return nil
}

func TestEntryLinkHappyPathAndScope(t *testing.T) {
	h := newPubHarness(t, true)
	tok, w := h.mint(100, pubA)
	if tok == "" {
		t.Fatalf("mint: %d %s", w.Code, w.Body)
	}
	if strings.Contains(w.Body.String(), "inst:") {
		t.Fatal("internal id in the link")
	}
	// Only a hash is stored, in the login links' format.
	raw, _ := base64.RawURLEncoding.DecodeString(tok)
	d := sha256.Sum256(raw)
	key := "link:enter:" + hex.EncodeToString(d[:])
	if v, ok := h.auth.data[key]; !ok || v.v != "100:"+pubA || v.exp.Sub(h.now) != 10*time.Minute {
		t.Fatalf("stored %+v", h.auth.data[key])
	}
	for k, v := range h.auth.data {
		if strings.Contains(k, tok) || strings.Contains(v.v, tok) {
			t.Fatal("the token itself was stored")
		}
	}

	r := h.redeem(tok, pubA, public)
	expect(t, r, http.StatusNoContent)
	c := botCookie(r)
	if c == nil || !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteLaxMode || c.Path != "/bots/"+pubA+"/" || c.MaxAge != int((12*time.Hour).Seconds()) {
		t.Fatalf("cookie %+v", c)
	}
	// It opens that bot's panel, with the internal id signed and the public prefix.
	w = h.do("GET", "/bots/"+pubA+"/x", c, nil, "")
	expect(t, w, 200)
	e := decodeEcho(t, w)
	id, err := panelv1.Verify(h.pub, e.Headers[http.CanonicalHeaderKey(panelv1.HeaderIdentity)][0], intA, h.now)
	if err != nil || id.TelegramID != 100 {
		t.Fatalf("identity %v %+v", err, id)
	}
	if _, has := e.Headers["Cookie"]; has {
		t.Fatal("the entry cookie reached the product")
	}
	// A write needs the same origin, as always.
	expect(t, h.do("POST", "/bots/"+pubA+"/api/x", c, nil, "{}"), http.StatusForbidden)
	expect(t, h.do("POST", "/bots/"+pubA+"/api/x", c, map[string]string{"Origin": "https://evil.example"}, "{}"), http.StatusForbidden)
	expect(t, h.do("POST", "/bots/"+pubA+"/api/x", c, map[string]string{"Origin": public}, "{}"), 200)

	// It is not a login: nothing else opens.
	for _, p := range []string{"/api/me", "/api/wallet", "/api/instances", "/api/bots", "/api/purchases", "/api/instances/" + pubA, "/api/bots/" + pubA + "/domains"} {
		if w := h.do("GET", p, c, nil, ""); w.Code != http.StatusUnauthorized {
			t.Errorf("%s with only the entry cookie: %d", p, w.Code)
		}
	}
	expect(t, h.do("POST", "/api/instances/"+pubA+"/entry-link", c, map[string]string{"Origin": public}, ""), http.StatusUnauthorized)
	// Not another bot, not a look-alike path, not the old-form path.
	for _, p := range []string{"/bots/" + pubB + "/", "/bots/" + intA + "/", "/bots/" + strings.ToUpper(pubA) + "/", "/bots/" + pubA + "x/", "/bots/" + pubA + "%2F..%2F" + pubB + "/", "/bots/" + pubA + "/../" + pubB + "/"} {
		w := h.do("GET", p, c, nil, "")
		if w.Code == 200 {
			t.Errorf("%s: served with the entry cookie", p)
		}
	}
	// The same cookie value sent for another bot's path (a browser would not,
	// but a script can) is refused by the bot binding.
	moved := *c
	expect(t, h.do("GET", "/bots/"+pubB+"/", &moved, navigate, ""), http.StatusSeeOther)
	// Presented as a login cookie it is nothing.
	asLogin := &http.Cookie{Name: session.Name, Value: c.Value}
	expect(t, h.do("GET", "/api/me", asLogin, nil, ""), http.StatusUnauthorized)
}

func TestEntryLinkIsSingleUseAndExpires(t *testing.T) {
	h := newPubHarness(t, true)
	tok, _ := h.mint(100, pubA)
	expect(t, h.redeem(tok, pubA, public), http.StatusNoContent)
	expect(t, h.redeem(tok, pubA, public), http.StatusUnauthorized)

	tok, _ = h.mint(100, pubA)
	h.now = h.now.Add(10*time.Minute + time.Second)
	expect(t, h.redeem(tok, pubA, public), http.StatusUnauthorized)

	// Wrong bot on the page: refused, and the token is spent.
	h.now = h.now.Add(-time.Hour)
	tok, _ = h.mint(100, pubA)
	expect(t, h.redeem(tok, pubB, public), http.StatusUnauthorized)
	expect(t, h.redeem(tok, pubA, public), http.StatusUnauthorized)

	// Malformed, foreign origin, no bot.
	tok, _ = h.mint(100, pubA)
	expect(t, h.redeem("short", pubA, public), http.StatusUnauthorized)
	expect(t, h.redeem(tok, strings.ToUpper(pubA), public), http.StatusUnauthorized)
	expect(t, h.redeem(tok, pubA, "https://evil.example"), http.StatusForbidden)
	expect(t, h.redeem(tok, "", public), http.StatusUnauthorized)
}

func TestEntryLinkOnlyForYourOwnBot(t *testing.T) {
	h := newPubHarness(t, true)
	if tok, w := h.mint(100, pubB); tok != "" || w.Code != http.StatusNotFound {
		t.Fatalf("a stranger minted a link: %d %s", w.Code, w.Body)
	}
	// A tab opened before still works; the link names the uuid.
	w := h.do("POST", "/api/instances/"+intA+"/entry-link", h.login(100), map[string]string{"Origin": public}, "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), "/enter/"+pubA+"#") || strings.Contains(w.Body.String(), "inst:") {
		t.Fatalf("old-form id: %d %s", w.Code, w.Body)
	}
	// Cross-site mint is refused; logged out too.
	expect(t, h.do("POST", "/api/instances/"+pubA+"/entry-link", h.login(100), nil, ""), http.StatusForbidden)
	expect(t, h.do("POST", "/api/instances/"+pubA+"/entry-link", nil, map[string]string{"Origin": public}, ""), http.StatusUnauthorized)
}

func TestEntryCookieDiesWithOwnership(t *testing.T) {
	h := newPubHarness(t, true)
	tok, _ := h.mint(100, pubA)
	c := botCookie(h.redeem(tok, pubA, public))
	expect(t, h.do("GET", "/bots/"+pubA+"/", c, nil, ""), 200)
	h.dir.bots[0].Admins = []int64{200} // the bot changed hands
	expect(t, h.do("GET", "/bots/"+pubA+"/", c, nil, ""), http.StatusNotFound)
	// And a link made before the change cannot be redeemed after it.
	h.dir.bots[0].Admins = []int64{100}
	tok, _ = h.mint(100, pubA)
	h.dir.bots[0].Admins = []int64{200}
	expect(t, h.redeem(tok, pubA, public), http.StatusUnauthorized)
}

func TestEntryCookieTamperedOrExpired(t *testing.T) {
	h := newPubHarness(t, true)
	tok, _ := h.mint(100, pubA)
	c := botCookie(h.redeem(tok, pubA, public))
	bad := *c
	bad.Value = strings.Replace(c.Value, "100.", "200.", 1)
	w := h.do("GET", "/bots/"+pubA+"/", &bad, navigate, "")
	expect(t, w, http.StatusSeeOther) // to the login page, as for a stranger
	expect(t, h.do("GET", "/bots/"+pubA+"/", &bad, nil, ""), http.StatusUnauthorized)
	bad.Value = c.Value[:len(c.Value)-3] + "AAA"
	expect(t, h.do("GET", "/bots/"+pubA+"/", &bad, navigate, ""), http.StatusSeeOther)
	h.now = h.now.Add(12*time.Hour + time.Second)
	expect(t, h.do("GET", "/bots/"+pubA+"/", c, navigate, ""), http.StatusSeeOther)
	expect(t, h.do("GET", "/bots/"+pubA+"/", nil, navigate, ""), http.StatusSeeOther)
}

func TestEntryWebSocketWorksWithTheEntryCookie(t *testing.T) {
	h := newPubHarness(t, true)
	tok, _ := h.mint(100, pubA)
	c := botCookie(h.redeem(tok, pubA, public))
	ws := map[string]string{"Connection": "Upgrade", "Upgrade": "websocket", "Origin": public, "Sec-WebSocket-Version": "13", "Sec-WebSocket-Key": "dGhlIHNhbXBsZSBub25jZQ=="}
	w := h.do("GET", "/bots/"+pubA+"/api/status/ws", c, ws, "")
	if w.Code == http.StatusForbidden || w.Code == http.StatusNotFound || w.Code == http.StatusSeeOther || w.Code == http.StatusUnauthorized {
		t.Fatalf("the socket was refused at the hub: %d %s", w.Code, w.Body)
	}
	ws["Origin"] = "https://evil.example"
	expect(t, h.do("GET", "/bots/"+pubA+"/api/status/ws", c, ws, ""), http.StatusForbidden)
}

func TestEntryFeatureIsHiddenWithoutPanelAuth(t *testing.T) {
	h := newPubHarness(t, false)
	expect(t, h.do("POST", "/api/instances/"+pubA+"/entry-link", h.login(100), map[string]string{"Origin": public}, ""), http.StatusNotFound)
	expect(t, h.redeem("x", pubA, public), http.StatusNotFound)
	if strings.Contains(h.do("GET", "/api/config", nil, nil, "").Body.String(), "entry_link") {
		t.Fatal("config advertises the feature")
	}
	// Everything else works as before.
	expect(t, h.do("GET", "/bots/"+pubA+"/", h.login(100), nil, ""), 200)
	expect(t, h.do("GET", "/enter/"+pubA, nil, nil, ""), 200) // the app's page
}

func TestEntryPageIsTheApp(t *testing.T) {
	h := newPubHarness(t, true)
	w := h.do("GET", "/enter/"+pubA, nil, nil, "")
	expect(t, w, 200)
	if !strings.Contains(w.Body.String(), "<div id=\"root\"") && !strings.Contains(w.Body.String(), "<html") {
		t.Fatalf("not the app: %.200s", w.Body)
	}
	if !strings.Contains(h.do("GET", "/api/config", nil, nil, "").Body.String(), `"entry_link":true`) {
		t.Fatal("config does not advertise the feature")
	}
}

// The creator bot's links are the same record in a real Redis: the entry
// token is spent once there too.
func TestEntryLinkAgainstRealRedis(t *testing.T) {
	u := os.Getenv("PANEL_AUTH_TEST_REDIS_URL")
	if u == "" {
		t.Skip("set PANEL_AUTH_TEST_REDIS_URL to an isolated Redis test database")
	}
	h := newPubHarness(t, true)
	store, err := redisx.Open(context.Background(), u, "panel-enter-test:"+rand.Text())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	h.h.cfg.PanelAuth = store
	tok, w := h.mint(100, pubA)
	if tok == "" {
		t.Fatalf("mint %d %s", w.Code, w.Body)
	}
	expect(t, h.redeem(tok, pubA, public), http.StatusNoContent)
	expect(t, h.redeem(tok, pubA, public), http.StatusUnauthorized)
	// A token written the way the creator bot writes it.
	var raw [32]byte
	_, _ = rand.Read(raw[:])
	d := sha256.Sum256(raw[:])
	if err := store.Set(context.Background(), "link:enter:"+hex.EncodeToString(d[:]), "100:"+pubA, 10*time.Minute); err != nil {
		t.Fatal(err)
	}
	expect(t, h.redeem(base64.RawURLEncoding.EncodeToString(raw[:]), pubA, public), http.StatusNoContent)
}
