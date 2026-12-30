// Package ledger is the wallet's double-entry core.
//
// The design rests on four invariants, all enforced here rather than by
// convention:
//
//  1. Every movement of value is a transaction made of at least two signed
//     entries, and the entries of one asset sum to exactly zero. Money is
//     never created or destroyed inside the wallet — it only moves between
//     accounts.
//
//  2. The ledger is append-only. A balance is a projection of the entries, not
//     a field anyone writes. Correcting a mistake means posting a reversing
//     transaction, never editing history.
//
//  3. A holding account may not go negative. Only accounts explicitly marked
//     AllowNegative may — those represent the world outside the wallet (the
//     chain, a payment gateway), where a negative balance is the correct
//     bookkeeping for value that has entered the system.
//
//  4. Every posting carries an idempotency key. Replaying the same key returns
//     the original transaction instead of applying the effect twice.
//
//  5. A non-withdrawable asset cannot reach an external account. Internal
//     credit is spendable inside the wallet but must never leave it as real
//     money, so no external account may even be opened for such an asset, and
//     a posting that would move one out is refused.
//
// This package is pure: no database, no network, no clock it does not receive.
// That is what makes the invariants testable.
package ledger

import (
	"fmt"
	"sort"
	"time"

	"github.com/mrjvadi/wallet/internal/money"
)

// AccountID identifies an account within the ledger.
type AccountID string

// TxID identifies a posted transaction.
type TxID string

// AccountType classifies what an account represents.
type AccountType string

const (
	// TypeUser is a person's or tenant's spendable balance.
	TypeUser AccountType = "user"

	// TypeHold is the counterpart account where reserved funds sit between a
	// hold and its capture or release. Funds here are still the user's but are
	// no longer spendable.
	TypeHold AccountType = "hold"

	// TypeSystem is an internal account the platform owns: fee income,
	// promotional issuance, revenue pools.
	TypeSystem AccountType = "system"

	// TypeExternal represents the world outside the wallet — the chain, a
	// payment gateway. It is the source of funds entering and the sink of
	// funds leaving, and it is expected to run negative.
	TypeExternal AccountType = "external"
)

// Account is a balance holder.
type Account struct {
	ID    AccountID
	Owner string
	Asset money.Asset
	Type  AccountType

	// AllowNegative permits the balance to fall below zero. It is true only
	// for TypeExternal and TypeSystem accounts that are meant to issue value.
	AllowNegative bool
}

// Entry is one signed movement against one account.
type Entry struct {
	Account AccountID
	Amount  money.Amount
}

// Transaction is a balanced set of entries applied atomically.
type Transaction struct {
	ID             TxID
	IdempotencyKey string

	// Reason is a stable, machine-readable label for why this movement
	// happened, e.g. "deposit", "purchase", "hold.capture", "refund".
	Reason string

	Entries   []Entry
	CreatedAt time.Time
}

// Ledger holds accounts, posted transactions and the balance projection.
//
// It is not safe for concurrent use. Serialization is the caller's job: in the
// real service a posting happens inside one database transaction, and this
// type models what that transaction must guarantee.
type Ledger struct {
	registry *money.Registry

	accounts map[AccountID]Account
	balances map[AccountID]money.Amount

	// transactions preserves posting order, which is the ledger's history.
	transactions []Transaction

	// byKey maps an idempotency key to the transaction it produced.
	byKey map[string]TxID

	// byID indexes transactions for replay lookups.
	byID map[TxID]int
}

// New returns an empty ledger backed by the given asset registry.
func New(registry *money.Registry) *Ledger {
	return &Ledger{
		registry: registry,
		accounts: make(map[AccountID]Account),
		balances: make(map[AccountID]money.Amount),
		byKey:    make(map[string]TxID),
		byID:     make(map[TxID]int),
	}
}

// OpenAccount registers an account. Opening the same ID twice is an error:
// silently returning the existing one would hide a mismatched asset.
func (l *Ledger) OpenAccount(a Account) error {
	if a.ID == "" {
		return fmt.Errorf("ledger: account id is required")
	}
	if _, exists := l.accounts[a.ID]; exists {
		return fmt.Errorf("ledger: account %q already exists", a.ID)
	}
	if _, err := l.registry.Spec(a.Asset); err != nil {
		return fmt.Errorf("ledger: account %q: %w", a.ID, err)
	}
	switch a.Type {
	case TypeUser, TypeHold, TypeSystem, TypeExternal:
	default:
		return fmt.Errorf("ledger: account %q: unknown type %q", a.ID, a.Type)
	}
	if a.AllowNegative && (a.Type == TypeUser || a.Type == TypeHold) {
		return fmt.Errorf("ledger: account %q: a %s account may never go negative", a.ID, a.Type)
	}
	if a.Type == TypeExternal && !l.registry.IsWithdrawable(a.Asset) {
		return fmt.Errorf(
			"ledger: account %q: %s is not withdrawable, so it has no outside to reach",
			a.ID, a.Asset)
	}
	l.accounts[a.ID] = a
	l.balances[a.ID] = money.Zero(a.Asset)
	return nil
}

// Account returns an account by ID.
func (l *Ledger) Account(id AccountID) (Account, error) {
	a, ok := l.accounts[id]
	if !ok {
		return Account{}, fmt.Errorf("ledger: unknown account %q", id)
	}
	return a, nil
}

// Balance returns the current projected balance of an account.
func (l *Ledger) Balance(id AccountID) (money.Amount, error) {
	b, ok := l.balances[id]
	if !ok {
		return money.Amount{}, fmt.Errorf("ledger: unknown account %q", id)
	}
	return b, nil
}

// PostResult reports what a Post call did.
type PostResult struct {
	Transaction Transaction

	// Replayed is true when the idempotency key had already been used and the
	// original transaction was returned unchanged.
	Replayed bool
}

// Post validates and applies a transaction.
//
// The whole check runs before anything is written, so a rejected posting
// leaves the ledger exactly as it was.
func (l *Ledger) Post(tx Transaction) (PostResult, error) {
	if tx.IdempotencyKey == "" {
		return PostResult{}, fmt.Errorf("ledger: idempotency key is required")
	}

	if existingID, seen := l.byKey[tx.IdempotencyKey]; seen {
		existing := l.transactions[l.byID[existingID]]
		if !sameEffect(existing, tx) {
			return PostResult{}, fmt.Errorf(
				"ledger: idempotency key %q was already used for a different transaction (%s)",
				tx.IdempotencyKey, existingID)
		}
		return PostResult{Transaction: existing, Replayed: true}, nil
	}

	if tx.ID == "" {
		return PostResult{}, fmt.Errorf("ledger: transaction id is required")
	}
	if _, exists := l.byID[tx.ID]; exists {
		return PostResult{}, fmt.Errorf("ledger: transaction %q already posted", tx.ID)
	}
	if tx.Reason == "" {
		return PostResult{}, fmt.Errorf("ledger: transaction %q: reason is required", tx.ID)
	}
	if len(tx.Entries) < 2 {
		return PostResult{}, fmt.Errorf("ledger: transaction %q: a movement needs at least two entries", tx.ID)
	}
	if tx.CreatedAt.IsZero() {
		return PostResult{}, fmt.Errorf("ledger: transaction %q: created_at is required", tx.ID)
	}

	// Sum per asset, and stage the new balances.
	sums := make(map[money.Asset]money.Amount)
	staged := make(map[AccountID]money.Amount)

	for i, e := range tx.Entries {
		acc, ok := l.accounts[e.Account]
		if !ok {
			return PostResult{}, fmt.Errorf("ledger: transaction %q entry %d: unknown account %q", tx.ID, i, e.Account)
		}
		if e.Amount.Asset() != acc.Asset {
			return PostResult{}, fmt.Errorf(
				"ledger: transaction %q entry %d: account %q holds %s but the entry is %s",
				tx.ID, i, e.Account, acc.Asset, e.Amount.Asset())
		}
		if !l.registry.IsEnabled(acc.Asset) {
			return PostResult{}, fmt.Errorf("ledger: transaction %q entry %d: asset %s is not enabled", tx.ID, i, acc.Asset)
		}
		if e.Amount.IsZero() {
			return PostResult{}, fmt.Errorf("ledger: transaction %q entry %d: a zero entry carries no meaning", tx.ID, i)
		}
		// Value leaving the wallet shows up as an external account gaining it.
		// An asset that may not be withdrawn must never appear on that side.
		// Opening such an external account is already refused; this catches the
		// case where an asset was made non-withdrawable after the fact.
		if acc.Type == TypeExternal && e.Amount.IsPositive() && !l.registry.IsWithdrawable(acc.Asset) {
			return PostResult{}, fmt.Errorf(
				"ledger: transaction %q entry %d: %s may not leave the wallet",
				tx.ID, i, acc.Asset)
		}

		current, ok := staged[e.Account]
		if !ok {
			current = l.balances[e.Account]
		}
		next, err := current.Add(e.Amount)
		if err != nil {
			return PostResult{}, fmt.Errorf("ledger: transaction %q entry %d: %w", tx.ID, i, err)
		}
		staged[e.Account] = next

		running, ok := sums[e.Amount.Asset()]
		if !ok {
			running = money.Zero(e.Amount.Asset())
		}
		running, err = running.Add(e.Amount)
		if err != nil {
			return PostResult{}, fmt.Errorf("ledger: transaction %q: %w", tx.ID, err)
		}
		sums[e.Amount.Asset()] = running
	}

	for asset, sum := range sums {
		if !sum.IsZero() {
			return PostResult{}, fmt.Errorf(
				"ledger: transaction %q is unbalanced in %s: entries sum to %d minor units, must be 0",
				tx.ID, asset, sum.Minor())
		}
	}

	for id, next := range staged {
		acc := l.accounts[id]
		if next.IsNegative() && !acc.AllowNegative {
			return PostResult{}, fmt.Errorf(
				"ledger: transaction %q would leave %s account %q at %d minor units: insufficient funds",
				tx.ID, acc.Type, id, next.Minor())
		}
	}

	// Everything checked: commit.
	for id, next := range staged {
		l.balances[id] = next
	}
	l.byID[tx.ID] = len(l.transactions)
	l.transactions = append(l.transactions, tx)
	l.byKey[tx.IdempotencyKey] = tx.ID

	return PostResult{Transaction: tx}, nil
}

// ByIdempotencyKey returns the transaction a key already produced.
//
// A caller that computes something before posting — a payment that decides
// which assets to draw on, say — must consult this *first*. Deciding and then
// discovering the key was already used is not a replay: by then the balances
// have moved, the decision comes out different, and the posting is rejected as
// a conflict even though the caller was doing exactly the right thing. The
// same shape of mistake as checking for a duplicate before taking the lock.
//
// In the database-backed store this lookup belongs inside the same transaction
// that locks the accounts, for the same reason.
func (l *Ledger) ByIdempotencyKey(key string) (Transaction, bool) {
	id, ok := l.byKey[key]
	if !ok {
		return Transaction{}, false
	}
	return l.transactions[l.byID[id]], true
}

// History returns the posted transactions in order. The slice is a copy; the
// ledger's own history is never handed out for mutation.
func (l *Ledger) History() []Transaction {
	out := make([]Transaction, len(l.transactions))
	copy(out, l.transactions)
	return out
}

// AccountHistory returns the transactions touching one account, in order.
func (l *Ledger) AccountHistory(id AccountID) []Transaction {
	var out []Transaction
	for _, tx := range l.transactions {
		for _, e := range tx.Entries {
			if e.Account == id {
				out = append(out, tx)
				break
			}
		}
	}
	return out
}

// Audit re-derives every balance from the entries and reports any account
// whose projection has drifted. In a correct system it always returns nil;
// running it is how the system proves that, rather than assuming it.
func (l *Ledger) Audit() error {
	derived := make(map[AccountID]money.Amount, len(l.accounts))
	for id, acc := range l.accounts {
		derived[id] = money.Zero(acc.Asset)
	}
	for _, tx := range l.transactions {
		for _, e := range tx.Entries {
			next, err := derived[e.Account].Add(e.Amount)
			if err != nil {
				return fmt.Errorf("audit: transaction %q: %w", tx.ID, err)
			}
			derived[e.Account] = next
		}
	}

	ids := make([]AccountID, 0, len(derived))
	for id := range derived {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })

	for _, id := range ids {
		if derived[id].Minor() != l.balances[id].Minor() {
			return fmt.Errorf("audit: account %q projects %d but entries derive %d",
				id, l.balances[id].Minor(), derived[id].Minor())
		}
	}
	return nil
}

// TotalByAsset sums every balance per asset. Because every transaction is
// balanced, the total across all accounts of one asset is always zero: what
// users hold is exactly what the external accounts owe.
func (l *Ledger) TotalByAsset() (map[money.Asset]money.Amount, error) {
	totals := make(map[money.Asset]money.Amount)
	for id, bal := range l.balances {
		asset := l.accounts[id].Asset
		running, ok := totals[asset]
		if !ok {
			running = money.Zero(asset)
		}
		next, err := running.Add(bal)
		if err != nil {
			return nil, err
		}
		totals[asset] = next
	}
	return totals, nil
}

// sameEffect reports whether a replayed transaction asks for exactly what the
// stored one already did. Entry order is significant here on purpose: a caller
// replaying a command sends the same request it sent before, so a reordering
// signals a different call that happens to reuse the key.
func sameEffect(stored, replay Transaction) bool {
	if stored.Reason != replay.Reason || len(stored.Entries) != len(replay.Entries) {
		return false
	}
	for i := range stored.Entries {
		if stored.Entries[i].Account != replay.Entries[i].Account {
			return false
		}
		if stored.Entries[i].Amount.Asset() != replay.Entries[i].Amount.Asset() {
			return false
		}
		if stored.Entries[i].Amount.Minor() != replay.Entries[i].Amount.Minor() {
			return false
		}
	}
	return true
}
