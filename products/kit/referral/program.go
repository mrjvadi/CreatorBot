package referral

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/mrjvadi/products/kit/discount"
	"github.com/mrjvadi/products/kit/pgstore"
	"github.com/mrjvadi/products/kit/wallet"
)

// The ledger reference of a referral move starts with this; a ledger's reason
// column has no word of its own for it.
const (
	RefReward   = "referral:"
	RefReversal = "referral-reversal:"
)

// Ledger kinds that have no reason of their own in the ledger.
const (
	LedgerReward   = "referral_reward"
	LedgerReversal = "referral_reversal"
)

// LedgerKind is what a ledger row really is, told apart by the reference.
func LedgerKind(reason, ref string) string {
	switch {
	case strings.HasPrefix(ref, RefReward):
		return LedgerReward
	case strings.HasPrefix(ref, RefReversal):
		return LedgerReversal
	}
	return reason
}

// Config is what a product says about its database and money.
type Config struct {
	DB discount.DB
	// Wrap maps a driver error to the product's store errors; nil uses
	// pgstore.Wrap.
	Wrap func(op string, err error) error
	// NameColumn is the users column shown for an inviter; "" for none.
	NameColumn string
	// ReversalReason is the ledger reason of a reward taken back; ""
	// means wallet.ReasonPurchase.
	ReversalReason string
}

// Program is one instance's invitations.
type Program struct{ c Config }

// New builds it.
func New(c Config) *Program {
	if c.Wrap == nil {
		c.Wrap = pgstore.Wrap
	}
	if c.ReversalReason == "" {
		c.ReversalReason = wallet.ReasonPurchase
	}
	return &Program{c: c}
}

// Purchase is a completed purchase that may earn a reward.
type Purchase struct {
	Order    any // the product's order id; one reward per order
	Buyer    int64
	Paid     int64 // what was really charged
	Currency string
}

// Reward credits the buyer's inviter inside the transaction that completes the
// purchase, so a replay cannot pay twice and a crash cannot lose it. Nothing
// happens when there is no inviter or the program is off.
func (p *Program) Reward(ctx context.Context, tx pgx.Tx, buy Purchase) error {
	var inviter *int64
	err := tx.QueryRow(ctx, `select invited_by from users where telegram_id = $1`, buy.Buyer).Scan(&inviter)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && (inviter == nil || *inviter == buy.Buyer)) {
		return nil
	}
	if err != nil {
		return err
	}
	set, err := settings(ctx, tx)
	if err != nil || !set.Active() {
		return err
	}
	share := discount.Share(buy.Paid, set.Percent)
	if share <= 0 {
		return nil
	}
	tag, err := tx.Exec(ctx, `insert into referral_rewards (order_id, inviter_id, invitee_id, amount_minor, currency)
		values ($1, $2, $3, $4, $5) on conflict do nothing`, buy.Order, *inviter, buy.Buyer, share, buy.Currency)
	if err != nil || tag.RowsAffected() == 0 {
		return err
	}
	_, _, err = wallet.Apply(ctx, tx, wallet.Move{User: *inviter, Currency: buy.Currency, Delta: share,
		Reason: wallet.ReasonTopup, Ref: fmt.Sprint(RefReward, buy.Order)})
	return err
}

func settings(ctx context.Context, tx pgx.Tx) (Settings, error) {
	rows, err := tx.Query(ctx, `select key, value from settings where key in ($1, $2)`, KeyOn, KeyPercent)
	if err != nil {
		return Settings{}, err
	}
	stored := map[string]string{}
	var k, v string
	_, err = pgx.ForEachRow(rows, []any{&k, &v}, func() error { stored[k] = v; return nil })
	return Parse(stored), err
}

// Reverse takes an order's reward back, once, as far as the inviter's balance
// goes and never below zero.
func (p *Program) Reverse(ctx context.Context, tx pgx.Tx, order any) error {
	var inviter, amount int64
	var currency string
	err := tx.QueryRow(ctx, `select inviter_id, amount_minor, currency from referral_rewards
		where order_id = $1 and reversed_at is null for update`, order).Scan(&inviter, &amount, &currency)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	var balance int64
	err = tx.QueryRow(ctx, `select balance from wallet_balances where telegram_id = $1 and currency = $2 for update`, inviter, currency).Scan(&balance)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	take := min(amount, balance)
	if take > 0 {
		if _, _, err := wallet.Apply(ctx, tx, wallet.Move{User: inviter, Currency: currency, Delta: -take,
			Reason: p.c.ReversalReason, Ref: fmt.Sprint(RefReversal, order)}); err != nil {
			return err
		}
	}
	_, err = tx.Exec(ctx, `update referral_rewards set reversed_at = now(), reversed_minor = $2 where order_id = $1`, order, take)
	return err
}
