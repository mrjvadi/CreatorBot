package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// Request states.
const (
	StatePending = "pending"
	StateDone    = "done"
	StateFailed  = "failed"
	StateLost    = "lost"
)

// Request is what is kept about an idempotency key.
type Request struct {
	Instance    string
	Key         string
	Payer       string
	Fingerprint []byte
	State       string
}

// Lookup reads a key.
func (s *Store) Lookup(ctx context.Context, instance, key string) (Request, error) {
	r := Request{Instance: instance, Key: key}
	err := s.pool.QueryRow(ctx, `select payer, fingerprint, state from requests where instance=$1 and key=$2`,
		instance, key).Scan(&r.Payer, &r.Fingerprint, &r.State)
	return r, wrap("lookup", err)
}

// Claim is a key about to be sent upstream, with its largest possible price and
// cost, and the limits it must fit in.
type Claim struct {
	Instance, Key, Payer, Model string
	Fingerprint                 []byte
	Price, Cost                 int64
	Rate, MarkupBP              int64
	Now                         time.Time
	// HoldAfter excludes holds opened before it: they are due to be captured.
	HoldAfter  time.Time
	PerMinute  int64
	Ceiling    int64
	DailyLimit int64 // 0 means none
}

// Claim reserves a key, a place in every limit and room in one of the payer's
// holds, all or nothing. It is what makes concurrent calls unable to pass a
// limit or a hold.
func (s *Store) Claim(ctx context.Context, c Claim) error {
	return s.inTx(ctx, "claim", func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `select pg_advisory_xact_lock(hashtextextended($1, 0))`, "aigate:"+c.Payer); err != nil {
			return err
		}
		for _, step := range []func(context.Context, pgx.Tx, Claim) error{insertRequest, countMinute, spendDay, spendPayerDay, reserveHold} {
			if err := step(ctx, tx, c); err != nil {
				return err
			}
		}
		return nil
	})
}

func insertRequest(ctx context.Context, tx pgx.Tx, c Claim) error {
	tag, err := tx.Exec(ctx, `insert into requests (instance, key, payer, fingerprint, day, reserved_price,
		reserved_cost, hold_id, model, rate_nusd, markup_bp, created_at)
		values ($1,$2,$3,$4,$5,$6,$7,'',$8,$9,$10,$11) on conflict (instance, key) do nothing`,
		c.Instance, c.Key, c.Payer, c.Fingerprint, day(c.Now), c.Price, c.Cost, c.Model, c.Rate, c.MarkupBP, c.Now)
	return must(tag.RowsAffected(), err, ErrKeyExists)
}

func countMinute(ctx context.Context, tx pgx.Tx, c Claim) error {
	tag, err := tx.Exec(ctx, `insert into minute_count (instance, minute, n) values ($1, $2, 1)
		on conflict (instance, minute) do update set n = minute_count.n + 1 where minute_count.n < $3`,
		c.Instance, c.Now.UTC().Truncate(time.Minute), c.PerMinute)
	return must(tag.RowsAffected(), err, ErrRateLimited)
}

func spendDay(ctx context.Context, tx pgx.Tx, c Claim) error {
	if _, err := tx.Exec(ctx, `insert into day_spend (day) values ($1) on conflict do nothing`, day(c.Now)); err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, `update day_spend set cost_nusd = cost_nusd + $2::bigint
		where day = $1 and $3::bigint > 0 and cost_nusd <= $3::bigint - $2::bigint`, day(c.Now), c.Cost, c.Ceiling)
	return must(tag.RowsAffected(), err, ErrCeiling)
}

func spendPayerDay(ctx context.Context, tx pgx.Tx, c Claim) error {
	if _, err := tx.Exec(ctx, `insert into payer_day (payer, day) values ($1, $2) on conflict do nothing`,
		c.Payer, day(c.Now)); err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, `update payer_day set price = price + $3::bigint
		where payer = $1 and day = $2 and ($4::bigint = 0 or price <= $4::bigint - $3::bigint)`,
		c.Payer, day(c.Now), c.Price, c.DailyLimit)
	return must(tag.RowsAffected(), err, ErrDailyLimit)
}

func reserveHold(ctx context.Context, tx pgx.Tx, c Claim) error {
	var id string
	err := tx.QueryRow(ctx, `select id from holds where payer = $1 and state = 'open' and opened_at > $2
		and amount - used - reserved >= $3 order by opened_at limit 1 for update`,
		c.Payer, c.HoldAfter, c.Price).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNoHold
	}
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `update holds set reserved = reserved + $2 where id = $1`, id, c.Price); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `update requests set hold_id = $3 where instance = $1 and key = $2`, c.Instance, c.Key, id)
	return err
}

func must(rows int64, err, none error) error {
	if err == nil && rows == 0 {
		return none
	}
	return err
}

// day is the UTC date a moment counts towards.
func day(t time.Time) time.Time { return t.UTC().Truncate(24 * time.Hour) }
