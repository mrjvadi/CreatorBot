// edgenode is the program on an edge server (SPEC-FLEET.md): it ends TLS for
// the bots' subscription addresses and passes the requests to the main server
// through a WireGuard tunnel the main server dials. It holds no platform
// secret, and nothing in its settings says where the main server is.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"

	"github.com/mrjvadi/edge/internal/edgenode"
	"github.com/mrjvadi/edge/internal/exit"
	"github.com/mrjvadi/edge/internal/tunnel"
)

var version = "dev"

type config struct {
	MainKey                 string
	StateDir                string
	TunnelPort              int
	HTTPSAddr, HTTPAddr     string
	HealthAddr              string
	ACMEMode, ACMEEmail, CA string
	LogLevel                slog.Level
}

func loadConfig(getenv func(string) string) (config, error) {
	or := func(k, d string) string {
		if v := strings.TrimSpace(getenv(k)); v != "" {
			return v
		}
		return d
	}
	c := config{
		MainKey: or("MAIN_PUBLIC_KEY", ""), StateDir: or("STATE_DIR", "/state"),
		HTTPSAddr: or("HTTPS_ADDR", ":8443"), HTTPAddr: or("HTTP_ADDR", ":8080"), HealthAddr: or("HEALTH_ADDR", ":8092"),
		ACMEMode: or("ACME_MODE", "production"), ACMEEmail: or("ACME_EMAIL", ""), CA: or("ACME_CA", ""),
	}
	if !tunnel.ValidPublicKey(c.MainKey) {
		return config{}, fmt.Errorf("config: MAIN_PUBLIC_KEY must be the main server's public tunnel key")
	}
	port, err := strconv.Atoi(or("TUNNEL_PORT", "51820"))
	if err != nil || port < 1 || port > 65535 {
		return config{}, fmt.Errorf("config: TUNNEL_PORT must be a port number")
	}
	c.TunnelPort = port
	if err := c.LogLevel.UnmarshalText([]byte(or("LOG_LEVEL", "info"))); err != nil {
		return config{}, fmt.Errorf("config: LOG_LEVEL must be debug, info, warn or error")
	}
	return c, nil
}

func (c config) keyPath() string { return filepath.Join(c.StateDir, "tunnel.key") }

// joinCode is what the operator carries back to the panel: the public key and
// the tunnel port. Nothing in it is secret.
func joinCode(k tunnel.Key, port int) string { return k.Public() + ":" + strconv.Itoa(port) }

func main() {
	cfg, err := loadConfig(os.Getenv)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	log := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: cfg.LogLevel}))
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, cfg, log, os.Args[1:]); err != nil {
		log.Error("edgenode stopped", "err", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, cfg config, log *slog.Logger, args []string) error {
	key, err := tunnel.LoadOrCreateKey(cfg.keyPath())
	if err != nil {
		return err
	}
	if len(args) > 0 {
		if args[0] != "joincode" {
			return fmt.Errorf("usage: edgenode [joincode]")
		}
		fmt.Println(joinCode(key, cfg.TunnelPort))
		return nil
	}
	link, err := tunnel.Up(ctx, tunnel.Config{Key: key, Peer: cfg.MainKey, Local: tunnel.EdgeAddr, ListenPort: cfg.TunnelPort})
	if err != nil {
		return err
	}
	defer link.Close()
	node, err := edgenode.New(edgenode.Options{
		Main: link.Dial, StateDir: cfg.StateDir, ACMEMode: cfg.ACMEMode, Email: cfg.ACMEEmail, CA: cfg.CA, Log: log,
	})
	if err != nil {
		return err
	}
	log.Info("edgenode listening", "version", version, "https", cfg.HTTPSAddr, "tunnel_port", cfg.TunnelPort,
		"join_code", joinCode(key, cfg.TunnelPort))
	return serve(ctx, cfg, link, node)
}

func serve(ctx context.Context, cfg config, link *tunnel.Link, node *edgenode.Node) error {
	health := &http.Server{ReadHeaderTimeout: 5 * time.Second, Handler: healthHandler(link.Alive)}
	// Only the main server reaches this one: it is inside the tunnel.
	status := &http.Server{ReadHeaderTimeout: 5 * time.Second, Handler: statusHandler(version, node.Inbox)}
	inside, err := link.Listen(tunnel.StatusPort)
	if err != nil {
		return fmt.Errorf("listen in the tunnel: %w", err)
	}
	go func() { _ = status.Serve(inside) }()
	defer status.Close()
	out := &http.Server{ReadHeaderTimeout: 5 * time.Second, Handler: &exit.Handler{Own: ownAddresses(link), Log: slog.Default()}}
	outside, err := link.Listen(tunnel.ExitPort)
	if err != nil {
		return fmt.Errorf("listen in the tunnel: %w", err)
	}
	go func() { _ = out.Serve(outside) }()
	defer out.Close()
	go node.Run(ctx)
	all := []struct {
		addr string
		srv  *http.Server
		tls  bool
	}{{cfg.HTTPSAddr, node.HTTPS, true}, {cfg.HTTPAddr, node.HTTP, false}, {cfg.HealthAddr, health, false}}
	fatal := make(chan error, len(all))
	for _, l := range all {
		ln, err := net.Listen("tcp", l.addr)
		if err != nil {
			return fmt.Errorf("listen %s: %w", l.addr, err)
		}
		go func() {
			var err error
			if l.tls {
				err = l.srv.ServeTLS(ln, "", "")
			} else {
				err = l.srv.Serve(ln)
			}
			if !errors.Is(err, http.ErrServerClosed) {
				fatal <- err
			}
		}()
	}
	var runErr error
	select {
	case <-ctx.Done():
	case runErr = <-fatal:
	}
	shutdown, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	for _, l := range all {
		_ = l.srv.Shutdown(shutdown)
	}
	return runErr
}

// ownAddresses are the addresses a bot may not reach through this edge: its
// interfaces' and the main server's, as the tunnel hears it.
func ownAddresses(link *tunnel.Link) func() []netip.Addr {
	return func() []netip.Addr {
		var out []netip.Addr
		if peer, ok := link.Peer(); ok {
			out = append(out, peer)
		}
		list, err := net.InterfaceAddrs()
		if err != nil {
			return out
		}
		for _, a := range list {
			if p, err := netip.ParsePrefix(a.String()); err == nil {
				out = append(out, p.Addr().Unmap())
			}
		}
		return out
	}
}

// statusHandler tells the main server which version this edge runs and what
// it keeps for the bots.
func statusHandler(version string, inbox func() creatorv1.EdgeInbox) http.Handler {
	m := http.NewServeMux()
	m.HandleFunc("GET /status", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"version": version, "inbox": inbox()})
	})
	return m
}

// healthHandler: the process is up (/healthz) and hears the main server
// (/readyz). Never published outside the machine.
func healthHandler(alive func() bool) http.Handler {
	m := http.NewServeMux()
	m.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { _, _ = fmt.Fprintln(w, "ok") })
	m.HandleFunc("GET /readyz", func(w http.ResponseWriter, _ *http.Request) {
		if !alive() {
			http.Error(w, "the main server has not been heard", http.StatusServiceUnavailable)
			return
		}
		_, _ = fmt.Fprintln(w, "ok")
	})
	return m
}
