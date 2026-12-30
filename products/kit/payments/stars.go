package payments

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
)

// StarsPayload is the invoice payload of a Stars payment.
func StarsPayload(id int64) string { return "pay:" + strconv.FormatInt(id, 10) }

func (e *Engine) starsPayment(ctx context.Context, from int64, payload string) (detail, error) {
	rest, ok := strings.CutPrefix(payload, "pay:")
	id, err := strconv.ParseInt(rest, 10, 64)
	if !ok || err != nil || id <= 0 {
		return detail{}, ErrNotFound
	}
	d, err := e.detail(ctx, id)
	if err != nil {
		return detail{}, err
	}
	if d.User != from || d.Kind != KindStars {
		return detail{}, ErrNotFound
	}
	return d, nil
}

// PreCheckout answers Telegram's «may this Stars payment go ahead?»: yes only
// for the payer's own open payment, at the amount asked, for an order that is
// still open at that price.
func (e *Engine) PreCheckout(ctx context.Context, from int64, currency string, total int64, payload string) bool {
	d, err := e.starsPayment(ctx, from, payload)
	if err != nil || currency != "XTR" || total != d.Asked || d.State != Open {
		return false
	}
	ok := false
	_ = e.tx(ctx, func(tx pgx.Tx) error {
		due, err := e.c.Orders.Payable(ctx, tx, d.Order, d.User)
		ok = err == nil && due.Amount == d.Price
		return errRollback
	})
	return ok
}

// StarsPaid settles what Telegram says was paid. It is idempotent per charge;
// money that matches nothing is ErrNotFound, and the bot must tell the admins
// (the stars are theirs to refund).
func (e *Engine) StarsPaid(ctx context.Context, from int64, currency string, total int64, payload, charge string) (Payment, bool, error) {
	d, err := e.starsPayment(ctx, from, payload)
	if err != nil {
		return Payment{}, false, err
	}
	if currency != "XTR" || total != d.Asked || charge == "" {
		return Payment{}, false, fmt.Errorf("%w: the stars do not match the payment", ErrNotFound)
	}
	p, changed, err := e.change(ctx, d.ID, func(tx pgx.Tx, d *detail) (bool, error) {
		if d.State == Paid || d.State == Refunded {
			if d.Reference != charge {
				return false, ErrState // a second charge of a paid payment: the admins refund it
			}
			return false, nil
		}
		d.Reference = charge
		return true, e.confirm(ctx, tx, d, 0, "stars")
	})
	if changed {
		e.after(ctx, p, 0)
	}
	return p, changed, err
}
