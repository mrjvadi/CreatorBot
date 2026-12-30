// Package policy holds the rules that decide *how* a price is paid, as
// opposed to the ledger, which only decides whether a movement is legal.
//
// The rule carried over from botpay is "spend the internal credit first, then
// TON". Over there it was implicit: HasEnough added ton_balance and credit
// together into one number, and Deduct subtracted from credit before TON. Two
// consequences followed from that implicitness. A reader could not tell from a
// balance what part of it was real money. And the 1:1 exchange rate between
// credit and TON was never written down anywhere — it was simply what adding
// two int64 columns does.
//
// Here both are explicit. The spend order is a declared sequence, the parity
// between assets is checked when the payer is built, and a payment produces one
// balanced transaction whose entries show exactly which asset covered which
// part of the price.
package policy

import (
	"context"
	"fmt"
	"time"

	"github.com/mrjvadi/wallet/internal/ledger"
	"github.com/mrjvadi/wallet/internal/money"
)

// Ledger is the slice of a ledger a payer needs.
//
// An interface rather than the concrete in-memory ledger, because the same
// spend policy has to run against Postgres in the service and against a plain
// map in a test. Declaring it here, at the consumer, keeps the domain from
// depending on whichever storage happens to exist.
type Ledger interface {
	Balance(ctx context.Context, id ledger.AccountID) (money.Amount, error)

	// Account is read only to learn whether an account may go negative, which
	// Plan needs to treat the platform's own accounts differently from a user's.
	Account(ctx context.Context, id ledger.AccountID) (ledger.Account, error)
	Post(ctx context.Context, tx ledger.Transaction) (ledger.PostResult, error)

	// ByIdempotencyKey must be consulted before any work that reads balances.
	// In the database-backed implementation it runs inside the same
	// transaction that locks the accounts; anywhere else it is a plain read.
	ByIdempotencyKey(ctx context.Context, key string) (ledger.Transaction, bool, error)
}

// Accounts maps each asset to the account holding that asset for one party.
type Accounts map[money.Asset]ledger.AccountID

// Step is one asset's contribution to a price.
type Step struct {
	Asset  money.Asset
	Amount money.Positive
}

// Payer spends a price across several assets in a fixed order.
//
// Every asset in the order must share a scale, because the payer treats them
// at parity — one minor unit of any of them settles one minor unit of the
// price. That is the rule botpay already relied on; stating it lets the payer
// refuse to run if someone later changes an asset's decimals, instead of
// quietly mispricing every payment from then on.
type Payer struct {
	ledger   Ledger
	registry *money.Registry

	// order is the sequence a payment draws on, e.g. CREDIT then TON.
	order []money.Asset

	// unit is the asset a price is quoted in. It must be the last in order, so
	// that whatever the other assets cannot cover falls to real money.
	unit money.Asset
}

// NewPayer builds a payer. order is the spend sequence; the last entry is the
// asset prices are quoted in.
func NewPayer(l Ledger, r *money.Registry, order []money.Asset) (*Payer, error) {
	if len(order) == 0 {
		return nil, fmt.Errorf("policy: spend order is required")
	}

	var scale int32
	for i, a := range order {
		spec, err := r.Spec(a)
		if err != nil {
			return nil, fmt.Errorf("policy: spend order: %w", err)
		}
		if i == 0 {
			scale = spec.Decimals
			continue
		}
		if spec.Decimals != scale {
			return nil, fmt.Errorf(
				"policy: %s has %d decimals but %s has %d; assets spent at parity must share a scale",
				order[0], scale, a, spec.Decimals)
		}
	}
	for i, a := range order {
		for _, b := range order[i+1:] {
			if a == b {
				return nil, fmt.Errorf("policy: asset %s appears twice in the spend order", a)
			}
		}
	}

	return &Payer{ledger: l, registry: r, order: order, unit: order[len(order)-1]}, nil
}

// Unit returns the asset prices are quoted in.
func (p *Payer) Unit() money.Asset { return p.unit }

// Plan works out which assets cover which part of a price, without moving
// anything. It is what a caller shows a user before they confirm.
//
// An asset that is not enabled, or for which the payer has no account, simply
// does not contribute — it is skipped rather than being an error, so turning
// the internal credit off is a configuration change and not an outage.
func (p *Payer) Plan(ctx context.Context, from Accounts, price money.Positive) ([]Step, error) {
	if err := price.Validate(); err != nil {
		return nil, err
	}
	if price.Asset() != p.unit {
		return nil, fmt.Errorf("policy: price is in %s but this payer quotes in %s", price.Asset(), p.unit)
	}

	remaining := price.Minor()
	var steps []Step

	for _, asset := range p.order {
		if remaining == 0 {
			break
		}
		account, ok := from[asset]
		if !ok || !p.registry.IsEnabled(asset) {
			continue
		}
		balance, err := p.ledger.Balance(ctx, account)
		if err != nil {
			continue // an account that does not exist yet holds nothing
		}
		available := balance.Minor()

		// A system account opened with AllowNegative (the treasury, the ads
		// budget) is the platform's own money: it is not funded up front and
		// is meant to run negative, so its balance says nothing about what it
		// can pay. In the quoted asset (p.unit, the last in the order) it
		// covers whatever remains of the price.
		//
		// Only there. Going negative is the platform creating money, and it
		// must create exactly the asset that was asked for, never substitute
		// a non-withdrawable one (CREDIT) for a TON price. In every other
		// asset such an account behaves like any other: it spends its
		// positive balance, capped at that balance, and is skipped at <= 0.
		//
		// The policy does not bound these accounts; the ledger does. It
		// refuses a negative balance on any account not opened with
		// AllowNegative, and refuses AllowNegative on user and hold accounts
		// at all, so a user's account can never be drawn below zero here.
		// The account is only read for the quoted asset when the balance
		// alone would not cover the rest.
		unbounded := false
		if asset == p.unit && (available <= 0 || available < remaining) {
			if acc, err := p.ledger.Account(ctx, account); err == nil {
				unbounded = acc.AllowNegative
			}
		}

		take := available
		if unbounded {
			take = remaining
		} else if available <= 0 {
			continue
		} else if take > remaining {
			take = remaining
		}
		amount, err := money.NewPositive(asset, take)
		if err != nil {
			return nil, err
		}
		steps = append(steps, Step{Asset: asset, Amount: amount})
		remaining -= take
	}

	if remaining > 0 {
		return nil, fmt.Errorf(
			"policy: insufficient funds: %d minor units of the price are uncovered",
			remaining)
	}
	return steps, nil
}

// Pay executes a plan as a single balanced transaction.
//
// One transaction, not one per asset: ledger.Post sums entries per asset and
// requires each asset to come out at zero, so a multi-asset payment is
// naturally atomic. Half a payment cannot land.
//
// The idempotency key is checked before planning, not after. Planning reads
// balances, and by the time a retry arrives those balances already reflect the
// first attempt — credit that was spent is gone — so a re-plan produces a
// different set of entries and the posting would be rejected as a key conflict.
// The retry would look like an error to a caller that did nothing wrong.
func (p *Payer) Pay(
	ctx context.Context,
	txID ledger.TxID,
	idempotencyKey, reason string,
	from, to Accounts,
	price money.Positive,
	at time.Time,
) (ledger.PostResult, []Step, error) {
	existing, replayed, err := p.ledger.ByIdempotencyKey(ctx, idempotencyKey)
	if err != nil {
		return ledger.PostResult{}, nil, err
	}
	if replayed {
		return ledger.PostResult{Transaction: existing, Replayed: true}, stepsOf(existing, from), nil
	}

	steps, err := p.Plan(ctx, from, price)
	if err != nil {
		return ledger.PostResult{}, nil, err
	}

	entries := make([]ledger.Entry, 0, len(steps)*2)
	for _, s := range steps {
		dst, ok := to[s.Asset]
		if !ok {
			return ledger.PostResult{}, nil, fmt.Errorf(
				"policy: the payee has no %s account, so %d minor units have nowhere to go",
				s.Asset, s.Amount.Minor())
		}
		debit, err := s.Amount.Neg()
		if err != nil {
			return ledger.PostResult{}, nil, err
		}
		entries = append(entries,
			ledger.Entry{Account: from[s.Asset], Amount: debit},
			ledger.Entry{Account: dst, Amount: s.Amount.Amount()},
		)
	}

	res, err := p.ledger.Post(ctx, ledger.Transaction{
		ID:             txID,
		IdempotencyKey: idempotencyKey,
		Reason:         reason,
		CreatedAt:      at,
		Entries:        entries,
	})
	if err != nil {
		return ledger.PostResult{}, nil, err
	}
	return res, steps, nil
}

// stepsOf reconstructs what a stored payment drew on, so a replay reports the
// same breakdown the original call did rather than an empty one.
func stepsOf(tx ledger.Transaction, from Accounts) []Step {
	paid := make(map[money.Asset]int64)
	for _, e := range tx.Entries {
		account, ok := from[e.Amount.Asset()]
		if !ok || account != e.Account || !e.Amount.IsNegative() {
			continue
		}
		paid[e.Amount.Asset()] -= e.Amount.Minor()
	}
	var steps []Step
	for asset, minor := range paid {
		amount, err := money.NewPositive(asset, minor)
		if err != nil {
			continue
		}
		steps = append(steps, Step{Asset: asset, Amount: amount})
	}
	return steps
}

// Spendable reports the total a party could pay with, across every asset in
// the spend order. It is the number botpay called "total", but derived rather
// than stored, and it never implies the whole of it is withdrawable.
func (p *Payer) Spendable(ctx context.Context, from Accounts) (money.Amount, error) {
	total := money.Zero(p.unit)
	for _, asset := range p.order {
		account, ok := from[asset]
		if !ok || !p.registry.IsEnabled(asset) {
			continue
		}
		balance, err := p.ledger.Balance(ctx, account)
		if err != nil {
			continue
		}
		if balance.Minor() <= 0 {
			continue
		}
		// Parity was verified in NewPayer, so minor units add directly.
		asUnit, err := money.New(p.unit, balance.Minor())
		if err != nil {
			return money.Amount{}, err
		}
		if total, err = total.Add(asUnit); err != nil {
			return money.Amount{}, err
		}
	}
	return total, nil
}

// Withdrawable reports how much a party could actually take out of the wallet,
// which is only the balance held in withdrawable assets. Keeping this separate
// from Spendable is the whole point: promotional credit may buy things, but it
// may not be cashed out.
func (p *Payer) Withdrawable(ctx context.Context, from Accounts) (money.Amount, error) {
	total := money.Zero(p.unit)
	for _, asset := range p.order {
		account, ok := from[asset]
		if !ok || !p.registry.IsWithdrawable(asset) {
			continue
		}
		balance, err := p.ledger.Balance(ctx, account)
		if err != nil {
			continue
		}
		if balance.Minor() <= 0 {
			continue
		}
		asUnit, err := money.New(p.unit, balance.Minor())
		if err != nil {
			return money.Amount{}, err
		}
		if total, err = total.Add(asUnit); err != nil {
			return money.Amount{}, err
		}
	}
	return total, nil
}
