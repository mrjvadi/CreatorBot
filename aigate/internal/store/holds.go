package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

// Hold is aigate's side of one wallet hold.
type Hold struct {
	ID     string
	Payer  string
	Amount int64
	// Used is the sum of the charges taken from it.
	Used int64
}

// StartHold records a hold before the wallet is asked for it, so that a crash
// leaves something to clean up.
func (s *Store) StartHold(ctx context.Context, h Hold, now time.Time) error {
	_, err := s.pool.Exec(ctx, `insert into holds (id, payer, amount, state, opened_at) values ($1,$2,$3,'opening',$4)`,
		h.ID, h.Payer, h.Amount, now)
	return wrap("start hold", err)
}

// HoldOpened marks a hold the wallet accepted.
func (s *Store) HoldOpened(ctx context.Context, id string) error {
	return s.fromOpening(ctx, id, "open")
}

// HoldVoid marks a hold the wallet never placed.
func (s *Store) HoldVoid(ctx context.Context, id string) error {
	return s.fromOpening(ctx, id, "void")
}

func (s *Store) fromOpening(ctx context.Context, id, to string) error {
	tag, err := s.pool.Exec(ctx, `update holds set state = $2 where id = $1 and state = 'opening'`, id, to)
	return wrap("hold "+to, must(tag.RowsAffected(), err, ErrNotFound))
}

// HoldClosed records that the wallet captured (or released, for 0) a hold.
func (s *Store) HoldClosed(ctx context.Context, id string, captured int64) error {
	_, err := s.pool.Exec(ctx, `update holds set state = 'closed', captured = $2 where id = $1 and state = 'closing'`,
		id, captured)
	return wrap("hold closed", err)
}

// Due selects which idle holds to close.
type Due struct {
	// Payer limits to one payer; "" means everyone.
	Payer string
	// OpenedBy takes every hold opened at or before it.
	OpenedBy time.Time
	// Room also takes holds with less than this left, whatever their age.
	Room int64
}

// CloseDue marks the due holds, those with no call in flight, as closing, so no
// further call reserves in them, and returns every hold waiting to be closed.
func (s *Store) CloseDue(ctx context.Context, d Due) ([]Hold, error) {
	_, err := s.pool.Exec(ctx, `update holds set state = 'closing' where state = 'open' and reserved = 0
		and ($1 = '' or payer = $1) and (opened_at <= $2 or amount - used < $3)`, d.Payer, d.OpenedBy, d.Room)
	if err != nil {
		return nil, wrap("close due", err)
	}
	return s.holds(ctx, `select id, payer, amount, used from holds where state = 'closing' and ($1 = '' or payer = $1)`, d.Payer)
}

// StaleOpening lists holds started before a moment and never confirmed.
func (s *Store) StaleOpening(ctx context.Context, before time.Time) ([]Hold, error) {
	return s.holds(ctx, `select id, payer, amount, used from holds where state = 'opening' and opened_at < $1`, before)
}

// HasOpenHold reports whether the payer has unspent money held here.
func (s *Store) HasOpenHold(ctx context.Context, payer string) (bool, error) {
	var ok bool
	err := s.pool.QueryRow(ctx, `select exists(select 1 from holds where payer = $1 and state = 'open'
		and amount - used - reserved > 0)`, payer).Scan(&ok)
	return ok, wrap("has open hold", err)
}

func (s *Store) holds(ctx context.Context, q string, arg any) ([]Hold, error) {
	rows, err := s.pool.Query(ctx, q, arg)
	if err != nil {
		return nil, wrap("holds", err)
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByPos[Hold])
	return out, wrap("holds", err)
}
