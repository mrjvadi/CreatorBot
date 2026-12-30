package store

import (
	"context"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations/*.sql
var migrationFiles embed.FS

// lockKey serialises two replicas starting at once.
const lockKey int64 = 0x67726f757077 // "groupw"

// Migrate applies every embedded file not yet recorded, in name order. A
// recorded file whose content changed stops the run: files are append-only.
func Migrate(ctx context.Context, pool *pgxpool.Pool) error {
	conn, err := pool.Acquire(ctx)
	if err != nil {
		return fmt.Errorf("store: migrate: %w", err)
	}
	defer conn.Release()
	if _, err := conn.Exec(ctx, `select pg_advisory_lock($1)`, lockKey); err != nil {
		return fmt.Errorf("store: migrate lock: %w", err)
	}
	defer func() { _, _ = conn.Exec(context.WithoutCancel(ctx), `select pg_advisory_unlock($1)`, lockKey) }()
	if _, err := conn.Exec(ctx, `create table if not exists schema_migrations (
		version text primary key, checksum text not null, applied_at timestamptz not null default now())`); err != nil {
		return fmt.Errorf("store: migrate: %w", err)
	}
	entries, err := migrationFiles.ReadDir("migrations")
	if err != nil {
		return err
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	sort.Strings(names)
	for _, name := range names {
		if err := applyOne(ctx, conn, name); err != nil {
			return err
		}
	}
	return nil
}

func applyOne(ctx context.Context, conn *pgxpool.Conn, name string) error {
	b, err := migrationFiles.ReadFile("migrations/" + name)
	if err != nil {
		return err
	}
	sum := sha256.Sum256(b)
	checksum := hex.EncodeToString(sum[:])
	version := strings.TrimSuffix(name, ".sql")
	var have string
	err = conn.QueryRow(ctx, `select checksum from schema_migrations where version=$1`, version).Scan(&have)
	switch {
	case err == nil && have != checksum:
		return fmt.Errorf("store: migration %s was modified after it was applied", version)
	case err == nil:
		return nil
	case !errors.Is(err, pgx.ErrNoRows):
		return fmt.Errorf("store: migrate %s: %w", version, err)
	}
	tx, err := conn.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	if _, err := tx.Exec(ctx, string(b)); err != nil {
		return fmt.Errorf("store: migrate %s: %w", version, err)
	}
	if _, err := tx.Exec(ctx, `insert into schema_migrations (version, checksum) values ($1,$2)`, version, checksum); err != nil {
		return fmt.Errorf("store: migrate %s: %w", version, err)
	}
	return tx.Commit(ctx)
}
