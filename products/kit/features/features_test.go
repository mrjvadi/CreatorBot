package features_test

import (
	"context"
	"errors"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/mrjvadi/products/kit/features"
)

type mem struct {
	mu   sync.Mutex
	rows map[string]string
	err  error
}

func (m *mem) Settings(context.Context) (map[string]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return maps.Clone(m.rows), m.err
}

func (m *mem) SetSetting(_ context.Context, k, v string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.err != nil {
		return m.err
	}
	if v == "" {
		delete(m.rows, k)
	} else {
		m.rows[k] = v
	}
	return nil
}

var cat = features.Catalogue{
	{Key: "lock", Group: "g", Fa: "f", HelpFa: "h", Default: true},
	{Key: "robot", Group: "g", Fa: "f", HelpFa: "h", Backing: features.Toggle("check.robot")},
	{Key: "ads", Group: "g", Fa: "f", HelpFa: "h", Default: true, Backing: features.Limit("check.ad_buttons", "feature.ads.kept")},
}

func setup(t *testing.T, rows map[string]string) (*features.Service, *mem) {
	t.Helper()
	m := &mem{rows: maps.Clone(rows)}
	if m.rows == nil {
		m.rows = map[string]string{}
	}
	s, err := features.New(cat, m, nil)
	if err != nil {
		t.Fatal(err)
	}
	return s, m
}

func change(t *testing.T, s *features.Service, key, value string) {
	t.Helper()
	if err := s.Change(t.Context(), key, value); err != nil {
		t.Fatal(err)
	}
}

func TestOnlyListedKeysAndThreeValuesAreStored(t *testing.T) {
	s, m := setup(t, nil)
	for _, c := range []struct {
		key, value string
		want       error
	}{{"nope", "1", features.ErrUnknownKey}, {"lock", "2", features.ErrBadValue}, {"lock", "yes", features.ErrBadValue}} {
		if err := s.Change(t.Context(), c.key, c.value); !errors.Is(err, c.want) {
			t.Errorf("%v: %v", c, err)
		}
	}
	if len(m.rows) != 0 {
		t.Fatal("a refused change wrote", m.rows)
	}
	change(t, s, "lock", "0")
	if m.rows["feature.lock"] != "0" || s.On(t.Context(), "lock") {
		t.Fatal(m.rows)
	}
	change(t, s, "lock", "")
	if len(m.rows) != 0 || !s.On(t.Context(), "lock") {
		t.Fatal("back to the default", m.rows)
	}
}

func TestAnOlderKeyIsTheOnlyKey(t *testing.T) {
	s, m := setup(t, map[string]string{"check.robot": "1"})
	if !s.On(t.Context(), "robot") {
		t.Fatal("the stored setting must be the feature")
	}
	change(t, s, "robot", "0")
	if m.rows["check.robot"] != "0" || len(m.rows) != 1 {
		t.Fatal(m.rows)
	}
}

func TestSwitchingALimitOffAndOnBringsTheNumberBack(t *testing.T) {
	for name, rows := range map[string]map[string]string{"owner's number": {"check.ad_buttons": "3"}, "default": {}} {
		s, m := setup(t, rows)
		change(t, s, "ads", "0")
		change(t, s, "ads", "0") // twice keeps the number
		if m.rows["check.ad_buttons"] != "0" || s.On(t.Context(), "ads") {
			t.Fatal(name, m.rows)
		}
		change(t, s, "ads", "1")
		if !maps.Equal(m.rows, rows) || !s.On(t.Context(), "ads") {
			t.Fatal(name, m.rows)
		}
	}
}

func TestAReadFailureKeepsTheLastKnownStateAndNeverOpensARestriction(t *testing.T) {
	s, m := setup(t, nil)
	m.err = errors.New("down")
	if !s.On(t.Context(), "lock") || s.On(t.Context(), "robot") {
		t.Fatal("before any read the defaults apply")
	}
	m.err = nil
	change(t, s, "lock", "0")
	change(t, s, "robot", "1")
	m.err = errors.New("down")
	if s.On(t.Context(), "lock") || !s.On(t.Context(), "robot") {
		t.Fatal("the last known state must survive a failed read")
	}
	if err := s.Change(t.Context(), "lock", "1"); err == nil {
		t.Fatal("a change that could not be stored must fail")
	}
}

func TestTheAPIListsAndChanges(t *testing.T) {
	s, _ := setup(t, nil)
	m := http.NewServeMux()
	var audited []string
	allow := true
	features.Routes(m, features.HTTP{Service: s, Allow: func(*http.Request) bool { return allow },
		Audit: func(_ *http.Request, k, v string) { audited = append(audited, k+"="+v) }})
	call := func(method, path, body string) (int, string) {
		w := httptest.NewRecorder()
		m.ServeHTTP(w, httptest.NewRequest(method, path, strings.NewReader(body)))
		return w.Code, w.Body.String()
	}
	if code, body := call("GET", "/api/features", ""); code != 200 || !strings.Contains(body, `"key":"lock"`) {
		t.Fatal(code, body)
	}
	if code, body := call("PUT", "/api/features/lock", `{"value":"0"}`); code != 200 || !strings.Contains(body, `"on":false`) {
		t.Fatal(code, body)
	}
	for path, want := range map[string]int{"/api/features/nope": 404, "/api/features/robot": 400} {
		if code, _ := call("PUT", path, `{"value":"x"}`); code != want {
			t.Error(path, code)
		}
	}
	allow = false
	for _, m := range []string{"GET /api/features", "PUT /api/features/lock"} {
		method, path, _ := strings.Cut(m, " ")
		if code, _ := call(method, path, `{"value":"1"}`); code != 403 {
			t.Error(m, code)
		}
	}
	if len(audited) != 1 || audited[0] != "lock=0" {
		t.Fatal(audited)
	}
}

func TestAChildIsOffWithItsParentAndKeepsItsValue(t *testing.T) {
	c := features.Catalogue{
		{Key: "a", Group: "g", Fa: "f", HelpFa: "h", Default: true},
		{Key: "b", Group: "g", Fa: "f", HelpFa: "h", Default: true, Parent: "a"},
		{Key: "c", Group: "g", Fa: "f", HelpFa: "h", Default: true, Parent: "b"},
	}
	if err := c.Check(); err != nil {
		t.Fatal(err)
	}
	s := c.Read(map[string]string{"feature.a": "0"})
	if s.On("b") || s.On("c") || !s.Own("b") || !s.Own("c") {
		t.Fatal("children follow the parent and keep their own value")
	}
	if (features.Catalogue{c[1], c[0]}).Check() == nil {
		t.Fatal("a parent must come first")
	}
}
