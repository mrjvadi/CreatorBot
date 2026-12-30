package pgstore

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Execer is a pool or a transaction.
type Execer interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

// SettingsTable is the key/value `settings` table every product keeps, through a
// tenant pool: (instance_id, key, value, updated_at), unique on
// (instance_id, key). A product's Store embeds it.
type SettingsTable struct{ Pool *pgxpool.Pool }

// Setting returns a value, or "" when unset.
func (s SettingsTable) Setting(ctx context.Context, key string) (string, error) {
	var v string
	err := s.Pool.QueryRow(ctx, `select value from settings where key = $1`, key).Scan(&v)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return v, Wrap("setting", err)
}

// Settings returns every stored setting.
func (s SettingsTable) Settings(ctx context.Context) (map[string]string, error) {
	rows, err := s.Pool.Query(ctx, `select key, value from settings`)
	if err != nil {
		return nil, Wrap("settings", err)
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return nil, Wrap("settings", err)
		}
		out[k] = v
	}
	return out, Wrap("settings", rows.Err())
}

// SetSetting stores a value; an empty value deletes the key (back to default).
func (s SettingsTable) SetSetting(ctx context.Context, key, value string) error {
	return Wrap("set setting", WriteSetting(ctx, s.Pool, key, value))
}

// SetSettings writes several values together: all of them or none.
func (s SettingsTable) SetSettings(ctx context.Context, values map[string]string) error {
	err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		for key, value := range values {
			if err := WriteSetting(ctx, tx, key, value); err != nil {
				return err
			}
		}
		return nil
	})
	return Wrap("set settings", err)
}

// WriteSetting is SetSetting on a pool or inside a caller's transaction.
func WriteSetting(ctx context.Context, q Execer, key, value string) error {
	if value == "" {
		_, err := q.Exec(ctx, `delete from settings where key = $1`, key)
		return err
	}
	_, err := q.Exec(ctx, `insert into settings (key, value) values ($1, $2)
		on conflict (instance_id, key) do update set value = $2, updated_at = now()`, key, value)
	return err
}
