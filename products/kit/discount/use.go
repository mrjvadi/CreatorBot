package discount

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// Ref names a code: what was typed, or the id of one already selected.
type Ref struct {
	Code string
	ID   int
}

// Quote is what a code makes of an order.
type Quote struct {
	ID   int
	Code string
	Pay  int64
	Off  int64
}

// Lock locks the code's row and checks it against the order: every
// reservation of one code goes through here, one at a time, so the counts stay
// true until tx commits. Follow it with Use in the same transaction.
func (s *Codes) Lock(ctx context.Context, tx pgx.Tx, ref Ref, o Order, now time.Time) (Quote, error) {
	if on, err := s.enabled(ctx, tx); err != nil {
		return Quote{}, err
	} else if !on {
		return Quote{}, ErrNotHere
	}
	var id int
	err := tx.QueryRow(ctx, `select id from discount_codes where ($1::int > 0 and id = $1) or ($1 = 0 and code = $2) for update`,
		ref.ID, NormalizeCode(ref.Code)).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return Quote{}, ErrUnknown
	}
	if err != nil {
		return Quote{}, err
	}
	// a second statement: it sees what was committed while the lock was waited for
	d, err := scan(tx.QueryRow(ctx, `select `+columns+` from discount_codes c where c.id = $1`, id))
	if err != nil {
		return Quote{}, err
	}
	mine := 0
	if d.PerUser > 0 {
		if err := tx.QueryRow(ctx, `select count(*) from discount_uses where code_id = $1 and user_id = $2 and released_at is null`,
			d.ID, o.User).Scan(&mine); err != nil {
			return Quote{}, err
		}
	}
	if err := d.allows(o, mine, now); err != nil {
		return Quote{}, err
	}
	pay, off := d.Apply(o.Base)
	return Quote{ID: d.ID, Code: d.Code, Pay: pay, Off: off}, nil
}

// Use records that the order holds one use of the code.
func (s *Codes) Use(ctx context.Context, tx pgx.Tx, order any, codeID int, user int64) error {
	_, err := tx.Exec(ctx, `insert into discount_uses (order_id, code_id, user_id) values ($1, $2, $3)`, order, codeID, user)
	return err
}

// Release gives an order's use back; a second call changes nothing.
func (s *Codes) Release(ctx context.Context, tx pgx.Tx, order any) error {
	_, err := tx.Exec(ctx, `update discount_uses set released_at = now() where order_id = $1 and released_at is null`, order)
	return err
}

// Retake takes back a released use for an order that was paid after all. The
// code's limits are not checked: the money was asked for at this discount.
func (s *Codes) Retake(ctx context.Context, tx pgx.Tx, order any) error {
	_, err := tx.Exec(ctx, `update discount_uses set released_at = null where order_id = $1 and released_at is not null`, order)
	return err
}

// Quote checks a code against an order without reserving anything: what a
// screen shows. The reservation checks again.
func (s *Codes) Quote(ctx context.Context, ref Ref, o Order, now time.Time) (Quote, error) {
	tx, err := s.c.DB.Begin(ctx)
	if err != nil {
		return Quote{}, s.c.Wrap("quote discount", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q, err := s.Lock(ctx, tx, ref, o, now)
	if err != nil && !IsRefusal(err) {
		return Quote{}, s.c.Wrap("quote discount", err)
	}
	return q, err
}

// Select remembers that the customer applied a code to something they have
// not ordered yet (target names it). Screens read it back with Selected, so
// the code never travels in a button the client could forge.
func (s *Codes) Select(ctx context.Context, user int64, target string, codeID int) error {
	_, err := s.c.DB.Exec(ctx, `insert into discount_selections (user_id, target, code_id) values ($1, $2, $3)
		on conflict (instance_id, user_id, target) do update set code_id = $3, created_at = now()`, user, target, codeID)
	return s.c.Wrap("select discount", err)
}

// Selected is the code the customer applied to target, 0 when none.
func (s *Codes) Selected(ctx context.Context, user int64, target string) (int, error) {
	var id int
	err := s.c.DB.QueryRow(ctx, `select code_id from discount_selections where user_id = $1 and target = $2`, user, target).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, nil
	}
	return id, s.c.Wrap("selected discount", err)
}
