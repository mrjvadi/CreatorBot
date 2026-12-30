package payments

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/mrjvadi/products/kit/payments/card"
)

// Adopted is a method a bot already had in its own settings.
type Adopted struct {
	Kind    string
	Enabled bool // what it was: adopting switches nothing on by itself
	Values  map[string]string
	Secrets map[string]string
	Cards   []CardInput
	// KeepOddCards keeps a card number of 12 to 30 digits that is not a 16
	// digit card: a bot that took one before must go on taking it. The
	// product's copy of pay_cards must allow that length.
	KeepOddCards bool
}

// Adopt turns a bot's earlier settings into methods, once per kind: a kind
// that has a method already is left alone, so it may run at every start and in
// two processes at once. A card number that fails the check is kept as a card
// all the same (it was taking money) unless it is not 16 digits, and then the
// method is made without it.
func (e *Engine) Adopt(ctx context.Context, list []Adopted) error {
	for _, a := range list {
		if err := e.adopt(ctx, a); err != nil {
			return err
		}
	}
	return nil
}

func (e *Engine) adopt(ctx context.Context, a Adopted) error {
	info, ok := e.kind(a.Kind)
	if !ok {
		return invalid("unknown kind")
	}
	return e.inTx(ctx, func(tx pgx.Tx) error {
		_, err := e.methodBy(ctx, tx, `kind = $1`, a.Kind)
		if !errors.Is(err, ErrNotFound) {
			return err
		}
		in := MethodInput{Kind: a.Kind, Values: map[string]string{}}
		for k, v := range a.Values {
			in.Values[k] = v
		}
		for k, v := range a.Secrets {
			in.Values[k] = v
		}
		// stored without asking the driver: what worked before keeps working
		values, sealed, err := e.merge(info, Method{Kind: a.Kind}, in)
		if err != nil {
			return err
		}
		var id int64
		err = tx.QueryRow(ctx, `insert into pay_methods (kind, enabled, config, secret, public_id, position)
			values ($1,$2,$3,$4,$5, (select coalesce(max(position),0)+1 from pay_methods))
			on conflict (instance_id, kind) do nothing returning id`, a.Kind, a.Enabled, jsonOf(values), sealed, token()).Scan(&id)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil // another process adopted it
		}
		if err != nil {
			return err
		}
		return e.adoptCards(ctx, tx, id, a)
	})
}

// adoptCards stores the earlier cards under the adopted method.
func (e *Engine) adoptCards(ctx context.Context, tx pgx.Tx, method int64, a Adopted) error {
	for i, c := range a.Cards {
		n, err := card.Parse(c.Number)
		if err != nil {
			n = digits(c.Number)
		}
		odd := a.KeepOddCards && len(n) >= 12 && len(n) <= 30
		if len(n) != card.Length && !odd {
			e.c.Log.Warn("payments: an earlier card number is not 16 digits and was not adopted")
			continue
		}
		if _, err := tx.Exec(ctx, `insert into pay_cards (method_id, number, holder, bank, enabled, position, shown_at)
			values ($1,$2,$3,$4,$5,$6,$7) on conflict do nothing`, method, n, c.Holder, c.Bank, c.Enabled, i+1, e.now()); err != nil {
			return err
		}
	}
	return nil
}

func digits(s string) string {
	out := make([]rune, 0, len(s))
	for _, c := range s {
		switch {
		case c >= '0' && c <= '9':
			out = append(out, c)
		case c >= '\u06f0' && c <= '\u06f9':
			out = append(out, '0'+c-'\u06f0')
		case c >= '\u0660' && c <= '\u0669':
			out = append(out, '0'+c-'\u0660')
		}
	}
	return string(out)
}
