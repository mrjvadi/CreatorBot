// Package pgstore is how a product opens Postgres as one tenant. Isolation
// comes from the database (Row-Level Security keyed on a per-connection
// setting), so nothing here filters on the instance: Open sets the setting on
// every connection and Verify asks the database whether it agrees.
package pgstore

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	// ErrNotFound: not there, or another instance's (the same thing from here).
	ErrNotFound = errors.New("store: not found")
	// ErrConflict: something equivalent exists.
	ErrConflict = errors.New("store: conflicts with what is already stored")
	// ErrInvalid: input refused before asking the database.
	ErrInvalid = errors.New("store: invalid")
)

// Tenant names how a product's schema identifies its instance.
type Tenant struct {
	// Setting is the session setting RLS policies read, e.g. "guardian.instance".
	Setting string
	// IdentityFunc is the SQL function returning that setting as the database
	// sees it, e.g. "guardian_current_instance()".
	IdentityFunc string
	// ID is the instance this pool serves.
	ID string
	// MaxConns bounds the pool; zero keeps the driver default.
	MaxConns int32
}

// Open connects as the tenant and verifies the database agrees.
func Open(ctx context.Context, dsn string, t Tenant) (*pgxpool.Pool, error) {
	if t.ID == "" {
		return nil, fmt.Errorf("store: an instance id is required; without one this connection would see no rows")
	}
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, fmt.Errorf("store: parse dsn: %w", err)
	}
	if t.MaxConns > 0 {
		cfg.MaxConns = t.MaxConns
	}
	cfg.AfterConnect = func(ctx context.Context, c *pgx.Conn) error {
		_, err := c.Exec(ctx, `select set_config($1, $2, false)`, t.Setting, t.ID)
		return err
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("store: connect: %w", err)
	}
	if err := Verify(ctx, pool, t); err != nil {
		pool.Close()
		return nil, err
	}
	return pool, nil
}

// Verify re-checks the identity: the database must see this connection as
// the tenant it was opened for.
func Verify(ctx context.Context, pool *pgxpool.Pool, t Tenant) error {
	var got string
	if err := pool.QueryRow(ctx, `select `+t.IdentityFunc).Scan(&got); err != nil {
		return fmt.Errorf("store: verifying instance identity: %w", err)
	}
	if got != t.ID {
		return fmt.Errorf("store: the database sees this connection as %q, not %q", got, t.ID)
	}
	return nil
}

// Wrap maps a driver error to ErrNotFound, ErrConflict or ErrInvalid where it
// means that, and otherwise wraps it with the operation. nil stays nil.
func Wrap(op string, err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("store: %s: %w", op, ErrNotFound)
	}
	var pg *pgconn.PgError
	if errors.As(err, &pg) {
		switch pg.Code {
		case "23505":
			return fmt.Errorf("store: %s: %w (%s)", op, ErrConflict, pg.ConstraintName)
		case "23514", "22001":
			return fmt.Errorf("store: %s: %w (%s)", op, ErrInvalid, pg.ConstraintName)
		}
	}
	return fmt.Errorf("store: %s: %w", op, err)
}
