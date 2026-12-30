package payments

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mrjvadi/products/kit/pgstore"
)

// canPay are the states money can settle a payment from.
func canPay(s State) bool { return s != Paid && s != Refunded }

// record moves the product's row, then ours.
func (e *Engine) record(ctx context.Context, tx pgx.Tx, d *detail, was State) error {
	_, err := e.c.Orders.Record(ctx, tx, d.Payment, was)
	if errors.Is(err, pgstore.ErrConflict) || unique(err) {
		return ErrDuplicate
	}
	if err != nil {
		return err
	}
	err = e.saveDecision(ctx, tx, *d)
	if unique(err) {
		return ErrDuplicate
	}
	return err
}

// confirm settles a locked payment. Every path to paid goes through here.
func (e *Engine) confirm(ctx context.Context, tx pgx.Tx, d *detail, by int64, note string) error {
	if !canPay(d.State) {
		return ErrState
	}
	was := d.State
	d.Lapsed = d.Lapsed || was == Failed
	d.State, d.DecidedBy, d.DecidedAt = Paid, by, e.now()
	d.HeldReason, d.NextAsk, d.AutoAt = "", time.Time{}, time.Time{}
	if _, err := e.c.Orders.Record(ctx, tx, d.Payment, was); err != nil {
		if errors.Is(err, pgstore.ErrConflict) || unique(err) {
			return ErrDuplicate
		}
		return err
	}
	late, err := e.c.Orders.Settle(ctx, tx, d.Payment)
	if err != nil {
		return err
	}
	d.Late = late
	if err := e.saveDecision(ctx, tx, *d); err != nil {
		if unique(err) {
			return ErrDuplicate
		}
		return err
	}
	return e.event(ctx, tx, d.ID, EventApproved, by, note)
}

// decide moves a locked payment to a state that settles nothing.
func (e *Engine) decide(ctx context.Context, tx pgx.Tx, d *detail, to State, by int64, event, note string) error {
	was := d.State
	d.State, d.DecidedBy, d.DecidedAt = to, by, e.now()
	d.NextAsk, d.AutoAt = time.Time{}, time.Time{}
	if to == Held {
		d.HeldReason = note
	}
	if err := e.record(ctx, tx, d, was); err != nil {
		return err
	}
	return e.event(ctx, tx, d.ID, event, by, note)
}

func (e *Engine) closeTx(ctx context.Context, tx pgx.Tx, d *detail, by int64) error {
	return e.decide(ctx, tx, d, Failed, by, EventFailed, "")
}

// hold sets a payment aside for the owner.
func (e *Engine) hold(ctx context.Context, tx pgx.Tx, d *detail, reason string) error {
	if d.State == Held || d.State == Paid || d.State == Refunded {
		return nil
	}
	return e.decide(ctx, tx, d, Held, 0, EventHeld, reason)
}

// change runs one decision on a locked payment. changed is false when it had
// already been made.
func (e *Engine) change(ctx context.Context, id int64, f func(pgx.Tx, *detail) (bool, error)) (Payment, bool, error) {
	var d detail
	var changed bool
	err := e.inTx(ctx, func(tx pgx.Tx) error {
		var err error
		if d, err = e.lockDetail(ctx, tx, id); err != nil {
			return err
		}
		changed, err = f(tx, &d)
		return err
	})
	if err != nil {
		return Payment{}, false, err
	}
	return d.Payment, changed, nil
}

// Approve is an admin accepting a payment that waits or is held. A second
// approval changes nothing.
func (e *Engine) Approve(ctx context.Context, id, by int64) (Payment, bool, error) {
	p, changed, err := e.change(ctx, id, func(tx pgx.Tx, d *detail) (bool, error) {
		switch d.State {
		case Paid:
			return false, nil
		case Review, Held:
			return true, e.confirm(ctx, tx, d, by, "admin")
		}
		return false, ErrState
	})
	if changed {
		e.after(ctx, p, by)
	}
	return p, changed, err
}

// Reject is an admin refusing a payment; its receipt can be used again.
func (e *Engine) Reject(ctx context.Context, id, by int64) (Payment, bool, error) {
	p, changed, err := e.change(ctx, id, func(tx pgx.Tx, d *detail) (bool, error) {
		switch d.State {
		case Rejected:
			return false, nil
		case Open, Review, Held:
			return true, e.decide(ctx, tx, d, Rejected, by, EventRejected, "")
		}
		return false, ErrState
	})
	if changed {
		e.after(ctx, p, by)
	}
	return p, changed, err
}

// Close ends an unpaid payment (an order that expired, a code to be freed, an
// invoice that could not be sent). Proof or money can still reopen it.
func (e *Engine) Close(ctx context.Context, id, by int64) (Payment, bool, error) {
	return e.change(ctx, id, func(tx pgx.Tx, d *detail) (bool, error) {
		switch d.State {
		case Failed:
			return false, nil
		case Open:
			return true, e.closeTx(ctx, tx, d, by)
		}
		return false, ErrState
	})
}

// MarkRefunded records, in the product's own refund transaction, that a paid
// payment was given back. The product has already changed its rows and moved
// the money.
func (e *Engine) MarkRefunded(ctx context.Context, tx pgx.Tx, id, by int64) error {
	d, err := e.lockDetail(ctx, tx, id)
	if errors.Is(err, ErrNotFound) || err == nil && d.State == Refunded {
		return nil // a payment older than the engine, or done
	}
	if err != nil {
		return err
	}
	if d.State != Paid {
		return ErrState
	}
	d.State, d.DecidedBy, d.DecidedAt = Refunded, by, e.now()
	if err := e.saveDecision(ctx, tx, d); err != nil {
		return err
	}
	return e.event(ctx, tx, id, EventRefunded, by, "")
}

// Refund gives a paid payment back: do moves the money (the wallet, Telegram
// Stars) in the same transaction, and the product's row follows.
func (e *Engine) Refund(ctx context.Context, id, by int64, do func(context.Context, pgx.Tx, Payment) error) (Payment, bool, error) {
	return e.change(ctx, id, func(tx pgx.Tx, d *detail) (bool, error) {
		switch d.State {
		case Refunded:
			return false, nil
		case Paid:
		default:
			return false, ErrState
		}
		if err := do(ctx, tx, d.Payment); err != nil {
			return false, err
		}
		return true, e.decide(ctx, tx, d, Refunded, by, EventRefunded, "")
	})
}

// after runs what follows a committed decision. A paid payment is handed to
// the product at least once: it is marked only when Paid returned.
func (e *Engine) after(ctx context.Context, p Payment, by int64) {
	if p.State == Paid {
		e.c.Orders.Paid(ctx, p)
		if p.ID > 0 {
			if _, err := e.c.DB.Exec(ctx, `update pay_details set done_at = $2 where payment_id = $1`, p.ID, e.now()); err != nil {
				e.c.Log.Warn("payments: mark delivered", "payment", p.ID, "err", err)
			}
		}
	}
	if e.c.Events != nil && p.Kind != KindWallet {
		if p.State == Held {
			e.c.Events.Held(ctx, p)
		} else {
			e.c.Events.Decided(ctx, p, by)
		}
	}
}
