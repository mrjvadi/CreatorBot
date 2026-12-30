// Package adminstore is the admins table every product keeps, on Postgres.
// A product brings only its permission columns; the table shape
// (telegram_id, is_owner, <permission columns>, added_by, created_at, with a
// tenant column and Row-Level Security the product's own migration sets up),
// the owner bootstrap, and the transaction that applies the rule of
// kit/admins are the same everywhere and live here.
package adminstore

import (
	"context"
	"errors"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mrjvadi/products/kit/admins"
	"github.com/mrjvadi/products/kit/pgstore"
)

// Spec says how a product's permission set maps to its columns.
type Spec[P admins.Perms] struct {
	// Cols are the permission column names, e.g. "can_channels".
	Cols []string
	// Ptrs returns pointers to p's fields, in Cols order (for scanning).
	Ptrs func(p *P) []any
	// Vals returns p's field values, in Cols order (for writing).
	Vals func(p P) []any
	// Full is every permission, given to the owner.
	Full P
	// Rules is the product's permission catalog and manage permission.
	Rules admins.Rules[P]
	// OneOwner keeps the first owner: EnsureOwner does nothing when somebody
	// else already is the owner (a table with one owner per instance).
	OneOwner bool
}

// Store reads and changes one tenant's admins through a tenant pool.
type Store[P admins.Perms] struct {
	pool *pgxpool.Pool
	spec Spec[P]
	cols string // select list
}

// New binds a Spec to a pool already opened as one tenant.
func New[P admins.Perms](pool *pgxpool.Pool, spec Spec[P]) *Store[P] {
	return &Store[P]{pool: pool, spec: spec, cols: "telegram_id, is_owner, " + strings.Join(spec.Cols, ", ")}
}

func (s *Store[P]) scan(r pgx.Row) (admins.Admin[P], error) {
	var a admins.Admin[P]
	dst := append([]any{&a.TelegramID, &a.IsOwner}, s.spec.Ptrs(&a.Perms)...)
	err := r.Scan(dst...)
	return a, err
}

// placeholders is "$first, $first+1, …" for n values.
func placeholders(first, n int) string {
	out := make([]string, n)
	for i := range out {
		out[i] = "$" + strconv.Itoa(first+i)
	}
	return strings.Join(out, ", ")
}

// assignments is "col = $first, …" for the permission columns.
func (s *Store[P]) assignments(first int) string {
	out := make([]string, len(s.spec.Cols))
	for i, c := range s.spec.Cols {
		out[i] = c + " = $" + strconv.Itoa(first+i)
	}
	return strings.Join(out, ", ")
}

// EnsureOwner makes id the owner with every permission (idempotent).
func (s *Store[P]) EnsureOwner(ctx context.Context, id int64) error {
	n := len(s.spec.Cols)
	cols := `insert into admins (telegram_id, is_owner, ` + strings.Join(s.spec.Cols, ", ") + `)`
	q := cols + ` values ($1, true, ` + placeholders(2, n) + `)`
	if s.spec.OneOwner {
		q = cols + ` select $1::bigint, true, ` + placeholders(2, n) +
			` where not exists (select 1 from admins where is_owner and telegram_id <> $1)`
	}
	q += ` on conflict (instance_id, telegram_id) do update set is_owner = true, ` + s.assignments(2)
	_, err := s.pool.Exec(ctx, q, append([]any{id}, s.spec.Vals(s.spec.Full)...)...)
	return pgstore.Wrap("ensure owner", err)
}

// Admin returns one admin or pgstore.ErrNotFound.
func (s *Store[P]) Admin(ctx context.Context, id int64) (admins.Admin[P], error) {
	a, err := s.scan(s.pool.QueryRow(ctx, `select `+s.cols+` from admins where telegram_id = $1`, id))
	return a, pgstore.Wrap("admin", err)
}

// IsAdmin reports whether id is an admin of this bot.
func (s *Store[P]) IsAdmin(ctx context.Context, id int64) (bool, error) {
	_, err := s.Admin(ctx, id)
	if errors.Is(err, pgstore.ErrNotFound) {
		return false, nil
	}
	return err == nil, err
}

// List returns the admins, owner first.
func (s *Store[P]) List(ctx context.Context) ([]admins.Admin[P], error) {
	rows, err := s.pool.Query(ctx, `select `+s.cols+` from admins order by is_owner desc, created_at, telegram_id`)
	if err != nil {
		return nil, pgstore.Wrap("admins", err)
	}
	return s.collect(rows, "admins")
}

func (s *Store[P]) collect(rows pgx.Rows, op string) ([]admins.Admin[P], error) {
	defer rows.Close()
	var out []admins.Admin[P]
	for rows.Next() {
		a, err := s.scan(rows)
		if err != nil {
			return nil, pgstore.Wrap(op, err)
		}
		out = append(out, a)
	}
	return out, pgstore.Wrap(op, rows.Err())
}

// Change lets actor set target to perms, or remove target when perms is nil,
// under the product's rules, in one transaction on locked rows (see
// admins.Change).
func (s *Store[P]) Change(ctx context.Context, actorID, targetID int64, perms *P) (admins.Admin[P], error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return admins.Admin[P]{}, pgstore.Wrap("change admin", err)
	}
	return admins.Change[P](ctx, s.spec.Rules, &txn[P]{Tx: tx, s: s}, actorID, targetID, perms)
}

// txn is the admins table inside one pgx transaction, for admins.Change.
type txn[P admins.Perms] struct {
	pgx.Tx
	s *Store[P]
}

// Lock implements admins.Tx: both rows FOR UPDATE, in id order so two
// concurrent changes cannot deadlock.
func (t *txn[P]) Lock(ctx context.Context, ids []int64) ([]admins.Admin[P], error) {
	rows, err := t.Query(ctx, `select `+t.s.cols+` from admins where telegram_id = any($1) order by telegram_id for update`, ids)
	if err != nil {
		return nil, pgstore.Wrap("lock admins", err)
	}
	return t.s.collect(rows, "lock admins")
}

// Delete implements admins.Tx.
func (t *txn[P]) Delete(ctx context.Context, id int64) error {
	_, err := t.Exec(ctx, `delete from admins where telegram_id = $1`, id)
	return pgstore.Wrap("delete admin", err)
}

// Put implements admins.Tx.
func (t *txn[P]) Put(ctx context.Context, id int64, p P, addedBy int64) (admins.Admin[P], error) {
	n := len(t.s.spec.Cols)
	q := `insert into admins (telegram_id, ` + strings.Join(t.s.spec.Cols, ", ") + `, added_by)
		values ($1, ` + placeholders(2, n) + `, $` + strconv.Itoa(n+2) + `)
		on conflict (instance_id, telegram_id) do update set ` + t.s.assignments(2) + `
		returning ` + t.s.cols
	args := append(append([]any{id}, t.s.spec.Vals(p)...), addedBy)
	a, err := t.s.scan(t.QueryRow(ctx, q, args...))
	return a, pgstore.Wrap("put admin", err)
}

// Commit implements admins.Tx.
func (t *txn[P]) Commit(ctx context.Context) error {
	return pgstore.Wrap("commit admin change", t.Tx.Commit(ctx))
}

// Rollback implements admins.Tx.
func (t *txn[P]) Rollback(ctx context.Context) error { return t.Tx.Rollback(ctx) }
