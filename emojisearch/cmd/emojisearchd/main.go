// emojisearchd answers the products' custom emoji searches through tgagent.
//
// Environment: NATS_URL, the NATS credentials of natsx.WithEnvAuth,
// TGAGENT_CALLER_KEY (or TGAGENT_CALLER_KEY_FILE), HEALTH_ADDR.
// With the argument -healthcheck it asks a running service's /readyz instead.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	emojiv1 "github.com/mrjvadi/platform-contracts/emoji/v1"
	"github.com/mrjvadi/platform-sdk-go/natsx"

	"github.com/mrjvadi/emojisearch/internal/search"
)

var version = "dev"

func main() {
	os.Exit(mainCode())
}

func mainCode() int {
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	if len(os.Args) > 1 && os.Args[1] == "-healthcheck" {
		if err := healthcheck(healthAddr()); err != nil {
			log.Error("not ready", "err", err)
			return 1
		}
		return 0
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, log); err != nil {
		log.Error("emojisearchd stopped", "err", err)
		return 1
	}
	return 0
}

func callerKey() (string, error) {
	if v := strings.TrimSpace(os.Getenv("TGAGENT_CALLER_KEY")); v != "" {
		return v, nil
	}
	if path := os.Getenv("TGAGENT_CALLER_KEY_FILE"); path != "" {
		b, err := os.ReadFile(path) //nolint:gosec // the operator's own environment
		if err == nil && strings.TrimSpace(string(b)) != "" {
			return strings.TrimSpace(string(b)), nil
		}
	}
	return "", fmt.Errorf("config: TGAGENT_CALLER_KEY (or TGAGENT_CALLER_KEY_FILE) is required")
}

func envOr(name, fallback string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return fallback
}

func healthAddr() string { return envOr("HEALTH_ADDR", ":8094") }

// healthcheck is the container's probe; the image has no shell or curl.
func healthcheck(addr string) error {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("HEALTH_ADDR: %w", err)
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	client := http.Client{Timeout: 3 * time.Second}
	resp, err := client.Get("http://" + net.JoinHostPort(host, port) + "/readyz")
	if err != nil {
		return err
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("readyz answered %d", resp.StatusCode)
	}
	return nil
}

func run(ctx context.Context, log *slog.Logger) error {
	key, err := callerKey()
	if err != nil {
		return err
	}
	conn, err := natsx.Connect(envOr("NATS_URL", "nats://127.0.0.1:4222"), "emojisearchd/"+version, log, natsx.WithEnvAuth(), natsx.WithEnvIdentity())
	if err != nil {
		return err
	}
	defer conn.Close()
	service := search.New(search.Bus{Conn: conn, Key: key}, search.DefaultLimits(), time.Now, log)
	if err := conn.QueueRespond(emojiv1.SubjSearch, emojiv1.Queue, service.Handle); err != nil {
		return err
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, _ *http.Request) {
		if !conn.IsConnected() {
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	})
	srv := &http.Server{Addr: healthAddr(), Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdown)
	}()
	log.Info("emojisearchd serving", "version", version)
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
