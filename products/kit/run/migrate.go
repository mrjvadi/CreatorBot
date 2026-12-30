package run

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	productv1 "github.com/mrjvadi/platform-contracts/product/v1"

	"github.com/mrjvadi/products/kit/migrate"
)

// MigrateSpec describes a product's schema for the migrate subcommand.
type MigrateSpec struct {
	Product       string // "guardian"; also the default for PRODUCT_ID by hand
	Binary        string // "guardiand", for the usage line
	FS            fs.FS  // the embedded NNNN_name.sql files
	LegacyThrough int    // last file number applied by the old psql loop
	ProbeTable    string // a table of the first file; "" means "codes"
}

// Migrate is `<binary> migrate [baseline --through NNNN | status]`. It runs
// before productv1.FromEnv: a migration job is not an instance and has none of
// the instance variables (product/v1/migrate.go). Its one credential is
// PRODUCT_MIGRATE_DSN, the owner role. args are os.Args[2:].
//
//	migrate                          the job: apply every pending file
//	migrate baseline --through NNNN  adopt files the old psql loop applied (once, by hand)
//	migrate status                   applied / pending / MODIFIED per file
func Migrate(log *slog.Logger, spec MigrateSpec, args []string) int {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()

	cfg, err := migrateConfig(spec.Product, args)
	if err != nil {
		log.Error("configuration", "err", err)
		return productv1.ExitConfigInvalid
	}
	r := &migrate.Runner{
		DSN:           cfg.DSN,
		LockKey:       productv1.MigrateLockKey(cfg.Product),
		LockTimeout:   cfg.LockTimeout,
		FS:            spec.FS,
		Log:           log,
		Product:       spec.Product,
		LegacyThrough: spec.LegacyThrough,
		ProbeTable:    spec.ProbeTable,
	}
	log.Info("migrate", "job", cfg.String())
	return dispatch(ctx, log, r, spec.Binary, args)
}

func dispatch(ctx context.Context, log *slog.Logger, r *migrate.Runner, binary string, args []string) int {
	switch {
	case len(args) == 0:
		res, err := r.Up(ctx)
		return report(log, "up", res, err)
	case args[0] == "status":
		lines, err := r.Status(ctx)
		if err != nil {
			log.Error("status", "err", err)
			return productv1.ExitFailure
		}
		fmt.Println(strings.Join(lines, "\n"))
		return productv1.ExitOK
	case args[0] == "baseline":
		return baseline(ctx, log, r, binary, args[1:])
	}
	log.Error("usage: " + binary + " migrate [baseline --through NNNN | status]")
	return productv1.ExitConfigInvalid
}

func baseline(ctx context.Context, log *slog.Logger, r *migrate.Runner, binary string, args []string) int {
	usage := "usage: " + binary + " migrate baseline --through NNNN"
	flags := flag.NewFlagSet("baseline", flag.ContinueOnError)
	raw := flags.String("through", "", "last file number the old psql loop applied (NNNN)")
	if err := flags.Parse(args); err != nil || flags.NArg() != 0 {
		log.Error(usage)
		return productv1.ExitConfigInvalid
	}
	through, err := ParseThrough(*raw)
	if err != nil {
		log.Error(usage, "err", err)
		return productv1.ExitConfigInvalid
	}
	res, err := r.Baseline(ctx, through)
	return report(log, "baseline", res, err)
}

// ParseThrough reads a file number as written in the file names. It is
// decimal on purpose: flag.Int would read "0014" as octal (12) and the
// baseline would silently stop two files short.
func ParseThrough(s string) (int, error) {
	n, err := strconv.ParseInt(strings.TrimSpace(s), 10, 32)
	if err != nil || n < 1 {
		return 0, errors.New("--through must be a file number such as 0001")
	}
	return int(n), nil
}

// migrateConfig is the job's strict environment when there are no arguments,
// and an operator's (only the DSN) when there are.
func migrateConfig(product string, args []string) (productv1.MigrateConfig, error) {
	if len(args) == 0 {
		return productv1.MigrateFromEnv()
	}
	c := productv1.MigrateConfig{
		Product:     os.Getenv(productv1.EnvProduct),
		Version:     os.Getenv(productv1.EnvVersion),
		DSN:         os.Getenv(productv1.EnvMigrateDSN),
		LockTimeout: productv1.DefaultMigrateLockTimeout,
	}
	if c.Product == "" {
		c.Product = product
	}
	if strings.TrimSpace(c.DSN) == "" {
		return c, errors.New(productv1.EnvMigrateDSN + " is not set")
	}
	if raw := strings.TrimSpace(os.Getenv(productv1.EnvMigrateLockTimeout)); raw != "" {
		d, err := time.ParseDuration(raw)
		if err != nil || d < time.Second || d > 30*time.Minute {
			return c, errors.New(productv1.EnvMigrateLockTimeout + " must be a duration from 1s to 30m")
		}
		c.LockTimeout = d
	}
	return c, nil
}

func report(log *slog.Logger, what string, res migrate.Result, err error) int {
	switch {
	case err == nil:
		log.Info("migrate "+what+" done", "applied", res.Applied, "at", res.AtVersion, "waited_ms", res.Waited.Milliseconds())
		return productv1.ExitOK
	case errors.Is(err, migrate.ErrBusy):
		log.Error("migrate: lock busy", "err", err)
		return productv1.ExitMigrateBusy
	case errors.Is(err, migrate.ErrNeedsBaseline), errors.Is(err, migrate.ErrLint):
		log.Error("migrate refused", "err", err)
		return productv1.ExitFailure
	default:
		log.Error("migrate failed", "err", err, "applied_before_failure", res.Applied)
		return productv1.ExitFailure
	}
}
