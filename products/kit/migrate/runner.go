package migrate

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

var (
	// ErrBusy: another migration held the advisory lock for the whole wait.
	// The job exits productv1.ExitMigrateBusy; retrying later is right.
	ErrBusy = errors.New("migrate: another migration holds the lock")
	// ErrChecksum: a file that was applied has changed since.
	ErrChecksum = errors.New("migrate: an applied migration was modified")
	// ErrLint: a file breaks the expand-only rules.
	ErrLint = errors.New("migrate: a migration breaks the expand-only rules")
	// ErrNeedsBaseline: the database has the schema but no record of it.
	ErrNeedsBaseline = errors.New("migrate: the schema exists but schema_migrations is empty: run `migrate baseline --through 0014` once")
)

// Runner applies migrations to one database as the schema owner.
type Runner struct {
	DSN string
	// LockKey is productv1.MigrateLockKey(product).
	LockKey     int64
	LockTimeout time.Duration
	// LockWait and StatementTimeout are the per-file SET LOCALs (UPGRADE.md §4.2).
	FileLockTimeout  time.Duration // default 5s
	StatementTimeout time.Duration // default 60s
	FS               fs.FS
	Log              *slog.Logger

	// Product names the schema in messages ("guardian").
	Product string
	// LegacyThrough is the last file number that predates the runner.
	LegacyThrough int
	// ProbeTable is a table of the product's first file (default "codes"):
	// its presence without any record means the old psql loop built the
	// database and a baseline is needed.
	ProbeTable string

	// afterLock, when set, runs once the lock is held. For tests.
	afterLock func()
}

// Result says what a run did.
type Result struct {
	Applied   []string // versions this run applied (or adopted, for Baseline)
	Waited    time.Duration
	AtVersion string // newest recorded version afterwards
}

func (r *Runner) log() *slog.Logger {
	if r.Log != nil {
		return r.Log
	}
	return slog.New(slog.NewTextHandler(discard{}, nil))
}

type discard struct{}

func (discard) Write(p []byte) (int, error) { return len(p), nil }

func (r *Runner) defaults() (fileLock, stmt time.Duration) {
	fileLock, stmt = r.FileLockTimeout, r.StatementTimeout
	if fileLock <= 0 {
		fileLock = 5 * time.Second
	}
	if stmt <= 0 {
		stmt = 60 * time.Second
	}
	return
}

// session is a connection that holds the advisory lock.
type session struct {
	conn   *pgx.Conn
	waited time.Duration
}

func (r *Runner) open(ctx context.Context) (*session, error) {
	conn, err := pgx.Connect(ctx, r.DSN)
	if err != nil {
		return nil, fmt.Errorf("migrate: connect: %w", err)
	}
	start := time.Now()
	timeout := r.LockTimeout
	if timeout <= 0 {
		timeout = 2 * time.Minute
	}
	deadline := start.Add(timeout)
	for {
		var got bool
		if err := conn.QueryRow(ctx, `select pg_try_advisory_lock($1)`, r.LockKey).Scan(&got); err != nil {
			conn.Close(context.WithoutCancel(ctx))
			return nil, fmt.Errorf("migrate: lock: %w", err)
		}
		if got {
			break
		}
		if time.Now().After(deadline) {
			conn.Close(context.WithoutCancel(ctx))
			return nil, ErrBusy
		}
		select {
		case <-ctx.Done():
			conn.Close(context.WithoutCancel(ctx))
			return nil, ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
	s := &session{conn: conn, waited: time.Since(start)}
	if r.afterLock != nil {
		r.afterLock()
	}
	return s, nil
}

// close releases the lock explicitly and closes the connection (closing
// alone also releases it). A cancelled ctx must not leave it held, so this
// never uses the caller's context.
func (s *session) close(ctx context.Context, key int64) {
	bg, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	_, _ = s.conn.Exec(bg, `select pg_advisory_unlock($1)`, key)
	_ = s.conn.Close(bg)
}

const createTableSQL = `create table if not exists schema_migrations (
	version    text primary key,
	checksum   text not null,
	applied_at timestamptz not null default now()
)`

// recorded loads schema_migrations (version -> checksum).
func recorded(ctx context.Context, c *pgx.Conn) (map[string]string, error) {
	rows, err := c.Query(ctx, `select version, checksum from schema_migrations`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var v, sum string
		if err := rows.Scan(&v, &sum); err != nil {
			return nil, err
		}
		out[v] = sum
	}
	return out, rows.Err()
}

func (r *Runner) load() ([]Migration, error) {
	ms, err := Load(r.FS, r.LegacyThrough)
	if err != nil {
		return nil, err
	}
	var bad []string
	for _, m := range ms {
		for _, v := range Lint(m) {
			bad = append(bad, v.String())
		}
	}
	if len(bad) > 0 {
		return nil, fmt.Errorf("%w:\n  %s", ErrLint, strings.Join(bad, "\n  "))
	}
	return ms, nil
}

func verify(ms []Migration, rec map[string]string) error {
	for _, m := range ms {
		if sum, ok := rec[m.Version]; ok && sum != m.Checksum {
			return fmt.Errorf("%w: %s (recorded %.12s, file %.12s)", ErrChecksum, m.Version, sum, m.Checksum)
		}
	}
	return nil
}

func newest(ctx context.Context, c *pgx.Conn) string {
	var v string
	_ = c.QueryRow(ctx, `select coalesce(max(version), '') from schema_migrations`).Scan(&v)
	return v
}

// Up applies every file not yet recorded, in order. Re-running it on an
// up-to-date database changes nothing.
func (r *Runner) Up(ctx context.Context) (Result, error) {
	ms, err := r.load() // lint before anything touches the database
	if err != nil {
		return Result{}, err
	}
	s, err := r.open(ctx)
	if err != nil {
		return Result{}, err
	}
	defer s.close(ctx, r.LockKey)
	c := s.conn
	res := Result{Waited: s.waited}

	if _, err := c.Exec(ctx, createTableSQL); err != nil {
		return res, fmt.Errorf("migrate: schema_migrations: %w", err)
	}
	rec, err := recorded(ctx, c)
	if err != nil {
		return res, err
	}
	if err := verify(ms, rec); err != nil {
		return res, err
	}
	if len(rec) == 0 {
		// A database built by the old psql loop has the tables but no record.
		// Running 0001 on it would fail on the first CREATE TABLE; say why.
		has, err := r.hasSchema(ctx, c)
		if err != nil {
			return res, err
		}
		if has {
			return res, ErrNeedsBaseline
		}
	}

	fileLock, stmtTO := r.defaults()
	for _, m := range ms {
		if _, done := rec[m.Version]; done {
			continue
		}
		start := time.Now()
		if err := apply(ctx, c, m, fileLock, stmtTO); err != nil {
			return res, fmt.Errorf("migrate: %s: %w", m.Version, err)
		}
		r.log().Info("migration applied", "version", m.Version, "ms", time.Since(start).Milliseconds())
		res.Applied = append(res.Applied, m.Version)
	}
	res.AtVersion = newest(ctx, c)
	return res, nil
}

// hasSchema reports whether the product's tables already exist.
func (r *Runner) hasSchema(ctx context.Context, c *pgx.Conn) (bool, error) {
	table := r.ProbeTable
	if table == "" {
		table = "codes"
	}
	var has bool
	err := c.QueryRow(ctx, `select to_regclass($1) is not null`, "public."+table).Scan(&has)
	return has, err
}

const insertSQL = `insert into schema_migrations (version, checksum) values ($1, $2)`

func millis(d time.Duration) string { return fmt.Sprintf("%dms", d.Milliseconds()) }

func apply(ctx context.Context, c *pgx.Conn, m Migration, fileLock, stmtTO time.Duration) error {
	switch {
	case m.Legacy():
		// Carries its own begin/commit; wrapping it would nest them. A failure
		// rolled back that file's own transaction, and nothing is recorded.
		if _, err := c.Exec(ctx, m.SQL); err != nil {
			return err
		}
		_, err := c.Exec(ctx, insertSQL, m.Version, m.Checksum)
		return err
	case m.NoTx:
		// One statement that cannot run in a transaction. Idempotent by rule
		// (IF NOT EXISTS), so a crash before the insert is simply re-run.
		if _, err := c.Exec(ctx, "set lock_timeout='"+millis(fileLock)+"'; set statement_timeout=0"); err != nil {
			return err
		}
		_, execErr := c.Exec(ctx, m.SQL)
		_, _ = c.Exec(context.WithoutCancel(ctx), "reset lock_timeout; reset statement_timeout")
		if execErr != nil {
			return execErr
		}
		_, err := c.Exec(ctx, insertSQL, m.Version, m.Checksum)
		return err
	}
	tx, err := c.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }() // no-op after Commit
	if _, err := tx.Exec(ctx, "set local lock_timeout='"+millis(fileLock)+"'; set local statement_timeout='"+millis(stmtTO)+"'"); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, m.SQL); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, insertSQL, m.Version, m.Checksum); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// Baseline records every file numbered <= through as applied, without running
// it: for a database the old psql loop already built. It refuses an empty
// database (nothing to adopt) and a recorded file whose checksum differs.
func (r *Runner) Baseline(ctx context.Context, through int) (Result, error) {
	ms, err := r.load()
	if err != nil {
		return Result{}, err
	}
	if through < 1 || through > ms[len(ms)-1].Number {
		return Result{}, fmt.Errorf("migrate: --through %04d is outside the embedded files (1..%04d)", through, ms[len(ms)-1].Number)
	}
	s, err := r.open(ctx)
	if err != nil {
		return Result{}, err
	}
	defer s.close(ctx, r.LockKey)
	c := s.conn
	res := Result{Waited: s.waited}

	if err := r.requireSchema(ctx, c); err != nil {
		return res, err
	}
	if _, err := c.Exec(ctx, createTableSQL); err != nil {
		return res, fmt.Errorf("migrate: schema_migrations: %w", err)
	}
	rec, err := recorded(ctx, c)
	if err != nil {
		return res, err
	}
	if err := verify(ms, rec); err != nil {
		return res, err
	}
	res.Applied, err = adopt(ctx, c, ms, rec, through)
	if err != nil {
		return res, err
	}
	res.AtVersion = newest(ctx, c)
	return res, nil
}

// requireSchema refuses a baseline on a database that has nothing to adopt.
func (r *Runner) requireSchema(ctx context.Context, c *pgx.Conn) error {
	has, err := r.hasSchema(ctx, c)
	if err != nil {
		return err
	}
	if !has {
		return errors.New("migrate: baseline on a database without the " + r.Product + " schema: nothing to adopt (use `migrate` instead)")
	}
	return nil
}

// adopt records, in one transaction, every not yet recorded file numbered
// <= through, and returns their versions.
func adopt(ctx context.Context, c *pgx.Conn, ms []Migration, rec map[string]string, through int) ([]string, error) {
	tx, err := c.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	var applied []string
	for _, m := range ms {
		if m.Number > through {
			break
		}
		if _, ok := rec[m.Version]; ok {
			continue
		}
		if _, err := tx.Exec(ctx, insertSQL, m.Version, m.Checksum); err != nil {
			return applied, err
		}
		applied = append(applied, m.Version)
	}
	return applied, tx.Commit(ctx)
}

// Status lists each embedded file as applied / pending / modified, without
// taking the lock or changing anything.
func (r *Runner) Status(ctx context.Context) ([]string, error) {
	ms, err := Load(r.FS, r.LegacyThrough)
	if err != nil {
		return nil, err
	}
	conn, err := pgx.Connect(ctx, r.DSN)
	if err != nil {
		return nil, fmt.Errorf("migrate: connect: %w", err)
	}
	defer conn.Close(context.WithoutCancel(ctx))
	var have bool
	_ = conn.QueryRow(ctx, `select to_regclass('public.schema_migrations') is not null`).Scan(&have)
	rec := map[string]string{}
	if have {
		if rec, err = recorded(ctx, conn); err != nil {
			return nil, err
		}
	}
	var out []string
	for _, m := range ms {
		state := "pending"
		if sum, ok := rec[m.Version]; ok {
			state = "applied"
			if sum != m.Checksum {
				state = "MODIFIED"
			}
		}
		out = append(out, state+"\t"+m.Version)
	}
	return out, nil
}
