package payments

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mrjvadi/products/kit/paymsg"
)

var hashRe = regexp.MustCompile(`^[A-Za-z0-9+/=_-]{16,128}$`)

// takesProof: open, or closed by the system with nothing sent for it yet.
func takesProof(d detail) bool {
	return d.Reference == "" && (d.State == Open || d.State == Failed && d.DecidedBy == 0)
}

// SubmitReceipt attaches a receipt photo (or image document) to the payer's
// card payment. The same picture used by another live payment is ErrDuplicate.
func (e *Engine) SubmitReceipt(ctx context.Context, id, user int64, fileID, uniqueID, kind string) (Payment, error) {
	if fileID == "" || uniqueID == "" || (kind != "photo" && kind != "document") {
		return Payment{}, invalid("the receipt looks wrong")
	}
	return e.submit(ctx, id, user, []string{KindCard}, func(d *detail) {
		d.Reference, d.ReceiptFile, d.ReceiptKind = paymsg.RefPrefix+uniqueID, fileID, kind
	})
}

// SubmitHash attaches the transaction hash of a crypto transfer.
func (e *Engine) SubmitHash(ctx context.Context, id, user int64, hash string) (Payment, error) {
	hash = strings.TrimSpace(hash)
	if !hashRe.MatchString(hash) {
		return Payment{}, invalid("the transaction hash looks wrong")
	}
	return e.submit(ctx, id, user, []string{KindTON, KindTRON}, func(d *detail) { d.Reference = hash })
}

func (e *Engine) submit(ctx context.Context, id, user int64, kinds []string, set func(*detail)) (Payment, error) {
	p, _, err := e.change(ctx, id, func(tx pgx.Tx, d *detail) (bool, error) {
		if d.User != user || d.Kind != kinds[0] && d.Kind != kinds[len(kinds)-1] {
			return false, ErrNotFound
		}
		if !takesProof(*d) {
			return false, ErrState
		}
		was := d.State
		d.Lapsed = d.Lapsed || was == Failed
		d.State, d.DecidedAt = Review, time.Time{}
		set(d)
		var err error
		if d.AutoAt, err = e.autoAt(ctx, tx, *d); err != nil {
			return false, err
		}
		if err := e.record(ctx, tx, d, was); err != nil {
			return false, err
		}
		return true, e.event(ctx, tx, d.ID, EventReceipt, user, "")
	})
	if err != nil {
		return Payment{}, err
	}
	if e.c.Events != nil {
		e.c.Events.Submitted(ctx, p)
	}
	return p, nil
}

// autoAt is when a receipt approves itself; zero: an admin decides. Never for
// a blocked payer or a picture that any other payment has carried.
func (e *Engine) autoAt(ctx context.Context, tx pgx.Tx, d detail) (time.Time, error) {
	if d.Kind != KindCard || d.ReceiptFile == "" || !e.on(ctx, FeatureAuto) {
		return time.Time{}, nil
	}
	m, err := e.methodBy(ctx, tx, `id = $1`, d.MethodID)
	if errors.Is(err, ErrNotFound) || err == nil && (m.AutoApproveMinutes == 0 || !m.Enabled) {
		return time.Time{}, nil
	}
	if err != nil {
		return time.Time{}, err
	}
	ok, err := allowed(ctx, tx, m.ID, d.User)
	if err != nil || !ok {
		return time.Time{}, err
	}
	var seen bool
	err = tx.QueryRow(ctx, `select exists (select 1 from pay_details where reference = $1 and payment_id <> $2)`,
		d.Reference, d.ID).Scan(&seen)
	if err != nil || seen {
		return time.Time{}, err
	}
	return e.now().Add(time.Duration(m.AutoApproveMinutes) * time.Minute), nil
}

// approveDue approves a receipt whose time has come, after asking everything
// again: the switch, the method, the payer and the order.
func (e *Engine) approveDue(ctx context.Context, id int64) error {
	p, changed, err := e.change(ctx, id, func(tx pgx.Tx, d *detail) (bool, error) {
		if d.State != Review || d.AutoAt.IsZero() || d.AutoAt.After(e.now()) {
			return false, nil
		}
		ok, err := e.stillDue(ctx, tx, *d)
		if err != nil {
			return false, err
		}
		if ok {
			return true, e.confirm(ctx, tx, d, 0, "auto")
		}
		_, err = tx.Exec(ctx, `update pay_details set auto_at = null where payment_id = $1`, d.ID)
		return false, err
	})
	if changed {
		e.after(ctx, p, 0)
	}
	if err != nil {
		// whatever refused it, it is an admin's to decide now
		if _, e2 := e.c.DB.Exec(ctx, `update pay_details set auto_at = null where payment_id = $1`, id); e2 != nil {
			e.c.Log.Warn("payments: leave a receipt to an admin", "payment", id, "err", e2)
		}
	}
	return err
}

// stillDue says whether a receipt may still be approved by itself.
func (e *Engine) stillDue(ctx context.Context, tx pgx.Tx, d detail) (bool, error) {
	at, err := e.autoAt(ctx, tx, d)
	if err != nil || at.IsZero() {
		return false, err
	}
	due, err := e.c.Orders.Payable(ctx, tx, d.Order, d.User)
	if errors.Is(err, ErrClosed) {
		return false, nil
	}
	return err == nil && due.Amount == d.Price && due.Currency == d.Currency, err
}

const unproven = `user_id = $1 and kind in ('card', 'ton', 'tron') and reference = ''
	and (state = 'open' or (state = 'failed' and decided_by = 0))`

// AwaitingProof is the payer's newest payment since that time that a picture
// or hash sent out of the blue could belong to.
func (e *Engine) AwaitingProof(ctx context.Context, user int64, since time.Time) (Payment, error) {
	d, err := e.scanDetail(e.c.DB.QueryRow(ctx, `select `+detailCols+` from pay_details where `+unproven+`
		and not declined and created_at >= $2 order by payment_id desc limit 1`, user, since))
	return d.Payment, err
}

// DeclineProof records that what was sent was not a receipt: the payments
// open now are not asked about again.
func (e *Engine) DeclineProof(ctx context.Context, user int64) error {
	_, err := e.c.DB.Exec(ctx, `update pay_details set declined = true where `+unproven, user)
	return err
}

// AskProofAgain undoes DeclineProof.
func (e *Engine) AskProofAgain(ctx context.Context, user int64) error {
	_, err := e.c.DB.Exec(ctx, `update pay_details set declined = false where declined and user_id = $1`, user)
	return err
}
