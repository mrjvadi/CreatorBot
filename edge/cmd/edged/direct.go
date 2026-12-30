package main

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"

	"github.com/mrjvadi/edge/internal/edgetls"
	"github.com/mrjvadi/edge/internal/lookup"
	"github.com/mrjvadi/edge/internal/proxy"
)

// directListeners is edged terminating TLS itself: :443 with certificates
// asked for on demand, and :80 for ACME challenges and the redirect.
func directListeners(ctx context.Context, cfg config, log *slog.Logger, lk lookup.Lookup) ([]listener, error) {
	tlsEdge, err := edgetls.New(edgetls.Options{
		CertDir: cfg.CertDir, Mode: cfg.ACMEMode, Email: cfg.ACMEEmail, CA: cfg.ACMECA,
		BotsDomain: cfg.BotsDomain, CFToken: cfg.CFToken, Lookup: lk, Log: log,
	})
	if err != nil {
		return nil, err
	}
	if err := tlsEdge.ManageWildcard(ctx); err != nil {
		return nil, fmt.Errorf("wildcard certificate: %w", err)
	}
	httpsSrv := publicServer(proxy.New(lk, log, cfg.MaxBody, nil))
	httpsSrv.TLSConfig = tlsEdge.TLSConfig()
	httpSrv := publicServer(tlsEdge.HTTPHandler(http.HandlerFunc(proxy.RedirectToHTTPS)))
	return []listener{
		{name: "http", addr: cfg.HTTPAddr, srv: httpSrv},
		{name: "https", addr: cfg.HTTPSAddr, srv: httpsSrv, tls: true},
	}, nil
}
