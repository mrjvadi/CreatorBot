package main

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/caddyserver/certmagic"

	"github.com/mrjvadi/edge/internal/certstore"
	"github.com/mrjvadi/edge/internal/edgetls"
	"github.com/mrjvadi/edge/internal/lookup"
	"github.com/mrjvadi/edge/internal/proxy"
	"github.com/mrjvadi/edge/internal/tunnel"
)

// keyPath is edged's tunnel key. It sits beside the certificate store, never
// inside it: the edges can read the store.
func keyPath(certDir string) string { return filepath.Join(certDir, "tunnel.key") }

func storePath(certDir string) string { return filepath.Join(certDir, "store") }

// command runs `edged pubkey`: the key an edge is started with.
func command(args []string) int {
	dir := strings.TrimSpace(os.Getenv("CERT_DIR"))
	if args[0] != "pubkey" || dir == "" {
		fmt.Fprintln(os.Stderr, "usage: CERT_DIR=<dir> edged pubkey")
		return 2
	}
	key, err := tunnel.LoadOrCreateKey(keyPath(dir))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	fmt.Println(key.Public())
	return 0
}

// tunnelFleet is what serves the edges: it dials each one creator lists and,
// inside the tunnel, serves subscriptions on one port and the edge's questions
// (its settings, may this name have a certificate, the shared certificate
// store) on another. Nothing is opened on a network of this machine.
func tunnelFleet(cfg config, log *slog.Logger, lk lookup.Lookup, reg registry) (*fleet, error) {
	key, err := tunnel.LoadOrCreateKey(keyPath(cfg.CertDir))
	if err != nil {
		return nil, err
	}
	log.Info("tunnel public key, shown to the operator by the panel", "public_key", key.Public())

	sub := proxy.New(lk, log, cfg.MaxBody, nil)
	// The only peer is the edge at the other end of the tunnel.
	sub.TrustedProxies = []netip.Prefix{netip.PrefixFrom(tunnel.EdgeAddr, tunnel.EdgeAddr.BitLen())}
	sub.CustomerOnly = true
	store := certstore.NewServer(&certmagic.FileStorage{Path: storePath(cfg.CertDir)},
		filepath.Join(cfg.CertDir, "history"), log)
	f := newFleet(key, cfg, reg, sub, log)
	f.certs = &expiry{dir: filepath.Join(storePath(cfg.CertDir), "certificates"), allowed: lk.Allow, now: time.Now}
	f.control = func(edge string) http.Handler { return controlHandler(f.domain, log, lk, store.For(edge)) }
	return f, nil
}

// controlHandler is what an edge may ask. It is never on the subscription port.
func controlHandler(botsDomain func() string, log *slog.Logger, lk lookup.Lookup, store http.Handler) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("GET /ask", askHandler{lookup: lk, botsDomain: botsDomain, log: log})
	mux.HandleFunc("GET /config", func(w http.ResponseWriter, _ *http.Request) {
		// "pay" tells an edge this server takes the payment routes, so a call
		// may be kept when the bot does not answer.
		writeJSON(w, http.StatusOK, map[string]string{"bots_domain": botsDomain(), "pay": "1"})
	})
	mux.Handle("/storage/", store)
	return mux
}

// askHandler says whether a name may have a certificate: 200 only on creator's
// explicit yes, anything else (refusals, errors, timeouts) is not 2xx.
type askHandler struct {
	lookup     lookup.Lookup
	botsDomain func() string
	log        *slog.Logger
}

func (a askHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	host := proxy.NormalizeHost(r.URL.Query().Get("domain"))
	if !a.askable(host) {
		http.Error(w, "not allowed", http.StatusForbidden)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), edgetls.DecisionTimeout)
	defer cancel()
	ok, err := a.lookup.Allow(ctx, host)
	switch {
	case err != nil:
		a.log.Warn("certificate denied: creator could not be asked", "host", host, "err", err)
		http.Error(w, "cannot decide", http.StatusServiceUnavailable)
	case !ok:
		a.log.Debug("certificate denied", "host", host)
		http.Error(w, "not allowed", http.StatusForbidden)
	default:
		w.WriteHeader(http.StatusOK)
	}
}

// askable refuses, without asking creator, names no instance can have: no
// name, an address, a wildcard, or two levels under the bots domain.
func (a askHandler) askable(host string) bool {
	if host == "" || !strings.Contains(host, ".") || strings.ContainsAny(host, "*:/ ") || net.ParseIP(host) != nil {
		return false
	}
	base := ""
	if a.botsDomain != nil {
		base = a.botsDomain()
	}
	if label, under := strings.CutSuffix(host, "."+base); base != "" && under {
		return !strings.Contains(label, ".")
	}
	return host != base
}
