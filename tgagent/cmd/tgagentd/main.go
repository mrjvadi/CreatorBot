// Command tgagentd holds Telegram user accounts and serves svc.v1.tgagent.*
// over NATS. Configuration is environment only; secrets are never logged.
//
//	TGAGENT_KEY         required  64 hex chars; encrypts sessions at rest (AES-256-GCM)
//	TGAGENT_DATA        required  data directory (accounts/<name>/...)
//	SERVICE_HMAC_SECRET required  master secret for service keys
//	NATS_URL            nats://127.0.0.1:4222
//	NATS_NKEY_SEED / NATS_NKEY_SEED_FILE, NATS_INBOX_PREFIX   role "tgagent"
//	HEALTH_ADDR         :8088
//	TGAGENT_IDLE        idle disconnect, default 10m
//	TGAGENT_LOGIN_IDLE  abandoned login timeout, default 5m
//	ADMIN_SERVICES      comma list, default "panel"
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	tgagentv1 "github.com/mrjvadi/platform-contracts/tgagent/v1"
	"github.com/mrjvadi/platform-sdk-go/natsx"

	"github.com/mrjvadi/tgagent/internal/accounts"
	"github.com/mrjvadi/tgagent/internal/daemon"
	"github.com/mrjvadi/tgagent/internal/home"
	"github.com/mrjvadi/tgagent/internal/login"
	"github.com/mrjvadi/tgagent/internal/policy"
	"github.com/mrjvadi/tgagent/internal/vault"
)

var version = "dev"

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func dur(k string, def time.Duration) (time.Duration, error) {
	v := os.Getenv(k)
	if v == "" {
		return def, nil
	}
	d, err := time.ParseDuration(v)
	if err != nil || d <= 0 {
		return 0, fmt.Errorf("%s must be a positive duration like 10m", k)
	}
	return d, nil
}

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stderr, nil))
	if err := run(log); err != nil {
		log.Error("tgagentd stopped", "err", err.Error())
		os.Exit(1)
	}
}

func run(log *slog.Logger) error {
	// Fail closed: nothing starts without the key, the data dir and the master secret.
	key, err := vault.KeyFromEnv()
	if err != nil {
		return err
	}
	data := os.Getenv("TGAGENT_DATA")
	if data == "" {
		return errors.New("TGAGENT_DATA is required")
	}
	master := os.Getenv("SERVICE_HMAC_SECRET")
	if master == "" {
		return errors.New("SERVICE_HMAC_SECRET is required (without it every request would be refused)")
	}
	idle, err := dur("TGAGENT_IDLE", 10*time.Minute)
	if err != nil {
		return err
	}
	loginIdle, err := dur("TGAGENT_LOGIN_IDLE", 5*time.Minute)
	if err != nil {
		return err
	}
	store := accounts.Store{Root: home.Home{Dir: data}}
	if err := store.Ensure(); err != nil {
		return err
	}

	conn, err := natsx.Connect(env("NATS_URL", "nats://127.0.0.1:4222"), "tgagentd/"+version, log, natsx.WithEnvAuth())
	if err != nil {
		return err
	}
	defer conn.Close()

	var admins []string
	for _, s := range strings.Split(env("ADMIN_SERVICES", tgagentv1.AdminService), ",") {
		if s = strings.TrimSpace(s); s != "" {
			admins = append(admins, s)
		}
	}
	mgr := login.NewManager(store, login.NewGotdFactory(key), loginIdle)
	var d *daemon.Daemon
	// The connector asks the daemon for the policy, so tags apply (and their
	// errors are logged with the daemon's logger).
	d = daemon.New(daemon.Config{Store: store, Master: master, Logins: mgr, AdminServices: admins, Idle: idle,
		Connector: daemon.GotdConnector(key, func(h home.Home) func() policy.Policy { return d.PolicyFn(h) }), Log: log})
	defer d.Close()

	for subject, h := range d.Handlers() {
		if err := conn.QueueRespond(subject, tgagentv1.SubjQueue, h); err != nil {
			return err
		}
	}
	log.Info("serving", "subjects", len(d.Handlers()), "queue", tgagentv1.SubjQueue)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	// Joining accounts to their tags' groups: idle (no timer, no connection)
	// while nothing is queued.
	go d.RunJoiner(ctx)

	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		ok := conn.IsConnected()
		if !ok {
			w.WriteHeader(http.StatusServiceUnavailable)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": ok, "service": "tgagentd", "version": version})
	})
	srv := &http.Server{Addr: env("HEALTH_ADDR", ":8088"), Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go func() {
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Error("health server", "err", err.Error())
		}
	}()

	tick := time.NewTicker(30 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			_ = srv.Shutdown(sctx)
			cancel()
			return nil
		case <-tick.C:
			d.Sweep()
		}
	}
}
