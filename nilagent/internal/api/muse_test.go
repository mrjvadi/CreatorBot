package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/mrjvadi/nilagent/internal/settings"
)

func TestMuseTokenIsIndependentAndClosedWithoutAValidKey(t *testing.T) {
	token := strings.Repeat("a1", 32)
	for _, key := range []string{"", "short", strings.Repeat("a", 63), strings.Repeat("z", 64), token} {
		a := &API{MuseToken: key}
		nextCalls := 0
		h := a.MuseHandler(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { nextCalls++; w.WriteHeader(418) }))
		for _, header := range []string{"", "Bearer wrong", "Bearer " + token[:60], "Basic " + token} {
			r := httptest.NewRequest("GET", "/muse/v1/status?token="+token, nil)
			r.Header.Set("Authorization", header)
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != http.StatusUnauthorized || w.Header().Get("Cache-Control") != "no-store" || nextCalls != 0 {
				t.Fatalf("key length %d: status %d; next calls %d", len(key), w.Code, nextCalls)
			}
		}
		if key != token {
			r := httptest.NewRequest("GET", "/muse/v1/status", nil)
			r.Header.Set("Authorization", "Bearer "+key)
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != http.StatusUnauthorized {
				t.Fatal("invalid configured key enabled endpoint")
			}
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", "/api/status", nil))
		if w.Code != 418 || nextCalls != 1 {
			t.Fatal("other routes did not retain their own gate")
		}
	}
}

func TestMuseStatusContainsOnlyAggregateDataAndCannotMutate(t *testing.T) {
	w := newWorld(t)
	w.api.MuseToken = strings.Repeat("b2", 32)
	w.api.Quota = outage{time.Date(2026, 12, 25, 8, 0, 0, 0, time.UTC)}
	w.api.Settings = func(context.Context) (settings.Settings, error) {
		s := settings.Default("SECRET-MODEL")
		s.Persona.Rules, s.Persona.ReviewGuide = "SECRET-RULES", "SECRET-REVIEW"
		s.Access.FiveHourLimit, s.Limits.DailyLearning = 12, 5
		return s, nil
	}
	if ok, err := w.store.SpendLesson(context.Background(), "2026-12-25", 5); err != nil || !ok {
		t.Fatal(ok, err)
	}
	h := w.api.MuseHandler(w.api.Handler())
	do := func(method, path string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, nil)
		r.Header.Set("Authorization", "Bearer "+w.api.MuseToken)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		return rec
	}
	got := do("GET", "/muse/v1/status")
	if got.Code != http.StatusOK || got.Header().Get("Cache-Control") != "no-store" {
		t.Fatal(got.Code, got.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(got.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	learning := out["learning"].(map[string]any)
	if out["model_limited"] != true || learning["reviewer_active"] != true || learning["calls_today"] != float64(1) || learning["remaining"] != float64(4) || out["quota"].(map[string]any)["five_hour_per_person"] != float64(12) {
		t.Fatal(out)
	}
	for _, forbidden := range []string{"SECRET", "NilAgent", "telegram_id", "username", "review_guide", "Authorization", w.api.MuseToken} {
		if strings.Contains(got.Body.String(), forbidden) {
			t.Fatalf("response exposed %q", forbidden)
		}
	}
	for _, method := range []string{"POST", "PUT", "DELETE", "HEAD"} {
		r := do(method, "/muse/v1/status")
		if r.Code != http.StatusMethodNotAllowed || r.Header().Get("Cache-Control") != "no-store" {
			t.Fatal(method, r.Code)
		}
	}
	for _, path := range []string{"/api/status", "/api/settings", "/muse/v1/status/people"} {
		if r := do("GET", path); r.Code == http.StatusOK {
			t.Fatal("muse bearer bypassed panel gate", path)
		}
	}
}
