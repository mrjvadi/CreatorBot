package api

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"net/http"
	"strings"
	"time"

	"github.com/mrjvadi/products/kit/panelapi"
)

// MuseHandler isolates the read-only status route from editor routes.
// Use an independently generated 32-byte random token encoded as 64 hex digits.
func (a *API) MuseHandler(next http.Handler) http.Handler {
	key, err := hex.DecodeString(a.MuseToken)
	enabled := err == nil && len(key) == 32 && len(a.MuseToken) == 64
	want := sha256.Sum256([]byte("Bearer " + a.MuseToken))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/muse/v1/workspace" || r.URL.Path == "/muse/v1/policy" || r.URL.Path == "/muse/v1/chat" {
			a.museEditor(w, r)
			return
		}
		if r.URL.Path != "/muse/v1/status" {
			next.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		got := sha256.Sum256([]byte(r.Header.Get("Authorization")))
		if !enabled || len(r.Header.Values("Authorization")) != 1 || subtle.ConstantTimeCompare(want[:], got[:]) != 1 {
			panelapi.Fail(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", http.MethodGet)
			panelapi.Fail(w, http.StatusMethodNotAllowed, "method_not_allowed")
			return
		}
		a.museStatus(w, r)
	})
}

func (a *API) museStatus(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	set, err := a.Settings(ctx)
	if err != nil {
		a.fail(w, "muse settings", err)
		return
	}
	now := a.Now()
	today, _, err := a.Store.Stats(ctx, now, a.Zone.String())
	if err != nil {
		a.fail(w, "muse stats", err)
		return
	}
	counts, err := a.Store.Counts(ctx, now.In(a.Zone).Format("2006-01-02"))
	if err != nil {
		a.fail(w, "muse counts", err)
		return
	}
	var limited *time.Time
	if a.Quota != nil {
		if since := a.Quota.Since(); !since.IsZero() {
			limited = &since
		}
	}
	// Explicit allowlist: no names, IDs, messages, rules, keys or provider errors.
	learningActive := set.Active && set.Features.LearnedAnswers && set.Limits.DailyLearning > 0
	panelapi.Reply(w, http.StatusOK, map[string]any{
		"service": "nilagent", "active": set.Active, "checked_at": now,
		"model_limited": limited != nil, "model_limited_since": limited,
		"today":  todayView{today.People, today.Answers, today.Failed, today.AvgMs},
		"memory": counts,
		"quota":  map[string]int{"daily_per_person": set.Access.DailyLimit, "five_hour_per_person": set.Access.FiveHourLimit, "daily_groups": set.Groups.DailyLimit},
		"learning": map[string]any{"active": learningActive, "profile_active": set.Active && set.Features.LearnProfile,
			"reviewer_active": learningActive && strings.TrimSpace(set.Persona.ReviewGuide) != "", "daily_budget": set.Limits.DailyLearning,
			"calls_today": counts.Calls, "remaining": max(int64(set.Limits.DailyLearning)-counts.Calls, 0)},
	})
}
