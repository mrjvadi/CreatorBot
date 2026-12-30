package main

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	servicev1 "github.com/mrjvadi/platform-contracts/service/v1"
)

// health serves /healthz (the process works) and /readyz (NATS and the
// database answer).
type health struct {
	identity servicev1.Identity
	nats     interface{ IsConnected() bool }
	db       interface{ Ping(context.Context) error }
	started  time.Time
	mux      *http.ServeMux
}

func newHealth(id servicev1.Identity, nc interface{ IsConnected() bool }, db interface{ Ping(context.Context) error }) *health {
	h := &health{identity: id, nats: nc, db: db, started: time.Now(), mux: http.NewServeMux()}
	h.mux.HandleFunc("GET /healthz", h.live)
	h.mux.HandleFunc("GET /readyz", h.ready)
	return h
}

func (h *health) ServeHTTP(w http.ResponseWriter, r *http.Request) { h.mux.ServeHTTP(w, r) }

func (h *health) live(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, servicev1.HealthReply{Service: h.identity, Status: servicev1.StatusOK,
		CheckedAt: time.Now().UTC(), Uptime: time.Since(h.started)})
}

func (h *health) ready(w http.ResponseWriter, r *http.Request) {
	deps := map[string]servicev1.DependencyHealth{
		"nats":     {Status: servicev1.StatusOK, Critical: true},
		"database": {Status: servicev1.StatusOK, Critical: true},
	}
	if !h.nats.IsConnected() {
		deps["nats"] = servicev1.DependencyHealth{Status: servicev1.StatusDown, Critical: true, Message: "not connected"}
	}
	if err := h.db.Ping(r.Context()); err != nil {
		deps["database"] = servicev1.DependencyHealth{Status: servicev1.StatusDown, Critical: true, Message: "does not answer"}
	}
	status := servicev1.Derive(deps)
	code := http.StatusOK
	if status == servicev1.StatusDown {
		code = http.StatusServiceUnavailable
	}
	writeJSON(w, code, servicev1.HealthReply{Service: h.identity, Status: status, CheckedAt: time.Now().UTC(),
		Uptime: time.Since(h.started), Dependencies: deps})
}

func writeJSON(w http.ResponseWriter, code int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(payload)
}
