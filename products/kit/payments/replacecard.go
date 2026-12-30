package payments

import (
	"context"
	"errors"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/mrjvadi/products/kit/payments/card"
)

// ReplaceCard takes in the card a bot's earlier version was given in its own
// settings: that card is put first and on, the one it replaced is switched off,
// and the owner's other cards stay as they are. Like SetSingleCard it keeps a
// text that is no 16 digit card.
func (e *Engine) ReplaceCard(ctx context.Context, replaced, number, holder string) error {
	number, holder = cardText(number), cut(strings.TrimSpace(holder), 64)
	if number == "" {
		return invalid("no card number")
	}
	if _, err := e.Method(ctx, KindCard); errors.Is(err, ErrNotFound) {
		return e.SetSingleCard(ctx, number, holder)
	} else if err != nil {
		return err
	}
	return e.inTx(ctx, func(tx pgx.Tx) error {
		m, err := e.methodBy(ctx, tx, `kind = $1 for update`, KindCard)
		if err != nil {
			return err
		}
		if old := cardText(replaced); old != "" && old != number {
			if _, err := tx.Exec(ctx, `update pay_cards set enabled = false where method_id = $1 and number = $2`, m.ID, old); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, `insert into pay_cards as c (method_id, number, holder, enabled, position)
			values ($1, $2, $3, true, (select coalesce(min(position), 1) - 1 from pay_cards where method_id = $1))
			on conflict (instance_id, method_id, number) do update set holder = excluded.holder, enabled = true,
				position = excluded.position`, m.ID, number, holder); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `update pay_methods set enabled = true, version = version + 1 where id = $1`, m.ID)
		return err
	})
}

// cardText is a card number as it is stored.
func cardText(number string) string {
	number = strings.TrimSpace(number)
	if n, err := card.Parse(number); err == nil {
		number = n
	}
	return cut(number, 64)
}
