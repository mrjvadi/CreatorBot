package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mrjvadi/wallet/internal/ledger"
	"github.com/mrjvadi/wallet/internal/money"
)

// Durable two-phase reservations.
//
// Each of the three operations is one database transaction containing both the
// ledger posting and the hold record. They cannot be separate: a hold that was
// posted but not recorded leaves funds in a hold account with nothing saying
// who may settle them, and a hold recorded but not posted promises funds that
// were never moved. postWithin exists for exactly this.
//
// The ordering inside each is the same one Post uses and for the same reason:
// the hold row is locked before anything is read or decided, so two concurrent
// captures of the same reservation serialize rather than both succeeding.

// ErrHoldNotFound reports a hold that does not exist.
var ErrHoldNotFound = errors.New("store: unknown hold")

// ErrHoldSettled reports a hold that has already been captured or released.
var ErrHoldSettled = errors.New("store: hold is already settled")

// Hold is a durable reservation.
type Hold struct {
	ID           ledger.HoldID
	OwnerAccount ledger.AccountID
	HoldAccount  ledger.AccountID
	Amount       money.Positive
	State        ledger.HoldState
	Captured     money.Amount
	PlaceTx      ledger.TxID
	SettleTx     ledger.TxID
	CreatedAt    time.Time
	SettledAt    time.Time
}

// PlaceHold reserves an amount, moving it out of the owner's spendable balance.
//
// Replaying the same hold id returns the existing reservation rather than
// opening a second one. That is the property a resumed saga depends on: it
// re-sends the identical command and gets back what it got the first time.
func (s *Store) PlaceHold(ctx context.Context, id ledger.HoldID, txID ledger.TxID, idempotencyKey string,
	owner, holdAccount ledger.AccountID, amount money.Positive, at time.Time) (Hold, bool, error) {

	if id == "" {
		return Hold{}, false, fmt.Errorf("store: hold id is required")
	}
	if err := amount.Validate(); err != nil {
		return Hold{}, false, err
	}
	if at.IsZero() {
		at = time.Now().UTC()
	}

	dbTx, err := s.pool.Begin(ctx)
	if err != nil {
		return Hold{}, false, fmt.Errorf("store: begin: %w", err)
	}
	defer func() { _ = dbTx.Rollback(ctx) }()

	held, replayed, err := s.placeHoldWithin(ctx, dbTx, id, txID, idempotencyKey, "hold.place",
		owner, holdAccount, amount, at)
	if err != nil {
		return Hold{}, false, err
	}
	if err := dbTx.Commit(ctx); err != nil {
		return Hold{}, false, fmt.Errorf("store: commit: %w", err)
	}
	return held, replayed, nil
}

// placeHoldWithin is PlaceHold inside a database transaction the caller owns,
// so an operation that is more than a hold (a withdrawal request records its
// own row beside it) can make both writes atomic. It does not commit.
func (s *Store) placeHoldWithin(ctx context.Context, dbTx pgx.Tx, id ledger.HoldID, txID ledger.TxID,
	idempotencyKey, reason string, owner, holdAccount ledger.AccountID, amount money.Positive,
	at time.Time) (Hold, bool, error) {

	// Lock the hold row first, so a concurrent retry of the same placement
	// waits here rather than racing to post a second transfer.
	existing, found, err := readHold(ctx, dbTx, id, true)
	if err != nil {
		return Hold{}, false, err
	}
	if found {
		if existing.Amount.Minor() != amount.Minor() || existing.OwnerAccount != owner {
			return Hold{}, false, fmt.Errorf(
				"%w: hold %q already reserves %d for %s",
				ErrConflict, id, existing.Amount.Minor(), existing.OwnerAccount)
		}
		return existing, true, nil
	}

	debit, err := amount.Neg()
	if err != nil {
		return Hold{}, false, err
	}
	if _, err := s.postWithin(ctx, dbTx, ledger.Transaction{
		ID:             txID,
		IdempotencyKey: idempotencyKey,
		Reason:         reason,
		CreatedAt:      at,
		Entries: []ledger.Entry{
			{Account: owner, Amount: debit},
			{Account: holdAccount, Amount: amount.Amount()},
		},
	}); err != nil {
		return Hold{}, false, err
	}

	if _, err := dbTx.Exec(ctx,
		`insert into holds (id, owner_account, hold_account, asset, amount_minor, place_tx, created_at)
		 values ($1, $2, $3, $4, $5, $6, $7)`,
		string(id), string(owner), string(holdAccount), string(amount.Asset()),
		amount.Minor(), string(txID), at); err != nil {
		return Hold{}, false, fmt.Errorf("store: record hold %q: %w", id, err)
	}

	return Hold{
		ID: id, OwnerAccount: owner, HoldAccount: holdAccount,
		Amount: amount, State: ledger.HoldStateHeld,
		Captured: money.Zero(amount.Asset()),
		PlaceTx:  txID, CreatedAt: at,
	}, false, nil
}

// CaptureHold consumes a reservation, moving up to the held amount to a
// destination. Any remainder returns to the owner in the same posting, so the
// hold account is left at zero for this reservation and no value is stranded.
func (s *Store) CaptureHold(ctx context.Context, id ledger.HoldID, txID ledger.TxID, idempotencyKey string,
	destination ledger.AccountID, amount money.Positive, at time.Time) (Hold, bool, error) {

	if err := amount.Validate(); err != nil {
		return Hold{}, false, err
	}
	if at.IsZero() {
		at = time.Now().UTC()
	}

	dbTx, err := s.pool.Begin(ctx)
	if err != nil {
		return Hold{}, false, fmt.Errorf("store: begin: %w", err)
	}
	defer func() { _ = dbTx.Rollback(ctx) }()

	held, found, err := readHold(ctx, dbTx, id, true)
	if err != nil {
		return Hold{}, false, err
	}
	if !found {
		return Hold{}, false, fmt.Errorf("%w: %q", ErrHoldNotFound, id)
	}

	// A settled hold is final. A retry that finds the work already done gets
	// the same answer as the call that did it, rather than an error — the
	// caller did nothing wrong.
	if held.State != ledger.HoldStateHeld {
		if held.State == ledger.HoldStateCaptured && held.Captured.Minor() == amount.Minor() {
			if err := dbTx.Commit(ctx); err != nil {
				return Hold{}, false, fmt.Errorf("store: commit: %w", err)
			}
			return held, true, nil
		}
		return held, false, fmt.Errorf("%w: hold %q is %s", ErrHoldSettled, id, held.State)
	}

	if amount.Asset() != held.Amount.Asset() {
		return held, false, fmt.Errorf("store: hold %q holds %s but the capture is %s",
			id, held.Amount.Asset(), amount.Asset())
	}
	if amount.Minor() > held.Amount.Minor() {
		return held, false, fmt.Errorf("store: hold %q holds %d but the capture asks for %d",
			id, held.Amount.Minor(), amount.Minor())
	}

	debitHold, err := held.Amount.Neg()
	if err != nil {
		return held, false, err
	}
	entries := []ledger.Entry{
		{Account: held.HoldAccount, Amount: debitHold},
		{Account: destination, Amount: amount.Amount()},
	}
	if remainder := held.Amount.Minor() - amount.Minor(); remainder > 0 {
		back, err := money.New(held.Amount.Asset(), remainder)
		if err != nil {
			return held, false, err
		}
		entries = append(entries, ledger.Entry{Account: held.OwnerAccount, Amount: back})
	}

	if _, err := s.postWithin(ctx, dbTx, ledger.Transaction{
		ID:             txID,
		IdempotencyKey: idempotencyKey,
		Reason:         "hold.capture",
		CreatedAt:      at,
		Entries:        entries,
	}); err != nil {
		return held, false, err
	}

	if _, err := dbTx.Exec(ctx,
		`update holds set state = 'captured', captured_minor = $2, settle_tx = $3, settled_at = $4
		  where id = $1`,
		string(id), amount.Minor(), string(txID), at); err != nil {
		return held, false, fmt.Errorf("store: settle hold %q: %w", id, err)
	}

	if err := dbTx.Commit(ctx); err != nil {
		return held, false, fmt.Errorf("store: commit: %w", err)
	}

	held.State = ledger.HoldStateCaptured
	held.Captured = amount.Amount()
	held.SettleTx = txID
	held.SettledAt = at
	return held, false, nil
}

// ReleaseHold cancels a reservation, returning the full amount to the owner.
func (s *Store) ReleaseHold(ctx context.Context, id ledger.HoldID, txID ledger.TxID,
	idempotencyKey string, at time.Time) (Hold, bool, error) {

	if at.IsZero() {
		at = time.Now().UTC()
	}

	dbTx, err := s.pool.Begin(ctx)
	if err != nil {
		return Hold{}, false, fmt.Errorf("store: begin: %w", err)
	}
	defer func() { _ = dbTx.Rollback(ctx) }()

	held, replayed, err := s.releaseHoldWithin(ctx, dbTx, id, txID, idempotencyKey, "hold.release", at)
	if err != nil {
		return held, false, err
	}
	if err := dbTx.Commit(ctx); err != nil {
		return Hold{}, false, fmt.Errorf("store: commit: %w", err)
	}
	return held, replayed, nil
}

// releaseHoldWithin is ReleaseHold inside a database transaction the caller
// owns. It does not commit.
func (s *Store) releaseHoldWithin(ctx context.Context, dbTx pgx.Tx, id ledger.HoldID, txID ledger.TxID,
	idempotencyKey, reason string, at time.Time) (Hold, bool, error) {

	held, found, err := readHold(ctx, dbTx, id, true)
	if err != nil {
		return Hold{}, false, err
	}
	if !found {
		return Hold{}, false, fmt.Errorf("%w: %q", ErrHoldNotFound, id)
	}
	if held.State != ledger.HoldStateHeld {
		if held.State == ledger.HoldStateReleased {
			return held, true, nil
		}
		return held, false, fmt.Errorf("%w: hold %q is %s", ErrHoldSettled, id, held.State)
	}

	debit, err := held.Amount.Neg()
	if err != nil {
		return held, false, err
	}
	if _, err := s.postWithin(ctx, dbTx, ledger.Transaction{
		ID:             txID,
		IdempotencyKey: idempotencyKey,
		Reason:         reason,
		CreatedAt:      at,
		Entries: []ledger.Entry{
			{Account: held.HoldAccount, Amount: debit},
			{Account: held.OwnerAccount, Amount: held.Amount.Amount()},
		},
	}); err != nil {
		return held, false, err
	}

	if _, err := dbTx.Exec(ctx,
		`update holds set state = 'released', settle_tx = $2, settled_at = $3 where id = $1`,
		string(id), string(txID), at); err != nil {
		return held, false, fmt.Errorf("store: settle hold %q: %w", id, err)
	}

	held.State = ledger.HoldStateReleased
	held.SettleTx = txID
	held.SettledAt = at
	return held, false, nil
}

// Hold reads a reservation.
func (s *Store) Hold(ctx context.Context, id ledger.HoldID) (Hold, error) {
	h, found, err := readHold(ctx, s.pool, id, false)
	if err != nil {
		return Hold{}, err
	}
	if !found {
		return Hold{}, fmt.Errorf("%w: %q", ErrHoldNotFound, id)
	}
	return h, nil
}

// OpenHolds lists reservations that have been waiting longer than a limit.
//
// A long-open hold is money the buyer cannot spend and the platform has not
// earned — worse than either outcome, which is why something has to look for
// them rather than waiting for a complaint.
func (s *Store) OpenHolds(ctx context.Context, olderThan time.Duration) ([]Hold, error) {
	rows, err := s.pool.Query(ctx,
		`select id, owner_account, hold_account, asset, amount_minor, state,
		        captured_minor, place_tx, settle_tx, created_at, settled_at
		   from holds
		  where state = 'held' and now() - created_at > $1
		  order by created_at`,
		olderThan)
	if err != nil {
		return nil, fmt.Errorf("store: open holds: %w", err)
	}
	defer rows.Close()

	var out []Hold
	for rows.Next() {
		h, err := scanHold(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

// HeldMismatch reports an asset where the reservations and the hold accounts
// disagree about how much is held.
type HeldMismatch struct {
	Asset        money.Asset
	FromHolds    int64
	FromAccounts int64
}

// AuditHolds checks that every asset's open reservations add up to exactly what
// sits in its hold accounts.
//
// Equality is not automatic: the ledger guarantees each posting balances, but
// nothing in the ledger knows what a hold record claims. A difference means a
// reservation and its money have parted company — funds held with no hold, or a
// hold whose funds are gone.
func (s *Store) AuditHolds(ctx context.Context) ([]HeldMismatch, error) {
	rows, err := s.pool.Query(ctx, `select asset, from_holds, from_accounts from held_total_by_asset()`)
	if err != nil {
		return nil, fmt.Errorf("store: audit holds: %w", err)
	}
	defer rows.Close()

	var out []HeldMismatch
	for rows.Next() {
		var m HeldMismatch
		if err := rows.Scan(&m.Asset, &m.FromHolds, &m.FromAccounts); err != nil {
			return nil, fmt.Errorf("store: audit holds: %w", err)
		}
		if m.FromHolds != m.FromAccounts {
			out = append(out, m)
		}
	}
	return out, rows.Err()
}

// ── reading ────────────────────────────────────────────────────────────────

func readHold(ctx context.Context, q querier, id ledger.HoldID, forUpdate bool) (Hold, bool, error) {
	sql := `select id, owner_account, hold_account, asset, amount_minor, state,
	               captured_minor, place_tx, settle_tx, created_at, settled_at
	          from holds where id = $1`
	if forUpdate {
		sql += " for update"
	}
	h, err := scanHold(q.QueryRow(ctx, sql, string(id)))
	if errors.Is(err, pgx.ErrNoRows) {
		return Hold{}, false, nil
	}
	if err != nil {
		return Hold{}, false, fmt.Errorf("store: read hold %q: %w", id, err)
	}
	return h, true, nil
}

// scannable is satisfied by both a single row and a row in a result set.
type scannable interface{ Scan(dest ...any) error }

func scanHold(row scannable) (Hold, error) {
	var (
		h         Hold
		asset     money.Asset
		minor     int64
		captured  int64
		settleTx  *string
		settledAt *time.Time
	)
	if err := row.Scan(&h.ID, &h.OwnerAccount, &h.HoldAccount, &asset, &minor,
		&h.State, &captured, &h.PlaceTx, &settleTx, &h.CreatedAt, &settledAt); err != nil {
		return Hold{}, err
	}

	amount, err := money.NewPositive(asset, minor)
	if err != nil {
		return Hold{}, err
	}
	h.Amount = amount
	if h.Captured, err = money.New(asset, captured); err != nil {
		return Hold{}, err
	}
	if settleTx != nil {
		h.SettleTx = ledger.TxID(*settleTx)
	}
	if settledAt != nil {
		h.SettledAt = *settledAt
	}
	return h, nil
}
