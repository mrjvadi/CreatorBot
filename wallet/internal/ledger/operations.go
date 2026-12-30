package ledger

import (
	"fmt"
	"time"

	"github.com/mrjvadi/wallet/internal/money"
)

// Transfer moves an amount from one account to another as a single balanced
// transaction. It is the primitive every higher-level money operation is built
// from — a deposit is a transfer out of an external account, a withdrawal is a
// transfer into one, a fee is a transfer into a system account.
//
// The amount is a money.Positive, so there is no direction to get wrong: value
// always travels from `from` to `to`. A negative number cannot be passed, so a
// withdrawal can never run backwards and credit an account.
func (l *Ledger) Transfer(txID TxID, idempotencyKey, reason string, from, to AccountID, amount money.Positive, at time.Time) (PostResult, error) {
	if err := amount.Validate(); err != nil {
		return PostResult{}, err
	}
	if from == to {
		return PostResult{}, fmt.Errorf("ledger: transfer source and destination are the same account %q", from)
	}
	debit, err := amount.Neg()
	if err != nil {
		return PostResult{}, err
	}
	return l.Post(Transaction{
		ID:             txID,
		IdempotencyKey: idempotencyKey,
		Reason:         reason,
		CreatedAt:      at,
		Entries: []Entry{
			{Account: from, Amount: debit},
			{Account: to, Amount: amount.Amount()},
		},
	})
}

// HoldID identifies a two-phase reservation.
type HoldID string

// HoldState is where a reservation stands.
type HoldState string

const (
	// HoldStateHeld — funds are reserved and not spendable.
	HoldStateHeld HoldState = "held"

	// HoldStateCaptured — the reservation was consumed; funds left the wallet
	// or moved to their destination.
	HoldStateCaptured HoldState = "captured"

	// HoldStateReleased — the reservation was cancelled; funds returned to the
	// owner as spendable.
	HoldStateReleased HoldState = "released"
)

// Hold is a two-phase reservation: value moves out of the owner's spendable
// balance immediately, and only later becomes either a real payment (capture)
// or a return (release). This is what makes "the user clicked buy" safe to
// separate from "the purchase completed" without ever letting the same funds
// be spent twice.
type Hold struct {
	ID          HoldID
	Owner       AccountID
	HoldAccount AccountID
	Amount      money.Positive
	State       HoldState
	CreatedAt   time.Time
	SettledAt   time.Time

	// Captured records how much of the hold was actually taken. A capture may
	// be for less than the held amount; the remainder returns to the owner in
	// the same transaction. It is zero until the hold is captured.
	Captured money.Amount
}

// Holds tracks reservations alongside a ledger.
//
// Like Ledger, it is not safe for concurrent use: the service serializes a
// hold and its settlement through the database.
type Holds struct {
	ledger *Ledger
	holds  map[HoldID]*Hold
}

// NewHolds returns a reservation tracker bound to a ledger.
func NewHolds(l *Ledger) *Holds {
	return &Holds{ledger: l, holds: make(map[HoldID]*Hold)}
}

// Get returns a hold by ID.
func (h *Holds) Get(id HoldID) (Hold, error) {
	held, ok := h.holds[id]
	if !ok {
		return Hold{}, fmt.Errorf("ledger: unknown hold %q", id)
	}
	return *held, nil
}

// Place reserves an amount, moving it from the owner's spendable account into
// the hold account. It fails if the owner cannot cover it — the same
// insufficient-funds check any debit gets.
func (h *Holds) Place(id HoldID, txID TxID, idempotencyKey string, owner, holdAccount AccountID, amount money.Positive, at time.Time) (Hold, error) {
	if id == "" {
		return Hold{}, fmt.Errorf("ledger: hold id is required")
	}
	if err := amount.Validate(); err != nil {
		return Hold{}, err
	}
	if existing, ok := h.holds[id]; ok {
		return *existing, fmt.Errorf("ledger: hold %q already exists", id)
	}
	acc, err := h.ledger.Account(holdAccount)
	if err != nil {
		return Hold{}, err
	}
	if acc.Type != TypeHold {
		return Hold{}, fmt.Errorf("ledger: account %q is a %s account, not a hold account", holdAccount, acc.Type)
	}

	if _, err := h.ledger.Transfer(txID, idempotencyKey, "hold.place", owner, holdAccount, amount, at); err != nil {
		return Hold{}, err
	}

	held := &Hold{
		ID:          id,
		Owner:       owner,
		HoldAccount: holdAccount,
		Amount:      amount,
		State:       HoldStateHeld,
		CreatedAt:   at,
		Captured:    money.Zero(amount.Asset()),
	}
	h.holds[id] = held
	return *held, nil
}

// Capture consumes a hold, moving up to the held amount to a destination. Any
// remainder returns to the owner in the same posting, so the hold account is
// left at zero for this reservation and no value is stranded.
func (h *Holds) Capture(id HoldID, txID TxID, idempotencyKey string, destination AccountID, amount money.Positive, at time.Time) (Hold, error) {
	held, ok := h.holds[id]
	if !ok {
		return Hold{}, fmt.Errorf("ledger: unknown hold %q", id)
	}
	if err := amount.Validate(); err != nil {
		return *held, err
	}
	if held.State != HoldStateHeld {
		return *held, fmt.Errorf("ledger: hold %q is %s and cannot be captured", id, held.State)
	}
	cmp, err := amount.Cmp(held.Amount)
	if err != nil {
		return *held, err
	}
	if cmp > 0 {
		return *held, fmt.Errorf("ledger: hold %q holds %d but capture asks for %d",
			id, held.Amount.Minor(), amount.Minor())
	}

	remainder, err := held.Amount.Amount().Sub(amount.Amount())
	if err != nil {
		return *held, err
	}

	debitHold, err := held.Amount.Neg()
	if err != nil {
		return *held, err
	}
	entries := []Entry{
		{Account: held.HoldAccount, Amount: debitHold},
		{Account: destination, Amount: amount.Amount()},
	}
	if remainder.IsPositive() {
		entries = append(entries, Entry{Account: held.Owner, Amount: remainder})
	}

	if _, err := h.ledger.Post(Transaction{
		ID:             txID,
		IdempotencyKey: idempotencyKey,
		Reason:         "hold.capture",
		CreatedAt:      at,
		Entries:        entries,
	}); err != nil {
		return *held, err
	}

	held.State = HoldStateCaptured
	held.Captured = amount.Amount()
	held.SettledAt = at
	return *held, nil
}

// Release cancels a hold, returning the full amount to the owner.
func (h *Holds) Release(id HoldID, txID TxID, idempotencyKey string, at time.Time) (Hold, error) {
	held, ok := h.holds[id]
	if !ok {
		return Hold{}, fmt.Errorf("ledger: unknown hold %q", id)
	}
	if held.State != HoldStateHeld {
		return *held, fmt.Errorf("ledger: hold %q is %s and cannot be released", id, held.State)
	}

	if _, err := h.ledger.Transfer(txID, idempotencyKey, "hold.release",
		held.HoldAccount, held.Owner, held.Amount, at); err != nil {
		return *held, err
	}

	held.State = HoldStateReleased
	held.SettledAt = at
	return *held, nil
}

// Available returns the owner's spendable balance. Held funds already sit in
// the hold account, so the spendable balance is simply the account balance —
// this helper exists to make that explicit at the call site rather than
// leaving a reader to wonder whether holds are subtracted somewhere.
func (h *Holds) Available(owner AccountID) (money.Amount, error) {
	return h.ledger.Balance(owner)
}
