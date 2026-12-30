package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"time"

	servicev1 "github.com/mrjvadi/platform-contracts/service/v1"
)

// health serves /healthz (the process works) and /readyz (NATS connected and,
// when edged keeps certificates itself, their storage writable). Each edge is
// listed too, but a silent one does not make edged unready. Internal
// address only.
type health struct {
	identity servicev1.Identity
	nats     interface{ IsConnected() bool }
	certDir  string
	edges    *fleet // nil when edged terminates TLS itself
	started  time.Time
	mux      *http.ServeMux
}

func newHealth(identity servicev1.Identity, nc interface{ IsConnected() bool }, certDir string, edges *fleet) *health {
	h := &health{identity: identity, nats: nc, certDir: certDir, edges: edges, started: time.Now(), mux: http.NewServeMux()}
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

func (h *health) ready(w http.ResponseWriter, _ *http.Request) {
	deps := map[string]servicev1.DependencyHealth{"nats": {Status: servicev1.StatusOK, Critical: true}}
	if h.nats == nil || !h.nats.IsConnected() {
		deps["nats"] = servicev1.DependencyHealth{Status: servicev1.StatusDown, Critical: true, Message: "not connected"}
	}
	if h.certDir != "" {
		deps["certs"] = certStorage(h.certDir)
	}
	if h.edges != nil {
		all, heard := h.edges.alive()
		dep := servicev1.DependencyHealth{Status: servicev1.StatusOK, Message: fmt.Sprintf("%d of %d heard", heard, all)}
		if heard < all {
			dep.Status = servicev1.StatusDown
		}
		deps["edges"] = dep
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

func certStorage(dir string) servicev1.DependencyHealth {
	if err := writable(dir); err != nil {
		return servicev1.DependencyHealth{Status: servicev1.StatusDown, Critical: true, Message: "CERT_DIR is not writable"}
	}
	return servicev1.DependencyHealth{Status: servicev1.StatusOK, Critical: true}
}

func writable(dir string) error {
	f, err := os.CreateTemp(dir, ".ready-*")
	if err != nil {
		return err
	}
	name := f.Name()
	_ = f.Close()
	return os.Remove(filepath.Clean(name))
}

func writeJSON(w http.ResponseWriter, code int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(payload)
}
