// edged is the platform's public HTTPS edge: it proxies each request for an
// instance's default subdomain or a customer's own domain to the instance's
// public port (DESIGN.md). TLS is terminated by edged itself (TLS_MODE=direct,
// the dev stack) or by edge servers that reach edged only through a tunnel it
// dials (TLS_MODE=tunnel). Either way a certificate needs creator's yes, and a
// panel is never served.
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	servicev1 "github.com/mrjvadi/platform-contracts/service/v1"
	"github.com/mrjvadi/platform-sdk-go/natsx"

	"github.com/mrjvadi/edge/internal/lookup"
	"github.com/mrjvadi/edge/internal/outproxy"
)

var version = "dev"

func main() {
	if len(os.Args) > 1 {
		os.Exit(command(os.Args[1:]))
	}
	cfg, err := loadConfig()
	level := slog.LevelInfo
	if err == nil {
		level = cfg.LogLevel
	}
	log := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: level}))
	if err != nil {
		log.Error("edged stopped", "err", err)
		os.Exit(1)
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, cfg, log, nil); err != nil {
		log.Error("edged stopped", "err", err)
		os.Exit(1)
	}
}

// run is everything main does after the environment is read, so a test can
// start the real wiring against a real broker. lk, when non-nil, replaces the
// NATS lookup (unit tests).
func run(parent context.Context, cfg config, log *slog.Logger, lk lookup.Lookup) error {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()

	if cfg.Secret == "" {
		log.Error("SERVICE_HMAC_SECRET is not set: every certificate and route question is denied")
	}

	var conn *natsx.Conn
	var creator *lookup.NATS
	if lk == nil {
		var err error
		conn, err = natsx.Connect(cfg.NATSURL, "edged/"+version, log, natsx.WithEnvAuth())
		if err != nil {
			return err
		}
		defer conn.Close()
		creator = &lookup.NATS{Conn: conn, ServiceID: cfg.ServiceID, Secret: cfg.Secret}
		lk = lookup.NewCached(creator, lookup.TTLs{})
	}
	var nc interface{ IsConnected() bool }
	if conn != nil {
		nc = conn
	} else {
		nc = alwaysUp{}
	}

	identity := servicev1.Identity{Name: "edge", Version: version, Instance: cfg.Instance}
	if err := identity.Validate(); err != nil {
		return err
	}
	var public []listener
	var err error
	certDir := ""
	var edges *fleet
	if cfg.TLSMode == tlsTunnel {
		var stop func()
		if edges, stop, err = startFleet(ctx, cancel, cfg, log, lk, creator); err != nil {
			return err
		}
		defer stop()
	} else {
		certDir = cfg.CertDir
		if public, err = directListeners(ctx, cfg, log, lk); err != nil {
			return err
		}
	}
	if cfg.OutgoingAddr != "" {
		public = append(public, listener{name: "outgoing", addr: cfg.OutgoingAddr, srv: &http.Server{
			Handler: outproxy.New([]byte(cfg.OutgoingKey), edges, cfg.OutgoingHere, log), ReadHeaderTimeout: 10 * time.Second}})
	}
	health := listener{name: "health", addr: cfg.HealthAddr, refuse: cfg.RestrictedSubnet,
		srv: &http.Server{Handler: newHealth(identity, nc, certDir, edges), ReadHeaderTimeout: 5 * time.Second}}
	return serve(ctx, cancel, log, cfg, append([]listener{health}, public...))
}

// startFleet serves the edges creator lists until ctx ends; stop waits for
// that and closes the tunnels.
func startFleet(ctx context.Context, cancel context.CancelFunc, cfg config, log *slog.Logger,
	lk lookup.Lookup, creator *lookup.NATS) (*fleet, func(), error) {
	if creator == nil {
		return nil, nil, errors.New("tunnel mode asks creator for its edges: no broker")
	}
	edges, err := tunnelFleet(cfg, log, lk, creator)
	if err != nil {
		return nil, nil, err
	}
	if err := creator.Watch(edges.changed); err != nil {
		return nil, nil, err
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		edges.run(ctx)
	}()
	return edges, func() {
		cancel()
		<-done
		edges.close()
	}, nil
}

type alwaysUp struct{}

func (alwaysUp) IsConnected() bool { return true }
