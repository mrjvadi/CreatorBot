// aigated is the platform's AI service: rented bots ask it for completions and
// their owners pay from their wallets.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	aiv1 "github.com/mrjvadi/platform-contracts/ai/v1"
	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
	productv1 "github.com/mrjvadi/platform-contracts/product/v1"
	servicev1 "github.com/mrjvadi/platform-contracts/service/v1"
	walletv1 "github.com/mrjvadi/platform-contracts/wallet/v1"
	"github.com/mrjvadi/platform-sdk-go/natsx"
	"github.com/mrjvadi/platform-sdk-go/servicekey"
	"github.com/mrjvadi/products/kit/migrate"

	"github.com/mrjvadi/aigate/internal/api"
	"github.com/mrjvadi/aigate/internal/chat"
	"github.com/mrjvadi/aigate/internal/holds"
	"github.com/mrjvadi/aigate/internal/platform"
	"github.com/mrjvadi/aigate/internal/store"
	"github.com/mrjvadi/aigate/internal/upstream"
	"github.com/mrjvadi/aigate/migrations"
)

const (
	// serviceID is what aigate calls itself to creator and the wallet; the
	// wallet's debit policy names it.
	serviceID      = "aigate"
	sweepEvery     = 30 * time.Second
	attemptTimeout = 60 * time.Second
)

var version = "dev"

func main() { os.Exit(mainCode()) }

func mainCode() int {
	cfg, err := loadConfig()
	level := slog.LevelInfo
	if err == nil {
		level = cfg.LogLevel
	}
	log := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: level}))
	if err != nil {
		log.Error("aigated stopped", "err", err)
		return 1
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, cfg, log); err != nil {
		log.Error("aigated stopped", "err", err)
		return 1
	}
	return 0
}

func migrateUp(ctx context.Context, dsn string, log *slog.Logger) error {
	r := &migrate.Runner{DSN: dsn, LockKey: productv1.MigrateLockKey("aigate"), LockTimeout: time.Minute,
		FS: migrations.FS, Log: log, Product: "aigate", ProbeTable: "settings"}
	if _, err := r.Up(ctx); err != nil {
		return fmt.Errorf("migrate: %w", err)
	}
	return nil
}

func run(ctx context.Context, cfg config, log *slog.Logger) error {
	if err := migrateUp(ctx, cfg.DSN, log); err != nil {
		return err
	}
	st, err := store.Open(ctx, cfg.DSN)
	if err != nil {
		return err
	}
	defer st.Close()
	conn, err := natsx.Connect(cfg.NATSURL, "aigated/"+version, log, natsx.WithEnvAuth())
	if err != nil {
		return err
	}
	defer conn.Close()

	srv := build(cfg, st, conn, log)
	if err := srv.Register(conn); err != nil { //nolint:contextcheck // each chat gets its own deadline: a reply must outlive shutdown
		return err
	}
	id := servicev1.Identity{Name: "aigate", Version: version, Instance: cfg.Instance}
	if err := id.Validate(); err != nil {
		return err
	}
	log.Info("aigated serving", "version", version, "subjects", len(aiv1.AllSubjects()), "upstreams", len(cfg.Upstreams))
	serve(ctx, cfg, newHealth(id, conn, st), srv, log)
	return nil
}

func build(cfg config, st *store.Store, conn *natsx.Conn, log *slog.Logger) *api.Server {
	key := servicekey.Derive(cfg.HMACSecret, serviceID)
	wallet := platform.Wallet{Conn: conn, Caller: walletv1.Caller{ServiceID: serviceID, ServiceKey: key}, Revenue: cfg.Revenue}
	models := upstream.NewClient(cfg.Upstreams, attemptTimeout, time.Now)
	svc := chat.New(chat.Deps{
		Store:    st,
		Creator:  platform.Creator{Conn: conn, Caller: creatorv1.Caller{ServiceID: serviceID, ServiceKey: key}},
		Balances: wallet,
		Keeper: &holds.Keeper{Store: st, Wallet: wallet, Step: cfg.HoldStep, MaxAge: cfg.HoldAge,
			Now: time.Now, Log: log},
		Upstream: models, HoldAge: cfg.HoldAge, Now: time.Now, Log: log,
	})
	return &api.Server{Chat: svc, Admin: st, Knows: models.Knows, Now: time.Now, Log: log}
}

// serve runs the health endpoint and the sweeper until ctx ends, then finishes
// the chats in flight.
func serve(ctx context.Context, cfg config, h http.Handler, s *api.Server, log *slog.Logger) {
	web := &http.Server{Addr: cfg.HealthAddr, Handler: h, ReadHeaderTimeout: 5 * time.Second}
	var bg sync.WaitGroup
	bg.Add(2)
	go func() {
		defer bg.Done()
		if err := web.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Error("health server", "err", err)
		}
	}()
	go func() {
		defer bg.Done()
		sweep(ctx, s.Chat, log)
	}()
	<-ctx.Done()
	s.Stop()
	shutdown, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer cancel()
	_ = web.Shutdown(shutdown)
	bg.Wait()
}

func sweep(ctx context.Context, s *chat.Service, log *slog.Logger) {
	t := time.NewTicker(sweepEvery)
	defer t.Stop()
	for {
		runCtx, cancel := context.WithTimeout(ctx, sweepEvery)
		if err := s.Sweep(runCtx); err != nil && ctx.Err() == nil {
			log.Error("sweep", "err", err)
		}
		cancel()
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
