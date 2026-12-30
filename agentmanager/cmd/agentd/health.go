package main

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	servicev1 "github.com/mrjvadi/platform-contracts/service/v1"

	"github.com/mrjvadi/agentmanager/internal/runtime"
)

// health serves /healthz (is the process working) and /readyz (should
// traffic come here). Ready needs NATS and an engine that answers a cheap
// call: an agent that cannot reach Docker can accept a command and do nothing
// with it.
type health struct {
	identity servicev1.Identity
	engine   runtime.Runtime
	nats     interface{ IsConnected() bool }
	started  time.Time
	mux      *http.ServeMux
}

func newHealth(identity servicev1.Identity, engine runtime.Runtime, nc interface{ IsConnected() bool }) *health {
	h := &health{identity: identity, engine: engine, nats: nc, started: time.Now(), mux: http.NewServeMux()}
	h.mux.HandleFunc("GET /healthz", h.live)
	h.mux.HandleFunc("GET /readyz", h.ready)
	return h
}

func (h *health) ServeHTTP(w http.ResponseWriter, r *http.Request) { h.mux.ServeHTTP(w, r) }

func (h *health) live(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, servicev1.HealthReply{
		Service: h.identity, Status: servicev1.StatusOK, CheckedAt: time.Now().UTC(), Uptime: time.Since(h.started),
	})
}

func (h *health) ready(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	deps := map[string]servicev1.DependencyHealth{
		"nats":   h.checkNATS(),
		"docker": h.checkEngine(ctx),
	}
	status := servicev1.Derive(deps)
	code := http.StatusOK
	if status == servicev1.StatusDown {
		code = http.StatusServiceUnavailable
	}
	writeJSON(w, code, servicev1.HealthReply{
		Service: h.identity, Status: status, CheckedAt: time.Now().UTC(), Uptime: time.Since(h.started), Dependencies: deps,
	})
}

func (h *health) checkEngine(ctx context.Context) servicev1.DependencyHealth {
	start := time.Now()
	_, err := h.engine.Images(ctx)
	latency := time.Since(start).Milliseconds()
	if err != nil {
		return servicev1.DependencyHealth{Status: servicev1.StatusDown, Critical: true, LatencyMS: latency, Message: "unreachable"}
	}
	return servicev1.DependencyHealth{Status: servicev1.StatusOK, Critical: true, LatencyMS: latency}
}

func (h *health) checkNATS() servicev1.DependencyHealth {
	if h.nats == nil || !h.nats.IsConnected() {
		return servicev1.DependencyHealth{Status: servicev1.StatusDown, Critical: true, Message: "not connected"}
	}
	return servicev1.DependencyHealth{Status: servicev1.StatusOK, Critical: true}
}

func writeJSON(w http.ResponseWriter, code int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(payload)
}
