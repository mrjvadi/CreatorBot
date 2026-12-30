package payments

import (
	"context"
	"errors"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/mrjvadi/products/kit/payments/card"
)

// SetSingleCard keeps the card method of a bot whose own settings hold one
// card: that card alone is on, and the method is on while there is a number.
// The bot's text is kept when it is no 16 digit card, so the product's
// pay_cards must allow it. Nothing changes when they agree already.
func (e *Engine) SetSingleCard(ctx context.Context, number, holder string) error {
	number = strings.TrimSpace(number)
	if n, err := card.Parse(number); err == nil {
		number = n
	}
	number, holder = cut(number, 64), cut(strings.TrimSpace(holder), 64)
	return e.inTx(ctx, func(tx pgx.Tx) error {
		m, err := e.methodBy(ctx, tx, `kind = $1 for update`, KindCard)
		if errors.Is(err, ErrNotFound) {
			if number == "" {
				return nil
			}
			if err := tx.QueryRow(ctx, `insert into pay_methods (kind, enabled, public_id, position)
				values ($1, true, $2, (select coalesce(max(position),0)+1 from pay_methods)) returning id`,
				KindCard, token()).Scan(&m.ID); err != nil {
				return err
			}
			m.Enabled = true
		} else if err != nil {
			return err
		}
		if m.Enabled != (number != "") {
			if _, err := tx.Exec(ctx, `update pay_methods set enabled = $2, version = version + 1 where id = $1`, m.ID, number != ""); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, `update pay_cards set enabled = false where method_id = $1 and number <> $2 and enabled`, m.ID, number); err != nil {
			return err
		}
		if number == "" {
			return nil
		}
		_, err = tx.Exec(ctx, `insert into pay_cards as c (method_id, number, holder, enabled, position)
			values ($1, $2, $3, true, 1)
			on conflict (instance_id, method_id, number) do update set holder = excluded.holder, enabled = true
			where c.holder <> excluded.holder or not c.enabled`, m.ID, number, holder)
		return err
	})
}
