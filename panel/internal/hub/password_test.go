package hub

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/mrjvadi/platform-sdk-go/redisx"
)

func TestCreatorAuthentication(t *testing.T) {
	redisURL := os.Getenv("PANEL_AUTH_TEST_REDIS_URL")
	if redisURL == "" {
		t.Skip("set PANEL_AUTH_TEST_REDIS_URL to an isolated Redis test database")
	}
	ctx := context.Background()
	namespace := "panel-auth-test:" + rand.Text()
	store, err := redisx.Open(ctx, redisURL, namespace)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = store.Del(ctx, "password:100")
		_ = store.Close()
	})
	hs := newHarness(t)
	hs.h.cfg.PanelAuth = store
	post := func(route string, in authInput, origin string) *httptest.ResponseRecorder {
		t.Helper()
		body, err := json.Marshal(in)
		if err != nil {
			t.Fatal(err)
		}
		return hs.do("POST", "/auth/"+route, nil, map[string]string{"Origin": origin}, string(body))
	}
	expect := func(w *httptest.ResponseRecorder, status int) {
		t.Helper()
		if w.Code != status || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("want %d and no-store, got %d: %s", status, w.Code, w.Body)
		}
	}
	mint := func(purpose string, ttl time.Duration) string {
		t.Helper()
		var raw [32]byte
		if _, err := rand.Read(raw[:]); err != nil {
			t.Fatal(err)
		}
		digest := sha256.Sum256(raw[:])
		if err := store.Set(ctx, "link:"+purpose+":"+hex.EncodeToString(digest[:]), "100", ttl); err != nil {
			t.Fatal(err)
		}
		return base64.RawURLEncoding.EncodeToString(raw[:])
	}
	checkSession := func(w *httptest.ResponseRecorder) {
		t.Helper()
		expect(w, http.StatusNoContent)
		cookies := w.Result().Cookies()
		if len(cookies) != 1 || !cookies[0].HttpOnly || !cookies[0].Secure {
			t.Fatal("expected a secure session cookie")
		}
		me := hs.do("GET", "/api/me", cookies[0], nil, "")
		if me.Code != 200 || !strings.Contains(me.Body.String(), `"telegram_id":100`) {
			t.Fatalf("wrong session identity: %d %s", me.Code, me.Body)
		}
	}

	const password = "a long panel password"
	login := authInput{Token: mint("login", time.Minute)}
	expired := authInput{Token: mint("login", time.Second)}
	enroll := authInput{Token: mint("enroll", time.Minute), TelegramID: "200", Password: password}
	expect(post("creator-login", login, "https://unrelated.example"), http.StatusForbidden)
	expect(post("creator-login", enroll, public), http.StatusUnauthorized)
	expect(post("password-enroll", login, public), http.StatusBadRequest)
	expect(post("password-enroll", authInput{Token: login.Token, Password: password}, public), http.StatusUnauthorized)
	expect(post("password-enroll", authInput{Token: enroll.Token, Password: "short"}, public), http.StatusBadRequest)
	w := post("password-enroll", enroll, public)
	expect(w, http.StatusNoContent)
	if len(w.Result().Cookies()) != 0 {
		t.Fatal("enrollment issued a session")
	}
	expect(post("password-enroll", enroll, public), http.StatusUnauthorized)

	// A second hub replica shares nonce consumption through the same Redis.
	other := newHarness(t)
	other.h.cfg.PanelAuth = store
	body, _ := json.Marshal(login)
	headers := map[string]string{"Origin": public}
	results := make(chan *httptest.ResponseRecorder, 2)
	go func() { results <- hs.do("POST", "/auth/creator-login", nil, headers, string(body)) }()
	go func() { results <- other.do("POST", "/auth/creator-login", nil, headers, string(body)) }()
	first, second := <-results, <-results
	if first.Code != http.StatusNoContent {
		first, second = second, first
	}
	checkSession(first)
	expect(second, http.StatusUnauthorized)
	expect(post("creator-login", login, public), http.StatusUnauthorized)

	checkSession(post("password", authInput{TelegramID: "100", Password: password}, public))
	wrong := post("password", authInput{TelegramID: "100", Password: "wrong"}, public)
	unknown := post("password", authInput{TelegramID: "200", Password: password}, public)
	expect(wrong, http.StatusUnauthorized)
	expect(unknown, http.StatusUnauthorized)
	if wrong.Body.String() != unknown.Body.String() {
		t.Fatal("unknown ID and wrong password returned different errors")
	}
	replacement := "another long panel password"
	expect(post("password-enroll", authInput{Token: mint("enroll", time.Minute), Password: replacement}, public), http.StatusNoContent)
	expect(post("password", authInput{TelegramID: "100", Password: password}, public), http.StatusUnauthorized)
	checkSession(post("password", authInput{TelegramID: "100", Password: replacement}, public))
	for range 6 {
		expect(post("password", authInput{TelegramID: "100", Password: "wrong"}, public), http.StatusUnauthorized)
	}
	expect(post("password", authInput{TelegramID: "0100", Password: password}, public), http.StatusTooManyRequests)

	deadline := time.Now().Add(2 * time.Second)
	for {
		digest := sha256.Sum256(mustDecodeLink(t, expired.Token))
		_, err := store.Get(ctx, "link:login:"+hex.EncodeToString(digest[:]))
		if err == redisx.ErrNil {
			break
		}
		if err != nil || time.Now().After(deadline) {
			t.Fatalf("link did not expire: %v", err)
		}
		time.Sleep(25 * time.Millisecond)
	}
	expect(post("creator-login", expired, public), http.StatusUnauthorized)
}

func TestClientAddr(t *testing.T) {
	for _, c := range []struct {
		name, remote string
		forwarded    []string
		want         string
	}{
		{"behind the proxy", "172.18.0.5:4000", []string{"203.0.113.7"}, "203.0.113.7"},
		{"an invented entry before the proxy's", "172.18.0.5:4000", []string{"198.51.100.1, 203.0.113.7"}, "203.0.113.7"},
		{"an invented header before the proxy's", "172.18.0.5:4000", []string{"198.51.100.1", "203.0.113.7"}, "203.0.113.7"},
		{"a public peer is not believed", "203.0.113.9:4000", []string{"198.51.100.1"}, "203.0.113.9"},
		{"no header", "172.18.0.5:4000", nil, "172.18.0.5"},
		{"nonsense header", "172.18.0.5:4000", []string{"unknown"}, "172.18.0.5"},
		{"mapped v4", "[::ffff:172.18.0.5]:4000", []string{"::ffff:203.0.113.7"}, "203.0.113.7"},
		{"one v6 subscriber, one bucket", "172.18.0.5:4000", []string{"2001:db8:1:2:3:4:5:6"}, "2001:db8:1:2::/64"},
		{"no port", "172.18.0.5", []string{"203.0.113.7"}, "unknown"},
	} {
		r := httptest.NewRequest("POST", "/auth/password", nil)
		r.RemoteAddr = c.remote
		for _, v := range c.forwarded {
			r.Header.Add("X-Forwarded-For", v)
		}
		if got := clientAddr(r); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

// A stranger's wrong guesses must not lock the owner of the account out.
func TestPasswordLimitIsPerAddress(t *testing.T) {
	redisURL := os.Getenv("PANEL_AUTH_TEST_REDIS_URL")
	if redisURL == "" {
		t.Skip("set PANEL_AUTH_TEST_REDIS_URL to an isolated Redis test database")
	}
	store, err := redisx.Open(context.Background(), redisURL, "panel-auth-test:"+rand.Text())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	hs := newHarness(t)
	hs.h.cfg.PanelAuth = store
	try := func(from string) int {
		r := httptest.NewRequest("POST", public+"/auth/password", strings.NewReader(`{"telegram_id":"100","password":"wrong"}`))
		r.RemoteAddr = "172.18.0.5:4000"
		r.Header.Set("Origin", public)
		r.Header.Set("X-Forwarded-For", from)
		w := httptest.NewRecorder()
		hs.h.ServeHTTP(w, r)
		return w.Code
	}
	for range 10 {
		if got := try("203.0.113.7"); got != http.StatusUnauthorized {
			t.Fatalf("a wrong password answered %d", got)
		}
	}
	if got := try("203.0.113.7"); got != http.StatusTooManyRequests {
		t.Fatalf("the 11th guess answered %d, want 429", got)
	}
	if got := try("203.0.113.8"); got != http.StatusUnauthorized {
		t.Fatalf("another address answered %d: it was locked out too", got)
	}
}

func mustDecodeLink(t *testing.T, token string) []byte {
	t.Helper()
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}
