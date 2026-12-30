package payments

import (
	"context"
	"errors"
	"time"
)

const (
	batch       = 50
	undelivered = time.Minute
	// DepositDays is how long a bank SMS is kept.
	DepositDays = 90
)

func (e *Engine) ids(ctx context.Context, query string, args ...any) []int64 {
	rows, err := e.c.DB.Query(ctx, query, args...)
	if err != nil {
		e.c.Log.Warn("payments: list work", "err", err)
		return nil
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			e.c.Log.Warn("payments: list work", "err", err)
			return nil
		}
		out = append(out, id)
	}
	return out
}

// Tick does the due work: asks the gateways, approves the receipts whose time
// came, hands undelivered paid orders to the product again and drops old SMS.
// Call it every few tens of seconds; any number of processes may, and the
// schedule lives in the database, so a restart loses nothing.
func (e *Engine) Tick(ctx context.Context) {
	now := e.now()
	for _, id := range e.ids(ctx, `select payment_id from pay_details where next_ask_at <= $1 and state not in ('paid', 'refunded')
		order by next_ask_at limit $2`, now, batch) {
		if _, err := e.check(ctx, id, nil, true); err != nil && !errors.Is(err, ErrDecided) {
			e.c.Log.Warn("payments: ask", "payment", id, "err", err)
		}
	}
	for _, id := range e.ids(ctx, `select payment_id from pay_details where state = 'review' and auto_at <= $1
		order by auto_at limit $2`, now, batch) {
		if err := e.approveDue(ctx, id); err != nil {
			e.c.Log.Warn("payments: auto approve", "payment", id, "err", err)
		}
	}
	for _, id := range e.ids(ctx, `select payment_id from pay_details where state = 'paid' and done_at is null
		and decided_at < $1 order by payment_id limit $2`, now.Add(-undelivered), batch) {
		if d, err := e.detail(ctx, id); err == nil {
			e.after(ctx, d.Payment, d.DecidedBy)
		}
	}
	if _, err := e.c.DB.Exec(ctx, `delete from pay_deposits where created_at < $1`, now.AddDate(0, 0, -DepositDays)); err != nil {
		e.c.Log.Warn("payments: drop old deposits", "err", err)
	}
}
