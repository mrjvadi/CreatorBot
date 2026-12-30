package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"time"

	"github.com/mrjvadi/platform-sdk-go/netguard"
)

// listener is one server edged runs; tls serves it with its TLSConfig.
type listener struct {
	name, addr string
	srv        *http.Server
	tls        bool
	// refuse is a subnet this listener takes no connections on.
	refuse string
	// ln is set when the listener already exists (inside a tunnel).
	ln net.Listener
}

// serve listens on everything, waits for the context or a failure, and shuts
// the servers down.
func serve(ctx context.Context, cancel context.CancelFunc, log *slog.Logger, cfg config, all []listener) error {
	fatal := make(chan error, len(all))
	for _, l := range all {
		ln := l.ln
		if ln == nil {
			var err error
			if ln, err = net.Listen("tcp", l.addr); err != nil {
				return fmt.Errorf("%s listen %s: %w", l.name, l.addr, err)
			}
		}
		ln, err := netguard.RefuseOn(ln, l.refuse)
		if err != nil {
			return fmt.Errorf("%s: %w", l.name, err)
		}
		go func() {
			var err error
			if l.tls {
				err = l.srv.ServeTLS(ln, "", "")
			} else {
				err = l.srv.Serve(ln)
			}
			if err != nil && !errors.Is(err, http.ErrServerClosed) {
				fatal <- fmt.Errorf("%s server: %w", l.name, err)
			}
		}()
	}
	log.Info("edged listening", "version", version, "instance", cfg.Instance, "tls_mode", cfg.TLSMode,
		"bots_domain", cfg.BotsDomain, "http", cfg.HTTPAddr, "health", cfg.HealthAddr)

	var runErr error
	select {
	case <-ctx.Done():
		log.Info("shutting down")
	case runErr = <-fatal:
	}
	cancel()
	shutdown, stop := context.WithTimeout(context.Background(), 15*time.Second)
	defer stop()
	for _, l := range all {
		_ = l.srv.Shutdown(shutdown)
	}
	return runErr
}

// publicServer is a server facing clients, with the limits every one has.
func publicServer(h http.Handler) *http.Server {
	return &http.Server{
		Handler:           h,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    32 << 10,
	}
}
