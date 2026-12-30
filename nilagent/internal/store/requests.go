package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/mrjvadi/nilagent/internal/requests"
)

const requestColumns = `id, chat_id, user_id, kind, trigger, action, fields, created_by, created_at`

func scanRequest(row pgx.CollectableRow) (requests.Request, error) {
	var r requests.Request
	var doc []byte
	err := row.Scan(&r.ID, &r.Chat, &r.User, &r.Kind, &r.Trigger, &r.Action, &doc, &r.By, &r.At)
	if err != nil {
		return r, err
	}
	return r, json.Unmarshal(doc, &r.Fields)
}

// Requests lists one scope: a person (chat 0) or a group (user 0).
func (s *Store) Requests(ctx context.Context, chat, user int64) ([]requests.Request, error) {
	return query(ctx, s, "requests", scanRequest,
		`select `+requestColumns+` from requests where chat_id = $1 and user_id = $2 order by id`, chat, user)
}

// KeepRequest stores r, over what it replaces: the row replaces, when it is of
// the same scope, and the row with the same kind and key. A scope keeps at most
// requests.MaxPerScope.
func (s *Store) KeepRequest(ctx context.Context, r requests.Request, replaces int64) (requests.Request, error) {
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		// One scope is written by one caller at a time, so that the limit holds.
		scope := fmt.Sprintf("requests:%d:%d", r.Chat, r.User)
		if _, err := tx.Exec(ctx, `select pg_advisory_xact_lock(hashtext($1))`, scope); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `delete from requests where id = $1 and chat_id = $2 and user_id = $3 and (kind <> $4 or key <> $5)`,
			replaces, r.Chat, r.User, r.Kind, r.Key()); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `select `+requestColumns+` from requests where chat_id = $1 and user_id = $2 and kind = $3 and key = $4`,
			r.Chat, r.User, r.Kind, r.Key())
		if err != nil {
			return err
		}
		old, err := pgx.CollectExactlyOneRow(rows, scanRequest)
		if errors.Is(err, pgx.ErrNoRows) {
			return insertRequest(ctx, tx, &r)
		}
		if err != nil {
			return err
		}
		r = requests.Merge(old, r)
		r.ID = old.ID
		doc, err := json.Marshal(r.Fields)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `update requests set trigger = $2, action = $3, fields = $4, created_by = $5, created_at = $6 where id = $1`,
			r.ID, r.Trigger, r.Action, doc, r.By, r.At)
		return err
	})
	if err != nil && !errors.Is(err, ErrFull) {
		err = fmt.Errorf("store: keep request: %w", err)
	}
	return r, err
}

func insertRequest(ctx context.Context, tx pgx.Tx, r *requests.Request) error {
	var n int
	if err := tx.QueryRow(ctx, `select count(*) from requests where chat_id = $1 and user_id = $2`, r.Chat, r.User).Scan(&n); err != nil {
		return err
	}
	if n >= requests.MaxPerScope {
		return ErrFull
	}
	doc, err := json.Marshal(r.Fields)
	if err != nil {
		return err
	}
	return tx.QueryRow(ctx, `insert into requests (chat_id, user_id, kind, key, trigger, action, fields, created_by, created_at)
		values ($1, $2, $3, $4, $5, $6, $7, $8, $9) returning id`,
		r.Chat, r.User, r.Kind, r.Key(), r.Trigger, r.Action, doc, r.By, r.At).Scan(&r.ID)
}

// DeleteRequest removes one row of one scope.
func (s *Store) DeleteRequest(ctx context.Context, chat, user, id int64) error {
	tag, err := s.pool.Exec(ctx, `delete from requests where id = $1 and chat_id = $2 and user_id = $3`, id, chat, user)
	if err != nil {
		return fmt.Errorf("store: delete request: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}
