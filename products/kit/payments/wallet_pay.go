package payments

import (
	"context"

	"github.com/jackc/pgx/v5"

	"github.com/mrjvadi/products/kit/wallet"
)

// PayFromWallet pays an order from the balance in one transaction. A balance
// that cannot cover it is wallet.ErrInsufficient and nothing changes.
func (e *Engine) PayFromWallet(ctx context.Context, order string, user int64) (Payment, error) {
	var p Payment
	err := e.inTx(ctx, func(tx pgx.Tx) error {
		due, m, _, _, err := e.prepare(ctx, tx, order, user, KindWallet)
		if err != nil {
			return err
		}
		d := e.newDetail(order, user, m, due, due.Amount, due.Currency)
		d.State, d.DecidedAt = Paid, e.now()
		id, err := e.c.Orders.Record(ctx, tx, d.Payment, "")
		if err != nil {
			return err
		}
		d.ID, d.Code = id, e.c.Codes.Code(id)
		if due.Amount > 0 {
			if _, _, err := wallet.Apply(ctx, tx, wallet.Move{User: user, Currency: due.Currency, Delta: -due.Amount,
				Reason: wallet.ReasonPurchase, PaymentID: id, Ref: "order:" + order}); err != nil {
				return err
			}
		}
		late, err := e.c.Orders.Settle(ctx, tx, d.Payment)
		if err != nil {
			return err
		}
		if late {
			return ErrClosed // the balance stays: nothing was bought
		}
		p = d.Payment
		if id == 0 {
			return nil // the product keeps the ledger row as its record
		}
		if err := e.insertDetail(ctx, tx, d); err != nil {
			return err
		}
		return e.event(ctx, tx, id, EventApproved, user, KindWallet)
	})
	if err != nil {
		return Payment{}, err
	}
	e.after(ctx, p, p.User)
	return p, nil
}
