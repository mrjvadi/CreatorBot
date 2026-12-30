package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// Ledger kinds.
const (
	KindCharge = "charge"
	KindLost   = "lost"
)

// Settlement ends a pending request.
type Settlement struct {
	Instance, Key string
	// Kind is KindCharge, KindLost, or "" for a failure that cost nothing.
	Kind string
	// Price is billed for a charge, never more than was reserved.
	Price int64
	// Cost is the upstream spend; CostUnknown counts the reserved maximum.
	Cost          int64
	CostUnknown   bool
	Upstream      string
	UpstreamModel string
	InputTokens   int64
	OutputTokens  int64
	Now           time.Time
}

type pending struct {
	payer, hold, model string
	day                time.Time
	price, cost        int64 // reserved
	rate, markup       int64
	billed, spent      int64 // what happened
}

// Settle moves a pending request to its end: one ledger row when money was
// spent, the hold's reservation turned into what was used, and the counters
// corrected. It happens at most once per key and returns the price billed.
func (s *Store) Settle(ctx context.Context, v Settlement) (int64, error) {
	var billed int64
	err := s.inTx(ctx, "settle", func(tx pgx.Tx) error {
		p, err := takePending(ctx, tx, v)
		if err != nil {
			return err
		}
		billed = p.billed
		if v.Kind != "" {
			if err := appendLedger(ctx, tx, v, p); err != nil {
				return err
			}
		}
		return correct(ctx, tx, p)
	})
	return billed, err
}

func takePending(ctx context.Context, tx pgx.Tx, v Settlement) (pending, error) {
	var p pending
	state := map[string]string{KindCharge: StateDone, KindLost: StateLost, "": StateFailed}[v.Kind]
	err := tx.QueryRow(ctx, `update requests set state = $3 where instance = $1 and key = $2 and state = 'pending'
		returning payer, hold_id, model, day, reserved_price, reserved_cost, rate_nusd, markup_bp`,
		v.Instance, v.Key, state).Scan(&p.payer, &p.hold, &p.model, &p.day, &p.price, &p.cost, &p.rate, &p.markup)
	if errors.Is(err, pgx.ErrNoRows) {
		return p, ErrNotPending
	}
	switch {
	case v.Kind == "":
	case v.CostUnknown:
		p.spent = p.cost
	default:
		p.spent = v.Cost
	}
	if v.Kind == KindCharge {
		p.billed = min(max(v.Price, 0), p.price)
	}
	return p, err
}

func appendLedger(ctx context.Context, tx pgx.Tx, v Settlement, p pending) error {
	_, err := tx.Exec(ctx, `insert into ledger (instance, key, payer, kind, model, upstream, upstream_model,
		input_tokens, output_tokens, cost_nusd, rate_nusd, markup_bp, price, hold_id, day, created_at)
		values ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16)`,
		v.Instance, v.Key, p.payer, v.Kind, p.model, v.Upstream, v.UpstreamModel, v.InputTokens, v.OutputTokens,
		p.spent, p.rate, p.markup, p.billed, p.hold, p.day, v.Now)
	return err
}

// correct replaces the reservation with what happened, locking in the same
// order as Claim.
func correct(ctx context.Context, tx pgx.Tx, p pending) error {
	if _, err := tx.Exec(ctx, `update day_spend set cost_nusd = greatest(cost_nusd + $2, 0) where day = $1`,
		p.day, p.spent-p.cost); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `update payer_day set price = greatest(price + $3, 0) where payer = $1 and day = $2`,
		p.payer, p.day, p.billed-p.price); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `update holds set reserved = reserved - $2, used = used + $3 where id = $1`,
		p.hold, p.price, p.billed)
	return err
}

// StalePending lists keys claimed before a moment and never settled: their
// process died.
func (s *Store) StalePending(ctx context.Context, before time.Time) ([]Request, error) {
	rows, err := s.pool.Query(ctx, `select instance, key from requests
		where state = 'pending' and created_at < $1 order by created_at limit 500`, before)
	if err != nil {
		return nil, wrap("stale pending", err)
	}
	defer rows.Close()
	var out []Request
	for rows.Next() {
		var r Request
		if err := rows.Scan(&r.Instance, &r.Key); err != nil {
			return nil, wrap("stale pending", err)
		}
		out = append(out, r)
	}
	return out, wrap("stale pending", rows.Err())
}

// Prune drops old minute counters. Keys and the ledger are kept: a key must
// stay claimed for as long as anyone may repeat it.
func (s *Store) Prune(ctx context.Context, before time.Time) error {
	_, err := s.pool.Exec(ctx, `delete from minute_count where minute < $1`, before)
	return wrap("prune", err)
}
