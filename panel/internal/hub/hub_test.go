package hub

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	panelv1 "github.com/mrjvadi/platform-contracts/panel/v1"

	"github.com/mrjvadi/panel/internal/auth"
	"github.com/mrjvadi/panel/internal/directory"
	"github.com/mrjvadi/panel/internal/session"
)

// ── fakes ──────────────────────────────────────────────────────────────────

type fakeDir struct{ bots []directory.Bot }

func (d *fakeDir) BotsFor(_ context.Context, id int64) ([]directory.Bot, error) {
	var out []directory.Bot
	for _, b := range d.bots {
		for _, a := range b.Admins {
			if a == id {
				out = append(out, b)
			}
		}
	}
	return out, nil
}

func (d *fakeDir) Bot(_ context.Context, instance string, id int64) (directory.Bot, bool, error) {
	for _, b := range d.bots {
		if b.Instance == instance {
			for _, a := range b.Admins {
				if a == id {
					return b, true, nil
				}
			}
			return b, false, nil
		}
	}
	return directory.Bot{}, false, nil
}

// upstream is a stand-in product: it echoes what it received.
type echo struct {
	Method  string              `json:"method"`
	Path    string              `json:"path"`
	Headers map[string][]string `json:"headers"`
	Body    string              `json:"body"`
}

func upstream(t *testing.T) *httptest.Server {
	t.Helper()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		w.Header().Set("Set-Cookie", "product=leak; Path=/")
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(echo{Method: r.Method, Path: r.URL.RequestURI(), Headers: r.Header, Body: string(body)})
	}))
	t.Cleanup(s.Close)
	return s
}

// ── harness ────────────────────────────────────────────────────────────────

const (
	botToken = "123456:TEST-TOKEN"
	public   = "https://panel.example"
)

type harness struct {
	t   *testing.T
	h   *Hub
	pub ed25519.PublicKey
	now time.Time
	up  *httptest.Server
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	sessions, err := session.New([]byte(strings.Repeat("s", 32)), true)
	if err != nil {
		t.Fatal(err)
	}
	up := upstream(t)
	dir := &fakeDir{bots: []directory.Bot{
		{Instance: "inst-a", Product: "uploader", Title: "A", AdminURL: up.URL, Admins: []int64{100, 200}},
		{Instance: "inst-b", Product: "uploader", Title: "B", AdminURL: up.URL, Admins: []int64{200}},
	}}
	hs := &harness{t: t, pub: pub, now: time.Date(2026, 9, 21, 12, 0, 0, 0, time.UTC), up: up}
	h, err := New(Config{PublicURL: public, BotToken: botToken, BotUsername: "hubbot", Key: priv},
		sessions, dir, func() time.Time { return hs.now }, nil)
	if err != nil {
		t.Fatal(err)
	}
	hs.h = h
	return hs
}

// login performs the widget callback and returns the session cookie.
func (h *harness) login(user int64) *http.Cookie {
	h.t.Helper()
	q := auth.Sign(botToken, map[string]string{
		"id": strconv.FormatInt(user, 10), "first_name": "T", "auth_date": strconv.FormatInt(h.now.Unix(), 10),
	})
	q.Set("next", "/bots/inst-a/")
	w := h.do("GET", "/auth/telegram?"+q.Encode(), nil, nil, "")
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/bots/inst-a/" {
		h.t.Fatalf("login: %d %s %s", w.Code, w.Header().Get("Location"), w.Body.String())
	}
	for _, c := range w.Result().Cookies() {
		if c.Name == session.Name {
			return c
		}
	}
	h.t.Fatal("no session cookie issued")
	return nil
}

func (h *harness) do(method, path string, cookie *http.Cookie, hdr map[string]string, body string) *httptest.ResponseRecorder {
	h.t.Helper()
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	if cookie != nil {
		r.AddCookie(cookie)
	}
	for k, v := range hdr {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	h.h.ServeHTTP(w, r)
	return w
}

func expect(t *testing.T, w *httptest.ResponseRecorder, code int) {
	t.Helper()
	if w.Code != code {
		t.Fatalf("status %d, want %d: %s", w.Code, code, w.Body.String())
	}
}

func decodeEcho(t *testing.T, w *httptest.ResponseRecorder) echo {
	t.Helper()
	var e echo
	if err := json.Unmarshal(w.Body.Bytes(), &e); err != nil {
		t.Fatalf("not an echo: %s", w.Body.String())
	}
	return e
}

// ── tests ──────────────────────────────────────────────────────────────────

func TestConfigNeedsEverything(t *testing.T) {
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	sessions, _ := session.New([]byte(strings.Repeat("s", 32)), true)
	dir := &fakeDir{}
	ok := Config{PublicURL: public, BotToken: botToken, BotUsername: "b", Key: priv}
	for name, c := range map[string]Config{
		"no url":   {BotToken: "t", BotUsername: "b", Key: priv},
		"no token": {PublicURL: public, BotUsername: "b", Key: priv},
		"no key":   {PublicURL: public, BotToken: "t", BotUsername: "b"},
		"bad url":  {PublicURL: "panel.example", BotToken: "t", BotUsername: "b", Key: priv},
	} {
		if _, err := New(c, sessions, dir, nil, nil); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if _, err := New(ok, sessions, dir, nil, nil); err != nil {
		t.Fatal(err)
	}
}

func TestLoginIssuesSessionAndRejectsBadHash(t *testing.T) {
	h := newHarness(t)
	c := h.login(100)
	w := h.do("GET", "/api/me", c, nil, "")
	expect(t, w, http.StatusOK)
	if !strings.Contains(w.Body.String(), `"telegram_id":100`) {
		t.Fatalf("me: %s", w.Body.String())
	}
	if !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteLaxMode {
		t.Fatalf("cookie flags: %+v", c)
	}

	// A tampered login.
	q := auth.Sign(botToken, map[string]string{"id": "100", "auth_date": strconv.FormatInt(h.now.Unix(), 10)})
	q.Set("id", "200")
	expect(t, h.do("GET", "/auth/telegram?"+q.Encode(), nil, nil, ""), http.StatusForbidden)

	// A stale one.
	q = auth.Sign(botToken, map[string]string{"id": "100", "auth_date": strconv.FormatInt(h.now.Add(-time.Hour).Unix(), 10)})
	expect(t, h.do("GET", "/auth/telegram?"+q.Encode(), nil, nil, ""), http.StatusForbidden)

	// An unsafe next falls back to /.
	q = auth.Sign(botToken, map[string]string{"id": "100", "auth_date": strconv.FormatInt(h.now.Unix(), 10)})
	q.Set("next", "https://evil.example/")
	w = h.do("GET", "/auth/telegram?"+q.Encode(), nil, nil, "")
	if w.Header().Get("Location") != "/" {
		t.Fatalf("open redirect: %s", w.Header().Get("Location"))
	}
	q.Set("next", "//evil.example/")
	if w = h.do("GET", "/auth/telegram?"+q.Encode(), nil, nil, ""); w.Header().Get("Location") != "/" {
		t.Fatalf("protocol-relative redirect: %s", w.Header().Get("Location"))
	}
}

func TestSessionExpires(t *testing.T) {
	h := newHarness(t)
	c := h.login(100)
	h.now = h.now.Add(session.TTL + time.Second)
	expect(t, h.do("GET", "/api/me", c, nil, ""), http.StatusUnauthorized)
}

func TestLoggedOutRequests(t *testing.T) {
	h := newHarness(t)
	expect(t, h.do("GET", "/api/me", nil, nil, ""), http.StatusUnauthorized)
	expect(t, h.do("GET", "/api/bots", nil, nil, ""), http.StatusUnauthorized)

	// A navigation to a bot goes to the login page and back.
	w := h.do("GET", "/bots/inst-a/?x=1", nil, map[string]string{"Sec-Fetch-Mode": "navigate"}, "")
	expect(t, w, http.StatusSeeOther)
	if loc := w.Header().Get("Location"); loc != "/login?next="+url.QueryEscape("/bots/inst-a/?x=1") {
		t.Fatalf("location %q", loc)
	}
	// A fetch from a stale page gets a 401 it can show, not an HTML page.
	w = h.do("GET", "/bots/inst-a/api/codes", nil, map[string]string{"Sec-Fetch-Mode": "cors"}, "")
	expect(t, w, http.StatusUnauthorized)
	if !strings.HasPrefix(w.Header().Get("Content-Type"), "application/json") {
		t.Fatalf("content-type %q", w.Header().Get("Content-Type"))
	}
	// The app itself is public: it decides what to show.
	expect(t, h.do("GET", "/", nil, nil, ""), http.StatusOK)
	expect(t, h.do("GET", "/login", nil, nil, ""), http.StatusOK)
	expect(t, h.do("GET", "/api/config", nil, nil, ""), http.StatusOK)
}

func TestServesTheApp(t *testing.T) {
	h := newHarness(t)
	for _, p := range []string{"/", "/login?next=%2Fbots%2Finst-a%2F"} {
		w := h.do("GET", p, nil, nil, "")
		expect(t, w, http.StatusOK)
		if !strings.Contains(w.Body.String(), `<div id="root">`) {
			t.Fatalf("%s is not the app: %s", p, w.Body.String())
		}
	}
	expect(t, h.do("GET", "/assets/app.js", nil, nil, ""), http.StatusOK)
	expect(t, h.do("GET", "/assets/nope.js", nil, nil, ""), http.StatusNotFound)
	expect(t, h.do("GET", "/whatever", nil, nil, ""), http.StatusNotFound)
	w := h.do("GET", "/api/config", nil, nil, "")
	if !strings.Contains(w.Body.String(), `"bot_username":"hubbot"`) || !strings.Contains(w.Body.String(), public) {
		t.Fatalf("config: %s", w.Body.String())
	}
}

func TestBotsListHidesAdminAddress(t *testing.T) {
	h := newHarness(t)
	w := h.do("GET", "/api/bots", h.login(200), nil, "")
	expect(t, w, http.StatusOK)
	var bots []map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &bots)
	if len(bots) != 2 {
		t.Fatalf("bots: %s", w.Body.String())
	}
	if strings.Contains(w.Body.String(), h.up.URL) || strings.Contains(w.Body.String(), "admin_url") {
		t.Fatalf("admin address leaked: %s", w.Body.String())
	}
	w = h.do("GET", "/api/bots", h.login(100), nil, "")
	_ = json.Unmarshal(w.Body.Bytes(), &bots)
	if len(bots) != 1 || bots[0]["instance"] != "inst-a" {
		t.Fatalf("user 100 should see only inst-a: %s", w.Body.String())
	}
}

func TestProxySignsIdentityAndStripsClientHeaders(t *testing.T) {
	h := newHarness(t)
	c := h.login(100)
	w := h.do("GET", "/bots/inst-a/api/codes?limit=5", c, map[string]string{
		panelv1.HeaderIdentity: "forged",
		"x-panel-identity":     "forged-too",
		"X-Panel-Whatever":     "x",
	}, "")
	expect(t, w, http.StatusOK)
	e := decodeEcho(t, w)
	if e.Path != "/api/codes?limit=5" {
		t.Fatalf("path %q: the prefix must be stripped", e.Path)
	}
	toks := e.Headers[http.CanonicalHeaderKey(panelv1.HeaderIdentity)]
	if len(toks) != 1 {
		t.Fatalf("identity headers: %v", toks)
	}
	id, err := panelv1.Verify(h.pub, toks[0], "inst-a", h.now.Add(30*time.Second))
	if err != nil || id.TelegramID != 100 {
		t.Fatalf("token: %v %+v", err, id)
	}
	if got := e.Headers[http.CanonicalHeaderKey(panelv1.HeaderPrefix)]; len(got) != 1 || got[0] != "/bots/inst-a" {
		t.Fatalf("prefix: %v", got)
	}
	if _, ok := e.Headers["X-Panel-Whatever"]; ok {
		t.Fatal("client X-Panel-* header reached the product")
	}
	if _, ok := e.Headers["Cookie"]; ok {
		t.Fatal("the hub's session cookie reached the product")
	}
	if w.Header().Get("Set-Cookie") != "" {
		t.Fatal("a product cookie reached the browser")
	}
}

func TestProxyRootAndInstanceTokenBinding(t *testing.T) {
	h := newHarness(t)
	c := h.login(200)
	w := h.do("GET", "/bots/inst-b/", c, nil, "")
	expect(t, w, http.StatusOK)
	e := decodeEcho(t, w)
	if e.Path != "/" {
		t.Fatalf("root path %q", e.Path)
	}
	tok := e.Headers[http.CanonicalHeaderKey(panelv1.HeaderIdentity)][0]
	if _, err := panelv1.Verify(h.pub, tok, "inst-a", h.now); err == nil {
		t.Fatal("a token for inst-b verified for inst-a")
	}
}

func TestProxyRefusesBotsThePersonDoesNotAdminister(t *testing.T) {
	h := newHarness(t)
	c := h.login(100) // admin of inst-a only
	expect(t, h.do("GET", "/bots/inst-b/", c, nil, ""), http.StatusNotFound)
	expect(t, h.do("GET", "/bots/no-such/", c, nil, ""), http.StatusNotFound)
}

func TestProxyStateChangesNeedSameOrigin(t *testing.T) {
	h := newHarness(t)
	c := h.login(100)
	body := `{"title":"x"}`
	expect(t, h.do("PUT", "/bots/inst-a/api/codes/abc", c, map[string]string{"Content-Type": "application/json"}, body), http.StatusForbidden)
	expect(t, h.do("PUT", "/bots/inst-a/api/codes/abc", c, map[string]string{"Origin": "https://evil.example"}, body), http.StatusForbidden)
	w := h.do("PUT", "/bots/inst-a/api/codes/abc", c, map[string]string{"Origin": public, "Content-Type": "application/json"}, body)
	expect(t, w, http.StatusOK)
	e := decodeEcho(t, w)
	if e.Method != "PUT" || e.Body != body {
		t.Fatalf("echo: %+v", e)
	}
	// Referer serves for browsers that omit Origin.
	expect(t, h.do("DELETE", "/bots/inst-a/api/codes/abc", c, map[string]string{"Referer": public + "/bots/inst-a/"}, ""), http.StatusOK)
}

func TestProxyUpstreamDown(t *testing.T) {
	h := newHarness(t)
	c := h.login(100)
	h.up.Close()
	w := h.do("GET", "/bots/inst-a/", c, nil, "")
	expect(t, w, http.StatusBadGateway)
	if !strings.Contains(w.Body.String(), "not reachable") {
		t.Fatalf("body: %s", w.Body.String())
	}
}

func TestLogout(t *testing.T) {
	h := newHarness(t)
	c := h.login(100)
	expect(t, h.do("POST", "/api/logout", c, nil, ""), http.StatusForbidden)
	w := h.do("POST", "/api/logout", c, map[string]string{"Origin": public}, "")
	expect(t, w, http.StatusNoContent)
	cleared := false
	for _, ck := range w.Result().Cookies() {
		if ck.Name == session.Name && ck.MaxAge < 0 {
			cleared = true
		}
	}
	if !cleared {
		t.Fatal("cookie not cleared")
	}
}

func TestJump(t *testing.T) {
	h := newHarness(t)
	w := h.do("GET", "/go/inst-a", nil, nil, "")
	expect(t, w, http.StatusSeeOther)
	if w.Header().Get("Location") != "/bots/inst-a/" {
		t.Fatalf("location %q", w.Header().Get("Location"))
	}
}

func TestSafeNext(t *testing.T) {
	for next, want := range map[string]bool{
		"/": true, "/bots/x/": true, "/bots/x/?a=1": true,
		"": false, "//evil": false, "https://evil": false, "/\\evil": false, "bots/x": false,
	} {
		if got := safeNext(next); got != want {
			t.Errorf("safeNext(%q) = %v, want %v", next, got, want)
		}
	}
}

func TestIsNavigation(t *testing.T) {
	r := httptest.NewRequest("GET", "/", nil)
	r.Header.Set("Sec-Fetch-Mode", "navigate")
	if !isNavigation(r) {
		t.Fatal("navigate")
	}
	r.Header.Set("Sec-Fetch-Mode", "cors")
	r.Header.Set("Accept", "text/html")
	if isNavigation(r) {
		t.Fatal("Sec-Fetch-Mode wins over Accept")
	}
	r.Header.Del("Sec-Fetch-Mode")
	if !isNavigation(r) {
		t.Fatal("accept html")
	}
	r.Header.Set("Accept", "application/json")
	if isNavigation(r) {
		t.Fatal("accept json")
	}
}
