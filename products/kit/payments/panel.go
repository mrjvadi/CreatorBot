package payments

import (
	"context"

	"github.com/jackc/pgx/v5"
)

// Code is the tracking code of a payment; "" for none.
func (e *Engine) Code(payment int64) string { return e.c.Codes.Code(payment) }

// PaymentByCode is the payment of a typed tracking code. A row number is never
// accepted: nobody is shown one, and a code can be all digits, so reading it as
// a number could settle somebody else's payment.
func (e *Engine) PaymentByCode(code string) (int64, bool) { return e.c.Codes.Row(code) }

// OrderCards puts the cards in the order of ids, for the owner's list; a card
// left out stays after them.
func (e *Engine) OrderCards(ctx context.Context, ids []int64) error {
	return e.inTx(ctx, func(tx pgx.Tx) error {
		m, err := e.methodBy(ctx, tx, `kind = $1 for update`, KindCard)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `update pay_cards set position = position + $2 where method_id = $1`, m.ID, len(ids)+1); err != nil {
			return err
		}
		for i, id := range ids {
			if _, err := tx.Exec(ctx, `update pay_cards set position = $3 where method_id = $1 and id = $2`, m.ID, id, i+1); err != nil {
				return err
			}
		}
		return nil
	})
}
