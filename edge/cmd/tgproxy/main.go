// tgproxy is how an instance on the restricted network reaches Telegram: a
// proxy that opens a connection to the configured Telegram API host and to
// nothing else. It is its own program so that restarting edged does not stop
// the bots' Telegram.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/mrjvadi/edge/internal/relay"
)

// A long poll holds its connection for close to a minute.
const (
	idle    = 3 * time.Minute
	longest = 24 * time.Hour
)

// target is the only host:port a tunnel may be opened to.
func target(base string) (string, error) {
	if base == "" {
		base = "https://api.telegram.org"
	}
	u, err := url.Parse(base)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" {
		return "", fmt.Errorf("config: TELEGRAM_API_BASE must be an https address")
	}
	port := u.Port()
	if port == "" {
		port = "443"
	}
	return net.JoinHostPort(u.Hostname(), port), nil
}

func handler(allowed string, dial func(ctx context.Context, address string) (net.Conn, error)) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/healthz" && !r.URL.IsAbs() {
			_, _ = fmt.Fprintln(w, "ok")
			return
		}
		if r.Method != http.MethodConnect || r.Host != allowed {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		defer cancel()
		up, err := dial(ctx, allowed)
		if err != nil {
			slog.Warn("telegram is not reachable", "err", err)
			http.Error(w, "bad gateway", http.StatusBadGateway)
			return
		}
		relay.Serve(w, up, nil, relay.Limits{Idle: idle, Max: longest})
	})
}

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	slog.SetDefault(log)
	if err := run(); err != nil {
		log.Error("tgproxy stopped", "err", err)
		os.Exit(1)
	}
}

func run() error {
	allowed, err := target(os.Getenv("TELEGRAM_API_BASE"))
	if err != nil {
		return err
	}
	addr := os.Getenv("LISTEN_ADDR")
	if addr == "" {
		addr = ":8095"
	}
	var d net.Dialer
	srv := &http.Server{Addr: addr, ReadHeaderTimeout: 10 * time.Second,
		Handler: handler(allowed, func(ctx context.Context, a string) (net.Conn, error) { return d.DialContext(ctx, "tcp", a) })}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	fatal := make(chan error, 1)
	go func() { fatal <- srv.ListenAndServe() }()
	slog.Info("tgproxy listening", "addr", addr, "only", allowed)
	select {
	case <-ctx.Done():
		return srv.Close()
	case err := <-fatal:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	}
}
