package emojilib

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Store keeps one bot instance's library.
type Store interface {
	// Add keeps the emoji that are new and returns how many those were. It
	// never goes over MaxKept.
	Add(ctx context.Context, list []Emoji) (int, error)
	// List is the library, newest first.
	List(ctx context.Context) ([]Emoji, error)
	// Remove forgets one; an unknown id is ErrNotFound.
	Remove(ctx context.Context, id string) error
}

// PGStore is the Store on the product's database; Row-Level Security keeps
// instances apart (schema.sql).
type PGStore struct{ Pool *pgxpool.Pool }

// Add implements Store. The count is read and the rows added in one
// transaction under an advisory lock, so two admins cannot pass the bound.
func (s PGStore) Add(ctx context.Context, list []Emoji) (int, error) {
	added := 0
	err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `select pg_advisory_xact_lock(hashtext('emoji_items'), hashtext(current_user))`); err != nil {
			return err
		}
		var have int
		if err := tx.QueryRow(ctx, `select count(*) from emoji_items`).Scan(&have); err != nil {
			return err
		}
		for _, e := range list {
			if have+added >= MaxKept {
				break
			}
			tag, err := tx.Exec(ctx, `insert into emoji_items (emoji_id, alt, set_name, kind, repaint, source, added_by)
				values ($1, $2, $3, $4, $5, $6, $7::bigint) on conflict do nothing`,
				e.ID, e.Alt, e.Set, e.Kind, e.Repaint, e.Source, e.AddedBy)
			if err != nil {
				return err
			}
			added += int(tag.RowsAffected())
		}
		return nil
	})
	if err != nil {
		return 0, fmt.Errorf("emojilib: keeping emoji: %w", err)
	}
	return added, nil
}

// List implements Store.
func (s PGStore) List(ctx context.Context) ([]Emoji, error) {
	rows, err := s.Pool.Query(ctx, `select emoji_id, alt, set_name, kind, repaint, source, added_by, added_at
		from emoji_items order by added_at desc, emoji_id limit $1::int`, MaxKept)
	if err != nil {
		return nil, fmt.Errorf("emojilib: reading the library: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Emoji, error) {
		var e Emoji
		err := row.Scan(&e.ID, &e.Alt, &e.Set, &e.Kind, &e.Repaint, &e.Source, &e.AddedBy, &e.AddedAt)
		return e, err
	})
	if err != nil {
		return nil, fmt.Errorf("emojilib: reading the library: %w", err)
	}
	return out, nil
}

// Remove implements Store.
func (s PGStore) Remove(ctx context.Context, id string) error {
	tag, err := s.Pool.Exec(ctx, `delete from emoji_items where emoji_id = $1`, id)
	if err != nil {
		return fmt.Errorf("emojilib: removing: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}
