// Package store is nilopsd's Postgres: the confirmations waiting and the log.
// It is a database of its own, which nilagentd cannot reach.
package store

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// ErrRefused is a confirmation that does not exist for what was sent: unknown,
// used, expired, or made for another owner, action or arguments.
var ErrRefused = errors.New("store: no such confirmation")

// Store reads and writes the broker's database.
type Store struct{ pool *pgxpool.Pool }

// Open connects with a small pool.
func Open(ctx context.Context, dsn string) (*Store, error) {
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, errors.New("store: the database address is not valid")
	}
	cfg.MaxConns = 3
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("store: connect: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("store: ping: %w", err)
	}
	return &Store{pool: pool}, nil
}

// Close releases the pool.
func (s *Store) Close() { s.pool.Close() }

// Ping checks the database answers.
func (s *Store) Ping(ctx context.Context) error { return s.pool.Ping(ctx) }

// Entry is one thing asked of the broker. Kind groups it for the limits.
type Entry struct {
	Owner                       int64
	Kind, Action, Args, Outcome string
}

// Confirmation is a change waiting for its owner's button.
type Confirmation struct {
	Token        string
	Owner        int64
	Action, Args string
	Target       string // what the change will be made to, fixed now
	Expires      time.Time
}

func hash(token string) []byte {
	h := sha256.Sum256([]byte(token))
	return h[:]
}

// Put keeps a new confirmation and drops those a day past their end.
func (s *Store) Put(ctx context.Context, c Confirmation, now time.Time) error {
	if _, err := s.pool.Exec(ctx, `delete from confirmations where expires_at < $1`, now.Add(-24*time.Hour)); err != nil {
		return fmt.Errorf("store: sweep: %w", err)
	}
	_, err := s.pool.Exec(ctx, `insert into confirmations (token_hash, owner, action, args, target, expires_at)
		values ($1, $2, $3, $4, $5, $6)`, hash(c.Token), c.Owner, c.Action, c.Args, c.Target, c.Expires)
	if err != nil {
		return fmt.Errorf("store: confirmation: %w", err)
	}
	return nil
}

// Take uses a confirmation once and returns its target. Every field must be
// the one it was made with; a wrong one leaves it as it was.
func (s *Store) Take(ctx context.Context, c Confirmation, now time.Time) (string, error) {
	var target string
	err := s.pool.QueryRow(ctx, `update confirmations set used_at = $5
		where token_hash = $1 and owner = $2 and action = $3 and args = $4 and used_at is null and expires_at > $5
		returning target`, hash(c.Token), c.Owner, c.Action, c.Args, now).Scan(&target)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrRefused
	}
	if err != nil {
		return "", fmt.Errorf("store: take: %w", err)
	}
	return target, nil
}

// Add writes to the log.
func (s *Store) Add(ctx context.Context, e Entry, now time.Time) error {
	_, err := s.pool.Exec(ctx, `insert into log (at, owner, kind, action, args, outcome) values ($1, $2, $3, $4, $5, $6)`,
		now, e.Owner, e.Kind, e.Action, e.Args, e.Outcome)
	if err != nil {
		return fmt.Errorf("store: log: %w", err)
	}
	return nil
}

// AddWithin writes e only while fewer than most entries of its kind and owner
// are younger than window; false means the limit is reached.
func (s *Store) AddWithin(ctx context.Context, e Entry, most int, window time.Duration, now time.Time) (bool, error) {
	ok := false
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `select pg_advisory_xact_lock(hashtext('nilops:' || $1::text))`, e.Kind); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `insert into log (at, owner, kind, action, args, outcome)
			select $1::timestamptz, $2::bigint, $3::text, $4::text, $5::text, $6::text
			where (select count(*) from log where kind = $3 and owner = $2 and at > $7) < $8::bigint`,
			now, e.Owner, e.Kind, e.Action, e.Args, e.Outcome, now.Add(-window), most)
		ok = err == nil && tag.RowsAffected() == 1
		return err
	})
	if err != nil {
		return false, fmt.Errorf("store: limit: %w", err)
	}
	return ok, nil
}
