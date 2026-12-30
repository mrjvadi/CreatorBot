package bottext

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mrjvadi/products/kit/pgstore"
)

// PGStore is the Store on the tables of schema.sql. The pool must be opened as
// the instance (pgstore.Open): Row-Level Security does the isolation.
type PGStore struct{ pool *pgxpool.Pool }

// NewPGStore keeps overrides in pool.
func NewPGStore(pool *pgxpool.Pool) *PGStore { return &PGStore{pool: pool} }

type querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

func load(ctx context.Context, q querier) (Snapshot, error) {
	s := Snapshot{Overrides: map[string]Override{}}
	// One statement, so the version belongs to the rows beside it.
	rows, err := q.Query(ctx, `select v.version, t.key, t.value, t.hidden
		from (select coalesce((select version from bot_text_state), 0) as version) v
		left join bot_texts t on true`)
	if err != nil {
		return s, pgstore.Wrap("load texts", err)
	}
	defer rows.Close()
	for rows.Next() {
		var key, value *string
		var hidden *bool
		if err := rows.Scan(&s.Version, &key, &value, &hidden); err != nil {
			return s, pgstore.Wrap("load texts", err)
		}
		if key != nil {
			s.Overrides[*key] = Override{Value: value, Hidden: hidden != nil && *hidden}
		}
	}
	return s, pgstore.Wrap("load texts", rows.Err())
}

// Load implements Store.
func (s *PGStore) Load(ctx context.Context) (Snapshot, error) { return load(ctx, s.pool) }

// Save implements Store.
func (s *PGStore) Save(ctx context.Context, actor, version int64, changes map[string]Override) (Snapshot, error) {
	var out Snapshot
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := bump(ctx, tx, version); err != nil {
			return err
		}
		for key, o := range changes {
			if err := put(ctx, tx, actor, key, o); err != nil {
				return pgstore.Wrap("save text", err)
			}
		}
		var err error
		out, err = load(ctx, tx)
		return err
	})
	if err != nil {
		return Snapshot{}, pgstore.Wrap("save texts", err)
	}
	return out, nil
}

// bump raises the version if it is still the one read; the row lock makes
// concurrent saves wait and then see the new one.
func bump(ctx context.Context, tx pgx.Tx, version int64) error {
	if _, err := tx.Exec(ctx, `insert into bot_text_state (version) values (0) on conflict do nothing`); err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, `update bot_text_state set version = version + 1 where version = $1`, version)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return ErrVersion
	}
	return nil
}

func put(ctx context.Context, tx pgx.Tx, actor int64, key string, o Override) error {
	b := &pgx.Batch{}
	if o.zero() {
		b.Queue(`delete from bot_texts where key = $1`, key)
	} else {
		b.Queue(`insert into bot_texts (key, value, hidden) values ($1, $2, $3)
			on conflict (instance_id, key) do update set value = excluded.value, hidden = excluded.hidden`, key, o.Value, o.Hidden)
	}
	b.Queue(`insert into bot_text_history (key, value, hidden, actor) values ($1, $2, $3, $4)`, key, o.Value, o.Hidden, actor)
	b.Queue(`delete from bot_text_history where key = $1 and id not in
		(select id from bot_text_history where key = $1 order by id desc limit $2)`, key, HistoryKept)
	b.Queue(`delete from bot_text_failures where key = $1`, key)
	return tx.SendBatch(ctx, b).Close()
}

// History implements Store.
func (s *PGStore) History(ctx context.Context, key string) ([]Revision, error) {
	rows, err := s.pool.Query(ctx, `select id, actor, at, value, hidden from bot_text_history
		where key = $1 order by id desc limit $2`, key, HistoryKept)
	if err != nil {
		return nil, pgstore.Wrap("text history", err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Revision, error) {
		var v Revision
		err := r.Scan(&v.ID, &v.Actor, &v.At, &v.Value, &v.Hidden)
		return v, err
	})
	return out, pgstore.Wrap("text history", err)
}

// RecordFailure implements Store.
func (s *PGStore) RecordFailure(ctx context.Context, key, reason string) error {
	_, err := s.pool.Exec(ctx, `insert into bot_text_failures (key, reason) values ($1, $2)
		on conflict (instance_id, key) do update set reason = excluded.reason, at = now()`, key, reason)
	return pgstore.Wrap("record text failure", err)
}

// Failures implements Store.
func (s *PGStore) Failures(ctx context.Context) (map[string]Failure, error) {
	rows, err := s.pool.Query(ctx, `select key, reason, at from bot_text_failures`)
	if err != nil {
		return nil, pgstore.Wrap("text failures", err)
	}
	defer rows.Close()
	out := map[string]Failure{}
	for rows.Next() {
		var key string
		var f Failure
		if err := rows.Scan(&key, &f.Reason, &f.At); err != nil {
			return nil, pgstore.Wrap("text failures", err)
		}
		out[key] = f
	}
	return out, pgstore.Wrap("text failures", rows.Err())
}
