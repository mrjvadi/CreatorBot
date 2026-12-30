package productv1

import (
	"fmt"
	"hash/fnv"
	"os"
	"strings"
	"time"
)

// The migrate entry point: how a product that owns a shared database applies
// its schema changes before a new version replaces the old one on any
// instance. Additive to the rest of this package (PC-01); the design, the
// expand-only rules and the failure analysis are agentmanager/UPGRADE.md §3–§4.
//
// A product with a database ships its migrations inside its image (embedded
// SQL) and answers one extra command line:
//
//	<entrypoint> migrate
//
// agentmanager runs that, as a one-shot job (agent/v1 CmdJob), from the new
// version's image before the first instance of the new version is started.
// The job is NOT an instance: it gets no PRODUCT_INSTANCE_ID, no data
// directory, no settings and no bot token. What it gets is the owner-level
// database credential that instances must never hold.

// MigrateArg is the single command-line argument that selects migrate mode.
// A product checks IsMigrate(os.Args[1:]) before it calls FromEnv: a job has
// none of the instance variables, so FromEnv would refuse it.
const MigrateArg = "migrate"

// IsMigrate reports whether the product was started in migrate mode: exactly
// one argument, and it is MigrateArg. Anything else (extra arguments
// included) is not migrate mode, so an unexpected argument can never turn a
// running bot into a schema change.
func IsMigrate(args []string) bool { return len(args) == 1 && args[0] == MigrateArg }

// Environment of a migrate job. agentmanager sets these; a file cannot set
// them for an ordinary instance (they are in its reserved list), so a
// running bot never sees the owner credential.
const (
	// EnvJob is set to MigrateArg in a job container and absent in an
	// instance. A product may assert on it as a second guard.
	EnvJob = "PRODUCT_JOB"

	// EnvMigrateDSN is the database connection string with the privileges to
	// change the schema (the owner role). It comes from the server's
	// <product>.migrate.env, never from creator, never over NATS, never in
	// an instance's environment. A missing value is ExitConfigInvalid.
	EnvMigrateDSN = "PRODUCT_MIGRATE_DSN"

	// EnvMigrateLockTimeout is how long the job waits for another migration
	// to release the advisory lock before it exits ExitMigrateBusy, in Go
	// duration syntax. Optional; DefaultMigrateLockTimeout when unset.
	EnvMigrateLockTimeout = "PRODUCT_MIGRATE_LOCK_TIMEOUT"
)

// Exit codes of a migrate job, beyond the shared ones. 0 is "the schema is at
// this image's version"; ExitFailure is "a migration failed and was rolled
// back" (the transaction of that file; earlier files stay applied);
// ExitConfigInvalid is a missing or unusable credential.
const (
	// ExitMigrateBusy — another migration holds the lock and did not release
	// it within the timeout. Retrying later is correct. sysexits.h EX_TEMPFAIL.
	ExitMigrateBusy = 75
)

// SchemaMigrationsTable is the table every product's runner records applied
// files in, in the product's own schema/database: (version text primary key,
// checksum text, applied_at timestamptz). The runner refuses to continue when
// the checksum of an applied file differs from the one it recorded.
const SchemaMigrationsTable = "schema_migrations"

// DefaultMigrateLockTimeout is the wait for the advisory lock.
const DefaultMigrateLockTimeout = 2 * time.Minute

// MigrateLockKey is the pg_advisory_lock key for a product's migrations: the
// same number from every image and every runner of that product, different
// from every other product's, so two migrations of one database serialize and
// two products never wait for each other. A hash of a fixed string, not of
// anything an instance can influence.
func MigrateLockKey(product string) int64 {
	h := fnv.New64a()
	_, _ = h.Write([]byte("platform.migrate:" + product))
	return int64(h.Sum64() >> 1) // non-negative: pg_advisory_lock takes a bigint, and a sign bit buys nothing
}

// MigrateConfig is what a migrate job is told.
type MigrateConfig struct {
	Product string
	Version string
	DSN     string

	// LockTimeout bounds the wait for the advisory lock.
	LockTimeout time.Duration
}

// MigrateFromEnv reads a migrate job's environment. A product exits
// ExitConfigInvalid on error, at once, like FromEnv.
func MigrateFromEnv() (MigrateConfig, error) {
	c := MigrateConfig{
		Product:     os.Getenv(EnvProduct),
		Version:     os.Getenv(EnvVersion),
		DSN:         os.Getenv(EnvMigrateDSN),
		LockTimeout: DefaultMigrateLockTimeout,
	}
	if os.Getenv(EnvJob) != MigrateArg {
		return MigrateConfig{}, fmt.Errorf("productv1: %s is not %q: this is not a migrate job", EnvJob, MigrateArg)
	}
	var missing []string
	for _, f := range []struct{ name, v string }{{EnvProduct, c.Product}, {EnvVersion, c.Version}, {EnvMigrateDSN, c.DSN}} {
		if strings.TrimSpace(f.v) == "" {
			missing = append(missing, f.name)
		}
	}
	if len(missing) > 0 {
		return MigrateConfig{}, fmt.Errorf("productv1: not set: %s", strings.Join(missing, ", "))
	}
	if raw := strings.TrimSpace(os.Getenv(EnvMigrateLockTimeout)); raw != "" {
		d, err := time.ParseDuration(raw)
		if err != nil || d < time.Second || d > 30*time.Minute {
			return MigrateConfig{}, fmt.Errorf("productv1: %s must be a duration from 1s to 30m", EnvMigrateLockTimeout)
		}
		c.LockTimeout = d
	}
	return c, nil
}

// String describes the job for a log line. It never includes the DSN.
func (c MigrateConfig) String() string {
	return fmt.Sprintf("migrate %s/%s lock_timeout=%s", c.Product, c.Version, c.LockTimeout)
}
