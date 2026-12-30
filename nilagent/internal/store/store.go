// Package store is the agent's Postgres. All SQL of the agent is here. What
// belongs to a person is read and changed only with that person's id.
package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mrjvadi/nilagent/internal/settings"
)

var (
	// ErrNotFound means there is no such row of that person.
	ErrNotFound = errors.New("store: not found")
	// ErrVersion means the settings changed since they were read.
	ErrVersion = errors.New("store: the settings changed meanwhile")
	// ErrFull means a person already keeps as many as allowed.
	ErrFull = errors.New("store: the limit is reached")
)

// Store reads and writes the agent's database.
type Store struct {
	pool   *pgxpool.Pool
	memory memo
}

// Open connects with a small pool.
func Open(ctx context.Context, dsn string) (*Store, error) {
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, errors.New("store: the database address is not valid")
	}
	cfg.MaxConns = 6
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

func (s *Store) exec(ctx context.Context, what, sql string, args ...any) error {
	if _, err := s.pool.Exec(ctx, sql, args...); err != nil {
		return fmt.Errorf("store: %s: %w", what, err)
	}
	return nil
}

func query[T any](ctx context.Context, s *Store, what string, scan pgx.RowToFunc[T], sql string, args ...any) ([]T, error) {
	rows, err := s.pool.Query(ctx, sql, args...)
	if err != nil {
		return nil, fmt.Errorf("store: %s: %w", what, err)
	}
	out, err := pgx.CollectRows(rows, scan)
	if err != nil {
		return nil, fmt.Errorf("store: %s: %w", what, err)
	}
	return out, nil
}

// Settings is the stored document over base; base itself, at version 0, when
// none was saved.
func (s *Store) Settings(ctx context.Context, base settings.Settings) (settings.Settings, error) {
	var version int64
	var doc []byte
	err := s.pool.QueryRow(ctx, `select version, doc from settings`).Scan(&version, &doc)
	if errors.Is(err, pgx.ErrNoRows) {
		return base, nil
	}
	if err != nil {
		return settings.Settings{}, fmt.Errorf("store: settings: %w", err)
	}
	if err := settings.Decode(doc, &base); err != nil {
		return settings.Settings{}, fmt.Errorf("store: settings: %w", err)
	}
	base.Version = version
	return base, nil
}

// SaveSettings replaces the document when v.Version is still the stored one,
// and returns v with the new version.
func (s *Store) SaveSettings(ctx context.Context, v settings.Settings, now time.Time) (settings.Settings, error) {
	old := v.Version
	v.Version = old + 1
	doc, err := json.Marshal(v)
	if err != nil {
		return v, fmt.Errorf("store: settings: %w", err)
	}
	sql := `update settings set version = $1, doc = $2, updated_at = $3 where version = $4::bigint`
	if old == 0 {
		sql = `insert into settings (version, doc, updated_at) select $1, $2, $3 where $4::bigint = 0 on conflict do nothing`
	}
	tag, err := s.pool.Exec(ctx, sql, v.Version, doc, now, old)
	if err != nil {
		return v, fmt.Errorf("store: save settings: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return v, ErrVersion
	}
	return v, nil
}

// FirstSight records an update id and reports whether it is new, so that an
// update Telegram delivers again after a restart is handled once.
func (s *Store) FirstSight(ctx context.Context, updateID int64, now time.Time) (bool, error) {
	tag, err := s.pool.Exec(ctx, `insert into seen_updates (update_id, at) values ($1, $2) on conflict do nothing`, updateID, now)
	if err != nil {
		return false, fmt.Errorf("store: update: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}
