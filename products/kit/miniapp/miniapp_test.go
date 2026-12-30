package miniapp_test

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/mrjvadi/products/kit/miniapp"
	"github.com/mrjvadi/products/kit/ratelimit"
)

const token = "12345:test-token"

var now = time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)

// sign builds launch data the way Telegram does.
func sign(botToken string, fields map[string]string) string {
	lines := []string{}
	v := url.Values{}
	for k, val := range fields {
		lines = append(lines, k+"="+val)
		v.Set(k, val)
	}
	slices.Sort(lines)
	h := func(key []byte, s string) []byte {
		m := hmac.New(sha256.New, key)
		m.Write([]byte(s))
		return m.Sum(nil)
	}
	v.Set("hash", hex.EncodeToString(h(h([]byte("WebAppData"), botToken), strings.Join(lines, "\n"))))
	return v.Encode()
}

func fields(at time.Time) map[string]string {
	return map[string]string{"auth_date": strconv.FormatInt(at.Unix(), 10), "query_id": "AAA",
		"signature": "sig", "user": `{"id":6123456789012,"first_name":"Sara","username":"sara"}`}
}

func TestOnlyWhatTelegramSignedLately(t *testing.T) {
	good := sign(token, fields(now.Add(-time.Minute)))
	u, err := miniapp.Verify(good, token, now)
	if err != nil || u.ID != 6123456789012 || u.Username != "sara" {
		t.Fatalf("%+v %v", u, err)
	}
	noUser := fields(now)
	delete(noUser, "user")
	bot := fields(now)
	bot["user"] = `{"id":5,"is_bot":true}`
	cases := map[string]string{
		"changed user":    strings.Replace(good, "Sara", "Sare", 1),
		"changed hash":    good[:len(good)-1] + "0",
		"no hash":         strings.Split(good, "&hash=")[0],
		"duplicated user": good + "&user=" + url.QueryEscape(`{"id":1}`),
		"duplicated date": good + "&auth_date=" + strconv.FormatInt(now.Unix(), 10),
		"duplicated hash": good + "&hash=00",
		"extra field":     good + "&start_param=x",
		"other bot":       sign("999:other", fields(now)),
		"no user":         sign(token, noUser),
		"a bot":           sign(token, bot),
		"semicolon":       good + ";a=b",
		"empty":           "",
		"huge":            good + "&x=" + strings.Repeat("a", 9000),
		"old":             sign(token, fields(now.Add(-time.Hour-time.Second))),
		"from the future": sign(token, fields(now.Add(2*time.Minute))),
	}
	for name, data := range cases {
		if _, err := miniapp.Verify(data, token, now); !errors.Is(err, miniapp.ErrLaunch) && !errors.Is(err, miniapp.ErrStale) {
			t.Errorf("%s accepted: %v", name, err)
		}
	}
	if _, err := miniapp.Verify(good, "", now); err == nil {
		t.Error("accepted without a token")
	}
}

func TestATokenIsOneUsersForTwoHours(t *testing.T) {
	clock := now
	s, err := miniapp.NewSessions(token, func() time.Time { return clock })
	if err != nil {
		t.Fatal(err)
	}
	other, _ := miniapp.NewSessions("999:other", func() time.Time { return clock })
	got, end := s.Issue(6123456789012)
	if user, err := s.User(got); err != nil || user != 6123456789012 || !end.Equal(now.Add(2*time.Hour)) {
		t.Fatal(user, end, err)
	}
	forged, _ := other.Issue(6123456789012)
	body, sig, _ := strings.Cut(got, ".")
	second, _ := s.Issue(1)
	otherBody, _, _ := strings.Cut(second, ".")
	for name, bad := range map[string]string{"other bot": forged, "swapped user": otherBody + "." + sig,
		"cut": body, "garbage": "a.b", "empty": ""} {
		if _, err := s.User(bad); !errors.Is(err, miniapp.ErrSession) {
			t.Errorf("%s accepted", name)
		}
	}
	clock = now.Add(2 * time.Hour)
	if _, err := s.User(got); !errors.Is(err, miniapp.ErrSession) {
		t.Error("an expired token works")
	}
}

func TestTheGuardRefusesAndLimits(t *testing.T) {
	s, _ := miniapp.NewSessions(token, nil)
	clock := func() time.Time { return now }
	g := miniapp.Guard{Sessions: s, Address: ratelimit.New(0.001, 4, 100, clock), User: ratelimit.New(0.001, 1, 100, clock),
		Refuse: func(w http.ResponseWriter, _ *http.Request, status int, code string) { http.Error(w, code, status) }}
	var seen int64
	h := g.Signed(func(_ http.ResponseWriter, _ *http.Request, u int64) { seen = u })
	call := func(auth string) int {
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		r.Header.Set("Authorization", auth)
		w := httptest.NewRecorder()
		h(w, r)
		return w.Code
	}
	good, _ := s.Issue(7)
	for auth, want := range map[string]int{"": 401, "Bearer nonsense": 401} {
		if got := call(auth); got != want {
			t.Errorf("%q: %d", auth, got)
		}
	}
	if call("Bearer "+good) != 200 || seen != 7 {
		t.Fatal("the signed user was not served")
	}
	if call("Bearer "+good) != 429 { // the user's own limit
		t.Error("no limit per user")
	}
	if call("") != 429 { // the address limit, before anybody is known
		t.Error("no limit per address")
	}
}

func TestStaticServesOnlyItsOwnFiles(t *testing.T) {
	files := fstest.MapFS{"index.html": {Data: []byte("<html>" + miniapp.BotMeta + "</html>")},
		"assets/app-1a.js": {Data: []byte("x")}, "open.js": {Data: []byte("y")}, "secret.env": {Data: []byte("z")}}
	h, err := miniapp.Static(files, "/app/", "my_bot")
	if err != nil {
		t.Fatal(err)
	}
	get := func(method, p string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(method, p, nil))
		return w
	}
	index := get("GET", "/app/")
	if index.Code != 200 || !strings.Contains(index.Body.String(), `content="my_bot"`) ||
		!strings.Contains(index.Header().Get("Content-Security-Policy"), "script-src 'self';") {
		t.Fatal(index.Code, index.Body.String(), index.Header())
	}
	js := get("GET", "/app/assets/app-1a.js")
	if js.Code != 200 || !strings.Contains(js.Header().Get("Cache-Control"), "immutable") {
		t.Fatal(js.Code, js.Header())
	}
	if get("GET", "/app/open.js").Code != 200 {
		t.Error("open.js not served")
	}
	for _, p := range []string{"/app/secret.env", "/app/assets/../secret.env", "/app/assets/.hidden.js", "/app/x", "/other"} {
		if get("GET", p).Code != 404 {
			t.Error(p, "served")
		}
	}
	if get("POST", "/app/").Code != 404 {
		t.Error("POST served")
	}
	if head := get("HEAD", "/app/"); head.Code != 200 || head.Body.Len() != 0 {
		t.Error("HEAD")
	}
}
