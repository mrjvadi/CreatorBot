package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// Provider is a model service set up in the panel. Sealed is its key, encrypted.
type Provider struct {
	ID       int64  `json:"id"`
	Kind     string `json:"kind"`
	Name     string `json:"name"`
	BaseURL  string `json:"base_url"`
	Model    string `json:"model"`
	Sealed   []byte `json:"-"`
	Enabled  bool   `json:"enabled"`
	Position int    `json:"position"`
}

const providerColumns = "id, kind, name, base_url, model, key_sealed, enabled, position"

func scanProvider(row pgx.Row) (Provider, error) {
	var p Provider
	err := row.Scan(&p.ID, &p.Kind, &p.Name, &p.BaseURL, &p.Model, &p.Sealed, &p.Enabled, &p.Position)
	return p, err
}

// Providers are all of them, in the order they are tried.
func (s *Store) Providers(ctx context.Context) ([]Provider, error) {
	rows, err := s.pool.Query(ctx, "select "+providerColumns+" from providers order by kind, position, id")
	if err != nil {
		return nil, fmt.Errorf("store: providers: %w", err)
	}
	defer rows.Close()
	var out []Provider
	for rows.Next() {
		p, err := scanProvider(rows)
		if err != nil {
			return nil, fmt.Errorf("store: providers: %w", err)
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// Provider is one of them, or ErrNotFound.
func (s *Store) Provider(ctx context.Context, id int64) (Provider, error) {
	p, err := scanProvider(s.pool.QueryRow(ctx, "select "+providerColumns+" from providers where id = $1", id))
	if errors.Is(err, pgx.ErrNoRows) {
		return p, ErrNotFound
	}
	if err != nil {
		return p, fmt.Errorf("store: provider: %w", err)
	}
	return p, nil
}

// SaveProvider adds p when it has no id, else writes it whole.
func (s *Store) SaveProvider(ctx context.Context, p Provider) (Provider, error) {
	args := []any{p.Kind, p.Name, p.BaseURL, p.Model, p.Sealed, p.Enabled, p.Position}
	query := `insert into providers (kind, name, base_url, model, key_sealed, enabled, position)
		values ($1, $2, $3, $4, $5, $6, $7) returning ` + providerColumns
	if p.ID != 0 {
		query = `update providers set kind = $1, name = $2, base_url = $3, model = $4, key_sealed = $5, enabled = $6, position = $7
			where id = $8 returning ` + providerColumns
		args = append(args, p.ID)
	}
	out, err := scanProvider(s.pool.QueryRow(ctx, query, args...))
	if errors.Is(err, pgx.ErrNoRows) {
		return out, ErrNotFound
	}
	if err != nil {
		return out, fmt.Errorf("store: save provider: %w", err)
	}
	return out, nil
}

// DeleteProvider removes one, or says ErrNotFound.
func (s *Store) DeleteProvider(ctx context.Context, id int64) error {
	tag, err := s.pool.Exec(ctx, "delete from providers where id = $1", id)
	if err != nil {
		return fmt.Errorf("store: delete provider: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}
