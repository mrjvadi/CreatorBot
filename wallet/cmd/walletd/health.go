package main

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	servicev1 "github.com/mrjvadi/platform-contracts/service/v1"

	"github.com/mrjvadi/wallet/internal/store"
)

// health serves the probes.
//
// Readiness and liveness are separate endpoints because they answer different
// questions, and conflating them is how a brief database blip turns into a
// restart loop. Liveness asks "is this process working?" — if it is, restarting
// it fixes nothing. Readiness asks "should traffic come here?" — and a wallet
// that cannot reach its ledger should be taken out of rotation without being
// killed, because the database coming back is all it needs.
type health struct {
	identity servicev1.Identity
	store    *store.Store
	nats     interface{ IsConnected() bool }
	started  time.Time
	mux      *http.ServeMux
}

func newHealth(identity servicev1.Identity, st *store.Store, nc interface{ IsConnected() bool }) *health {
	h := &health{
		identity: identity,
		store:    st,
		nats:     nc,
		started:  time.Now(),
		mux:      http.NewServeMux(),
	}
	h.mux.HandleFunc("GET /healthz", h.live)
	h.mux.HandleFunc("GET /readyz", h.ready)
	return h
}

func (h *health) ServeHTTP(w http.ResponseWriter, r *http.Request) { h.mux.ServeHTTP(w, r) }

// live answers only whether the process is running. It touches nothing, so it
// cannot fail because a dependency is slow.
func (h *health) live(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, servicev1.HealthReply{
		Service:   h.identity,
		Status:    servicev1.StatusOK,
		CheckedAt: time.Now().UTC(),
		Uptime:    time.Since(h.started),
	})
}

// ready checks the dependencies and lets servicev1.Derive decide the verdict,
// so the rule — down if a critical dependency is impaired, degraded otherwise —
// is stated once in the contract rather than re-implemented per service.
func (h *health) ready(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()

	deps := map[string]servicev1.DependencyHealth{
		"postgres": h.checkPostgres(ctx),
		"nats":     h.checkNATS(),
	}
	status := servicev1.Derive(deps)

	code := http.StatusOK
	if status == servicev1.StatusDown {
		code = http.StatusServiceUnavailable
	}
	writeJSON(w, code, servicev1.HealthReply{
		Service:      h.identity,
		Status:       status,
		CheckedAt:    time.Now().UTC(),
		Uptime:       time.Since(h.started),
		Dependencies: deps,
	})
}

// checkPostgres does a real read rather than a ping.
//
// Audit walks the ledger and reports any account whose balance disagrees with
// its entries. It proves the connection works, and it answers a question worth
// asking constantly: has anything drifted? A wallet whose projection has
// drifted is serving wrong balances, which is worse than being unreachable, so
// it takes itself out of rotation.
func (h *health) checkPostgres(ctx context.Context) servicev1.DependencyHealth {
	start := time.Now()
	drift, err := h.store.Audit(ctx)
	latency := time.Since(start).Milliseconds()

	switch {
	case err != nil:
		return servicev1.DependencyHealth{
			Status: servicev1.StatusDown, Critical: true, LatencyMS: latency,
			Message: "ledger unreachable",
		}
	case len(drift) > 0:
		return servicev1.DependencyHealth{
			Status: servicev1.StatusDown, Critical: true, LatencyMS: latency,
			Message: "balances have drifted from the entries",
		}
	default:
		return servicev1.DependencyHealth{
			Status: servicev1.StatusOK, Critical: true, LatencyMS: latency,
		}
	}
}

// checkNATS reports the transport.
//
// Critical, because a wallet nobody can reach is not serving anyone, even
// though its data is fine.
func (h *health) checkNATS() servicev1.DependencyHealth {
	if h.nats == nil || !h.nats.IsConnected() {
		return servicev1.DependencyHealth{
			Status: servicev1.StatusDown, Critical: true, Message: "not connected",
		}
	}
	return servicev1.DependencyHealth{Status: servicev1.StatusOK, Critical: true}
}

func writeJSON(w http.ResponseWriter, code int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(payload)
}
