package panelapi

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	panelv1 "github.com/mrjvadi/platform-contracts/panel/v1"
)

func do(h http.Handler, method, path, body string, hdr map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestDecodeRefusesUnknownFieldsAndOversizeBodies(t *testing.T) {
	type in struct{ A int }
	for name, body := range map[string]string{
		"unknown field": `{"A":1,"B":2}`,
		"not json":      `nope`,
		"too big":       `{"A":1,"pad":"` + strings.Repeat("x", MaxBody) + `"}`,
	} {
		w := httptest.NewRecorder()
		var v in
		if Decode(w, httptest.NewRequest("POST", "/", strings.NewReader(body)), &v) || w.Code != 400 {
			t.Errorf("%s accepted (%d)", name, w.Code)
		}
	}
	var v in
	if !Decode(httptest.NewRecorder(), httptest.NewRequest("POST", "/", strings.NewReader(`{"A":7}`)), &v) || v.A != 7 {
		t.Fatal("a good body was refused")
	}
}

func TestPathIDAndPositiveInt(t *testing.T) {
	for in, ok := range map[string]bool{"5": true, "0": false, "-1": true, "x": false, "": false} {
		r := httptest.NewRequest("GET", "/", nil)
		r.SetPathValue("id", in)
		if _, got := PathID(httptest.NewRecorder(), r); got != ok {
			t.Errorf("PathID(%q) = %v", in, got)
		}
	}
	for in, ok := range map[string]bool{"5": true, "\t5": true, "0": false, "-2": false, "a": false} {
		if _, got := PositiveInt(in); got != ok {
			t.Errorf("PositiveInt(%q) = %v", in, got)
		}
	}
}

func TestRequireAnswers403OnlyWhenNotAllowed(t *testing.T) {
	w := httptest.NewRecorder()
	if Require(w, false) || w.Code != 403 {
		t.Fatal(w.Code)
	}
	w = httptest.NewRecorder()
	if !Require(w, true) || w.Code != 200 {
		t.Fatal(w.Code)
	}
}

type who struct{ ID int64 }

func gateFor(pub ed25519.PublicKey, resolve func(context.Context, int64) (who, error)) Gate[who] {
	return Gate[who]{Key: pub, Instance: "i1", Resolve: resolve, Next: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		Reply(w, 200, From[who](r))
	})}
}

func TestTheGateRefusesWithoutAValidIdentity(t *testing.T) {
	pub, _, _ := ed25519.GenerateKey(nil)
	g := gateFor(pub, func(context.Context, int64) (who, error) { return who{1}, nil })
	if rec := do(g, "GET", "/x", "", nil); rec.Code != 403 {
		t.Fatalf("no identity: %d", rec.Code)
	}
	if rec := do(g, "GET", "/x", "", map[string]string{panelv1.HeaderIdentity: "garbage"}); rec.Code != 403 {
		t.Fatalf("garbage identity: %d", rec.Code)
	}
	g.Key = nil
	if rec := do(g, "GET", "/x", "", nil); rec.Code != 403 {
		t.Fatalf("no key: %d", rec.Code)
	}
}

func TestAStatusFailureNeverLeaksItsErrorText(t *testing.T) {
	h := StatusHandler(nil, []Dependency{
		{"up", func(context.Context) error { return nil }},
		{"down", func(context.Context) error { return errors.New("password=hunter2") }},
	})
	rec := do(h, "GET", "/", "", nil)
	body := rec.Body.String()
	if strings.Contains(body, "hunter2") || !strings.Contains(body, `"name":"down","ok":false,"error":"unavailable"`) || !strings.Contains(body, `"name":"up","ok":true`) {
		t.Fatal(body)
	}
}

func TestMountServesTheAppAndAJSON404ForUnknownApiPaths(t *testing.T) {
	dist := fstest.MapFS{"dist/index.html": {Data: []byte("<html>app</html>")}}
	m, err := Mount(dist, "dist", func(m *http.ServeMux) {
		m.HandleFunc("GET /api/ping", func(w http.ResponseWriter, _ *http.Request) { Reply(w, 200, "pong") })
	})
	if err != nil {
		t.Fatal(err)
	}
	if rec := do(m, "GET", "/api/ping", "", nil); rec.Code != 200 {
		t.Fatal(rec.Code)
	}
	if rec := do(m, "GET", "/api/nope", "", nil); rec.Code != 404 || !strings.Contains(rec.Body.String(), "no such endpoint") {
		t.Fatal(rec.Code, rec.Body.String())
	}
	if rec := do(m, "GET", "/", "", nil); rec.Code != 200 || !strings.Contains(rec.Body.String(), "app") {
		t.Fatal(rec.Code, rec.Body.String())
	}
}

func signed(t *testing.T, priv ed25519.PrivateKey, instance string, user int64, now time.Time) map[string]string {
	t.Helper()
	tok, err := panelv1.Sign(priv, panelv1.Identity{Instance: instance, TelegramID: user, IssuedAt: now, ExpiresAt: now.Add(time.Minute)})
	if err != nil {
		t.Fatal(err)
	}
	return map[string]string{panelv1.HeaderIdentity: tok}
}

func TestTheGateLetsAnAdminOfThisInstanceThroughAndNoOneElse(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(nil)
	now := time.Now()
	admins := map[int64]bool{42: true}
	g := gateFor(pub, func(_ context.Context, id int64) (who, error) {
		if !admins[id] {
			return who{}, errors.New("not an admin")
		}
		return who{id}, nil
	})
	g.Now = func() time.Time { return now }
	if rec := do(g, "GET", "/x", "", signed(t, priv, "i1", 42, now)); rec.Code != 200 || !strings.Contains(rec.Body.String(), "42") {
		t.Fatalf("admin: %d %s", rec.Code, rec.Body.String())
	}
	if rec := do(g, "GET", "/x", "", signed(t, priv, "i1", 7, now)); rec.Code != 403 {
		t.Fatalf("non-admin: %d", rec.Code)
	}
	if rec := do(g, "GET", "/x", "", signed(t, priv, "other", 42, now)); rec.Code != 403 {
		t.Fatalf("another instance's token: %d", rec.Code)
	}
}

func TestANilListIsSentAsAnEmptyList(t *testing.T) {
	var none []string
	b, _ := json.Marshal(map[string]any{"a": List(none), "b": List([]int{1})})
	if string(b) != `{"a":[],"b":[1]}` {
		t.Fatal(string(b))
	}
}
