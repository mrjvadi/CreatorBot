package run

import (
	"context"
	"encoding/json"
	"net/http"
	"sync/atomic"
	"time"

	productv1 "github.com/mrjvadi/platform-contracts/product/v1"
)

// Health serves /healthz in the four states agentmanager understands:
// starting (before Ready), ok (the ping passes), down (it fails) and
// stopping (after Stopping). It answers from the first moment the process
// runs, before the rest of the wiring is done.
type Health struct {
	stopped atomic.Bool
	ping    atomic.Pointer[func(context.Context) error]
	users   UserCount
}

// Users names where this instance's user count comes from; it is then carried
// as "users" while the product is ok (see UserCount).
func (h *Health) Users(count func(context.Context) (int, error)) { h.users.Set(count) }

// Ready switches from starting to serving; ping is asked on every request.
func (h *Health) Ready(ping func(context.Context) error) { h.ping.Store(&ping) }

// Stopping marks the process as shutting down.
func (h *Health) Stopping() { h.stopped.Store(true) }

func (h *Health) state(ctx context.Context) (string, int) {
	if h.stopped.Load() {
		return "stopping", http.StatusServiceUnavailable
	}
	ping := h.ping.Load()
	if ping == nil {
		return "starting", http.StatusServiceUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if err := (*ping)(ctx); err != nil {
		return "down", http.StatusServiceUnavailable
	}
	return "ok", http.StatusOK
}

// ServeHTTP answers HealthPath and nothing else.
func (h *Health) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != productv1.HealthPath {
		http.NotFound(w, r)
		return
	}
	status, code := h.state(r.Context())
	var users *int
	if status == "ok" {
		users = h.users.Value(r.Context())
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(struct {
		Status string `json:"status"`
		Users  *int   `json:"users,omitempty"`
	}{status, users})
}
