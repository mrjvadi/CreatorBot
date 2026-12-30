// Command nilagentd is the owner's Telegram agent: the bot, its tools, the
// panel's API and the browser's forward proxy.
//
//	nilagentd            serve
//	nilagentd migrate    apply the schema (PRODUCT_MIGRATE_DSN)
//
// It reads hostile pages, so it holds no key of the wallet or creator. Its one
// right on the platform's bus, when management is set up, is to ask nilopsd.
package main

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"os/signal"
	"runtime/debug"
	"syscall"
	"time"
	_ "time/tzdata" // the image has no time zone database

	productv1 "github.com/mrjvadi/platform-contracts/product/v1"

	"github.com/mrjvadi/products/kit/migrate"

	"github.com/mrjvadi/nilagent/migrations"
)

const memoryLimit = 100 << 20

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	debug.SetMemoryLimit(memoryLimit)
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	err := dispatch(ctx, os.Args[1:], log)
	stop()
	if err != nil {
		log.Error("nilagentd stopped", "err", err)
		os.Exit(1)
	}
}

func dispatch(ctx context.Context, args []string, log *slog.Logger) error {
	switch {
	case len(args) == 1 && args[0] == "migrate":
		return migrateUp(ctx, os.Getenv("PRODUCT_MIGRATE_DSN"), log)
	case len(args) > 0:
		return errors.New("usage: nilagentd [migrate]")
	}
	cfg, err := environment()
	if err != nil {
		return err
	}
	return serve(ctx, cfg, log)
}

func migrateUp(ctx context.Context, dsn string, log *slog.Logger) error {
	if dsn == "" {
		return errors.New("config: PRODUCT_MIGRATE_DSN is required")
	}
	r := &migrate.Runner{DSN: dsn, LockKey: productv1.MigrateLockKey("nilagent"), LockTimeout: time.Minute,
		FS: migrations.FS, Log: log, Product: "nilagent", ProbeTable: "settings"}
	res, err := r.Up(ctx)
	if err == nil {
		log.Info("migrated", "applied", len(res.Applied), "at", res.AtVersion)
	}
	return err
}
