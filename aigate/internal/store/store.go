// Package store is aigate's database: the operator's settings and models, the
// owners' switches, idempotency keys, shared wallet holds, the append-only
// usage ledger and the limit counters. SQL lives here and nowhere else.
package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	// ErrNotFound — the row does not exist.
	ErrNotFound = errors.New("store: not found")
	// ErrKeyExists — this (instance, key) was claimed before.
	ErrKeyExists = errors.New("store: key already claimed")
	// ErrNoHold — no open hold of the payer can take this reservation.
	ErrNoHold = errors.New("store: no hold with room")
	// ErrRateLimited — the instance used up this minute.
	ErrRateLimited = errors.New("store: too many requests this minute")
	// ErrCeiling — the platform's daily ceiling would be passed.
	ErrCeiling = errors.New("store: platform ceiling reached")
	// ErrDailyLimit — the owner's daily limit would be passed.
	ErrDailyLimit = errors.New("store: owner's daily limit reached")
	// ErrNotPending — the request was settled already.
	ErrNotPending = errors.New("store: request is not pending")
)

// Store is the database handle.
type Store struct{ pool *pgxpool.Pool }

// Open connects with dsn.
func Open(ctx context.Context, dsn string) (*Store, error) {
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		// pgx errors can echo the DSN; say only what failed.
		return nil, errors.New("store: cannot open the connection pool (check AIGATE_DSN)")
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, errors.New("store: the database does not answer")
	}
	return &Store{pool: pool}, nil
}

// Close releases the pool.
func (s *Store) Close() { s.pool.Close() }

// Ping checks the database answers.
func (s *Store) Ping(ctx context.Context) error { return s.pool.Ping(ctx) }

func wrap(op string, err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, pgx.ErrNoRows):
		return fmt.Errorf("%s: %w", op, ErrNotFound)
	}
	return fmt.Errorf("%s: %w", op, err)
}

// inTx runs fn in a transaction, committing when it returns nil.
func (s *Store) inTx(ctx context.Context, op string, fn func(pgx.Tx) error) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return wrap(op, err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := fn(tx); err != nil {
		return wrap(op, err)
	}
	return wrap(op, tx.Commit(ctx))
}
