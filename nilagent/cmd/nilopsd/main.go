// Command nilopsd is the one way from the agent to the platform
// (nilagent/SPEC-4.md). It never talks to a model or to the web.
//
//	nilopsd            serve
//	nilopsd migrate    apply the schema (NILOPS_MIGRATE_DSN)
package main

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"
	_ "time/tzdata" // the image has no time zone database

	productv1 "github.com/mrjvadi/platform-contracts/product/v1"
	"github.com/mrjvadi/platform-sdk-go/botkit"
	"github.com/mrjvadi/platform-sdk-go/natsx"
	"github.com/mrjvadi/products/kit/migrate"

	"github.com/mrjvadi/nilagent/internal/ops/broker"
	"github.com/mrjvadi/nilagent/internal/ops/migrations"
	"github.com/mrjvadi/nilagent/internal/ops/platform"
	"github.com/mrjvadi/nilagent/internal/ops/store"
	"github.com/mrjvadi/nilagent/internal/ops/words"
)

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	err := dispatch(ctx, os.Args[1:], log)
	stop()
	if err != nil {
		log.Error("nilopsd stopped", "err", err)
		os.Exit(1)
	}
}

func dispatch(ctx context.Context, args []string, log *slog.Logger) error {
	switch {
	case len(args) == 1 && args[0] == "migrate":
		return migrateUp(ctx, os.Getenv("NILOPS_MIGRATE_DSN"), log)
	case len(args) > 0:
		return errors.New("usage: nilopsd [migrate]")
	}
	cfg, err := loadConfig(os.Getenv)
	if err != nil {
		return err
	}
	return serve(ctx, cfg, log)
}

func migrateUp(ctx context.Context, dsn string, log *slog.Logger) error {
	if dsn == "" {
		return errors.New("config: NILOPS_MIGRATE_DSN is required")
	}
	r := &migrate.Runner{DSN: dsn, LockKey: productv1.MigrateLockKey("nilops"), LockTimeout: time.Minute,
		FS: migrations.FS, Log: log, Product: "nilops", ProbeTable: "confirmations"}
	res, err := r.Up(ctx)
	if err == nil {
		log.Info("migrated", "applied", len(res.Applied), "at", res.AtVersion)
	}
	return err
}

func serve(ctx context.Context, cfg config, log *slog.Logger) error {
	zone, err := time.LoadLocation("Asia/Tehran")
	if err != nil {
		return err
	}
	said, err := words.New(log)
	if err != nil {
		return err
	}
	st, err := store.Open(ctx, cfg.dsn)
	if err != nil {
		return err
	}
	defer st.Close()
	conn, err := natsx.Connect(cfg.natsURL, "nilopsd", log, natsx.WithEnvAuth(), natsx.WithEnvIdentity(), natsx.WithTimeout(10*time.Second))
	if err != nil {
		return err
	}
	defer conn.Close()
	b := &broker.Broker{Owners: cfg.owners, Store: st, Platform: platform.Bus{Conn: conn, Key: cfg.key},
		Words: said, Now: time.Now, Zone: zone, Log: log}
	if err := b.Serve(conn); err != nil { //nolint:contextcheck // a handler gets its context from the bus
		return err
	}
	if len(cfg.owners) == 0 {
		log.Warn("OPS_OWNERS is empty: every request is refused")
	}
	log.Info("nilopsd serving", "owners", len(cfg.owners), "health", cfg.health)
	return botkit.ServeHealth(ctx, cfg.health, st.Ping)
}
