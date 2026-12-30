package store

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/mrjvadi/wallet/internal/ledger"
	"github.com/mrjvadi/wallet/internal/money"
)

// Withdrawals.
//
// A withdrawal is a row in `withdrawals` plus a hold, and every transition
// writes both in ONE database transaction. A request that recorded the row but
// failed to hold would promise money that was never reserved; a hold without a
// row would strand it with nobody able to explain why. The transitions are:
//
//	request  → insert row (pending) + place hold
//	claim    → pending → processing        (no posting; "start payout")
//	cancel   → pending → cancelled + release hold      (user; NOT once claimed)
//	reject   → pending|processing → rejected + release hold
//	approve  → processing → sent   + capture hold: payout to the outside
//	                                 world, fee to revenue
//
// The claim is what closes the double payout: the operator claims BEFORE
// sending the TON, and from then on the user cannot cancel. Without it a user
// could see the TON arrive, cancel, get the hold back and keep both.
//
// Every transition begins with a claim — `update ... where status = 'pending'`
// — which takes the row lock and succeeds for exactly one caller. Approve
// racing cancel therefore has exactly one winner; the loser sees zero rows and
// reports why. Every transition takes locks in the same order: withdrawal row,
// then hold row, then account rows (sorted). The request path takes the
// account rows first, but it only inserts a row nobody can see yet, so no
// cycle exists.

// Withdrawal errors.
var (
	// ErrWithdrawalNotFound reports an unknown withdrawal (or one that belongs
	// to another user: the two are not distinguished to the caller).
	ErrWithdrawalNotFound = errors.New("store: unknown withdrawal")

	// ErrWithdrawPendingLimit reports a user who already has the maximum
	// number of pending requests.
	ErrWithdrawPendingLimit = errors.New("store: too many pending withdrawals")

	// ErrNotClaimed reports an approval of a request no operator has claimed.
	ErrNotClaimed = errors.New("store: withdrawal has not been claimed")

	// ErrAlreadyDecided reports a decision on a request that is no longer
	// pending.
	ErrAlreadyDecided = errors.New("store: withdrawal is already decided")

	// ErrNotCancellable reports a cancel of a request that is not pending.
	ErrNotCancellable = errors.New("store: only a pending withdrawal can be cancelled")

	// ErrDuplicateTxHash reports a transaction hash that already settles
	// another withdrawal.
	ErrDuplicateTxHash = errors.New("store: that transaction hash already settles a withdrawal")
)

// Withdrawal statuses as stored.
const (
	WithdrawPending    = "pending"
	WithdrawProcessing = "processing"
	WithdrawSent       = "sent"
	WithdrawRejected   = "rejected"
	WithdrawCancelled  = "cancelled"
)

// HoldIDPrefix namespaces the holds withdrawals own. A caller's hold ids are
// "<service id>:<id>" and a service id never contains a colon (walletapi
// refuses one), so no caller can name a hold in this namespace.
const HoldIDPrefix = "walletd:withdraw:"

// WithdrawalHoldID is the hold that reserves a withdrawal's money.
func WithdrawalHoldID(id int64) ledger.HoldID {
	return ledger.HoldID(fmt.Sprintf("%s%d", HoldIDPrefix, id))
}

// Withdrawal is a stored withdrawal request.
type Withdrawal struct {
	ID           int64
	TelegramID   int64
	Asset        money.Asset
	Amount       int64
	Fee          int64
	Address      string
	Memo         string
	Status       string
	TxHash       string
	RejectReason string
	DecidedBy    string
	DecidedAt    *time.Time
	ClaimedBy    string
	ClaimedAt    *time.Time
	ClaimKey     string
	RequestKey   string
	DecideKey    string
	HoldID       ledger.HoldID
	SentTx       ledger.TxID
	CreatedAt    time.Time
}

// Payout is what the operator sends on-chain.
func (w Withdrawal) Payout() int64 { return w.Amount - w.Fee }

const withdrawalColumns = `id, telegram_id, asset, amount_minor, fee_minor, address, memo, status::text,
	coalesce(tx_hash, ''), coalesce(reject_reason, ''), coalesce(decided_by, ''), decided_at,
	coalesce(claimed_by, ''), claimed_at, coalesce(claim_key, ''),
	request_key, coalesce(decide_key, ''), hold_id, coalesce(sent_tx::text, ''), created_at`

func scanWithdrawal(row scannable) (Withdrawal, error) {
	var w Withdrawal
	var sentTx string
	err := row.Scan(&w.ID, &w.TelegramID, &w.Asset, &w.Amount, &w.Fee, &w.Address, &w.Memo, &w.Status,
		&w.TxHash, &w.RejectReason, &w.DecidedBy, &w.DecidedAt,
		&w.ClaimedBy, &w.ClaimedAt, &w.ClaimKey,
		&w.RequestKey, &w.DecideKey, &w.HoldID, &sentTx, &w.CreatedAt)
	w.SentTx = ledger.TxID(sentTx)
	return w, err
}

// NewWithdrawal is what a request supplies.
type NewWithdrawal struct {
	TelegramID  int64
	Owner       ledger.AccountID // the user's TON account
	HoldAccount ledger.AccountID // the user's TON hold account
	Amount      money.Positive
	Fee         int64
	Address     string
	Memo        string
	RequestKey  string
	MaxPending  int
	HoldTxID    ledger.TxID
	At          time.Time
}

// CreateWithdrawal records a request and holds its amount, atomically.
//
// Insufficient funds leaves no row: the hold fails inside the same transaction
// that inserted it. A repeated RequestKey returns the original row with
// replayed = true and holds nothing a second time.
func (s *Store) CreateWithdrawal(ctx context.Context, n NewWithdrawal) (Withdrawal, bool, error) {
	if err := n.Amount.Validate(); err != nil {
		return Withdrawal{}, false, err
	}
	if n.Amount.Asset() != money.AssetTON {
		return Withdrawal{}, false, fmt.Errorf("store: only TON can be withdrawn, not %s", n.Amount.Asset())
	}
	if n.Fee < 0 || n.Fee >= n.Amount.Minor() {
		return Withdrawal{}, false, fmt.Errorf("store: the fee %d must be below the amount %d", n.Fee, n.Amount.Minor())
	}
	if n.RequestKey == "" || n.TelegramID <= 0 || n.MaxPending <= 0 {
		return Withdrawal{}, false, fmt.Errorf("store: a request key, a user and a pending limit are required")
	}
	if n.At.IsZero() {
		n.At = time.Now().UTC()
	}

	dbTx, err := s.pool.Begin(ctx)
	if err != nil {
		return Withdrawal{}, false, fmt.Errorf("store: begin: %w", err)
	}
	defer func() { _ = dbTx.Rollback(ctx) }()

	// Lock the user's accounts first, in sorted order. This serialises every
	// request by the same user, which is what makes the pending-count check
	// below and a retry of the same key safe; it is also the lock the hold
	// posting needs, taken in the order postWithin takes it.
	if _, err := lockAccounts(ctx, dbTx, touchedAccounts([]ledger.Entry{
		{Account: n.Owner}, {Account: n.HoldAccount},
	})); err != nil {
		return Withdrawal{}, false, err
	}

	existing, err := scanWithdrawal(dbTx.QueryRow(ctx,
		`select `+withdrawalColumns+` from withdrawals where request_key = $1`, n.RequestKey))
	switch {
	case err == nil:
		if existing.TelegramID != n.TelegramID || existing.Amount != n.Amount.Minor() ||
			existing.Address != n.Address || existing.Memo != n.Memo {
			return Withdrawal{}, false, fmt.Errorf("%w: key %q belongs to withdrawal %d",
				ErrConflict, n.RequestKey, existing.ID)
		}
		if err := dbTx.Commit(ctx); err != nil {
			return Withdrawal{}, false, fmt.Errorf("store: commit: %w", err)
		}
		return existing, true, nil
	case !errors.Is(err, pgx.ErrNoRows):
		return Withdrawal{}, false, fmt.Errorf("store: read withdrawal by key: %w", err)
	}

	var pending int
	if err := dbTx.QueryRow(ctx,
		`select count(*) from withdrawals where telegram_id = $1 and status in ('pending', 'processing')`,
		n.TelegramID).Scan(&pending); err != nil {
		return Withdrawal{}, false, fmt.Errorf("store: count pending withdrawals: %w", err)
	}
	if pending >= n.MaxPending {
		return Withdrawal{}, false, fmt.Errorf("%w: %d pending, limit %d", ErrWithdrawPendingLimit, pending, n.MaxPending)
	}

	var id int64
	if err := dbTx.QueryRow(ctx, `select nextval(pg_get_serial_sequence('withdrawals', 'id'))`).Scan(&id); err != nil {
		return Withdrawal{}, false, fmt.Errorf("store: allocate withdrawal id: %w", err)
	}
	holdID := WithdrawalHoldID(id)

	if _, err := dbTx.Exec(ctx,
		`insert into withdrawals (id, telegram_id, asset, amount_minor, fee_minor, address, memo,
		                          request_key, hold_id, created_at)
		 values ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)`,
		id, n.TelegramID, string(n.Amount.Asset()), n.Amount.Minor(), n.Fee, n.Address, n.Memo,
		n.RequestKey, string(holdID), n.At); err != nil {
		return Withdrawal{}, false, fmt.Errorf("store: record withdrawal: %w", err)
	}

	// The hold fails with ErrInsufficientFunds when the user cannot cover the
	// amount, and returning that rolls the row back with it.
	if _, _, err := s.placeHoldWithin(ctx, dbTx, holdID, n.HoldTxID,
		fmt.Sprintf("%s:hold", holdID), "withdraw.hold", n.Owner, n.HoldAccount, n.Amount, n.At); err != nil {
		return Withdrawal{}, false, err
	}

	w, err := scanWithdrawal(dbTx.QueryRow(ctx, `select `+withdrawalColumns+` from withdrawals where id = $1`, id))
	if err != nil {
		return Withdrawal{}, false, fmt.Errorf("store: read back withdrawal: %w", err)
	}
	if err := dbTx.Commit(ctx); err != nil {
		return Withdrawal{}, false, fmt.Errorf("store: commit: %w", err)
	}
	return w, false, nil
}

// Decision is an operator's decision on a pending withdrawal.
type Decision struct {
	ID        int64
	DecidedBy string
	DecideKey string
	TxID      ledger.TxID // the ledger transaction this decision posts
	At        time.Time

	// Approve:
	TxHash  string
	Chain   ledger.AccountID // the external account the payout is posted to
	Revenue ledger.AccountID // where the fee goes

	// Reject:
	Reason string
}

// ApproveWithdrawal marks a pending request sent and moves its money out of the
// ledger: the payout (amount - fee) to the external account, the fee to
// revenue, the whole hold consumed.
//
// Exactly one approval can ever succeed. The claim `update ... where status =
// 'pending'` is first, so a second approve, an approve after cancel or reject,
// and an approve racing a cancel all find zero rows and are refused with
// ErrAlreadyDecided. The same key and hash replayed after success answers
// replayed = true instead.
func (s *Store) ApproveWithdrawal(ctx context.Context, d Decision) (Withdrawal, bool, error) {
	if d.TxHash == "" || d.DecidedBy == "" || d.DecideKey == "" || d.Chain == "" || d.Revenue == "" {
		return Withdrawal{}, false, fmt.Errorf("store: approve needs a hash, a decider, a key and the two accounts")
	}
	if d.At.IsZero() {
		d.At = time.Now().UTC()
	}
	return s.decide(ctx, d, WithdrawSent)
}

// ClaimWithdrawal starts the payout: pending → processing, before the operator
// sends anything. No money moves (the hold stays). Exactly one operator can
// claim; the same operator repeating the same key gets replayed = true; anyone
// else, or the same operator with a different key, finds it already claimed
// (ErrAlreadyDecided, naming who). A cancelled, rejected or sent request cannot
// be claimed.
func (s *Store) ClaimWithdrawal(ctx context.Context, id int64, claimedBy, claimKey string, at time.Time) (Withdrawal, bool, error) {
	if claimedBy == "" || claimKey == "" {
		return Withdrawal{}, false, fmt.Errorf("store: a claim needs an operator and a key")
	}
	if at.IsZero() {
		at = time.Now().UTC()
	}
	w, err := scanWithdrawal(s.pool.QueryRow(ctx,
		`update withdrawals set status = 'processing', claimed_by = $2, claimed_at = $3, claim_key = $4
		  where id = $1 and status = 'pending'
		returning `+withdrawalColumns, id, claimedBy, at, claimKey))
	if err == nil {
		return w, false, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return Withdrawal{}, false, fmt.Errorf("store: claim withdrawal %d: %w", id, err)
	}
	cur, err := s.Withdrawal(ctx, id)
	if err != nil {
		return Withdrawal{}, false, err
	}
	if cur.ClaimedBy == claimedBy && cur.ClaimKey == claimKey {
		return cur, true, nil
	}
	if cur.ClaimedBy != "" {
		return cur, false, fmt.Errorf("%w: withdrawal %d is %s, claimed by %s", ErrAlreadyDecided, cur.ID, cur.Status, cur.ClaimedBy)
	}
	return cur, false, fmt.Errorf("%w: withdrawal %d is %s", ErrAlreadyDecided, cur.ID, cur.Status)
}

// RejectWithdrawal marks a pending or processing request rejected (for a
// processing one the operator confirms nothing was sent) and releases its hold.
func (s *Store) RejectWithdrawal(ctx context.Context, d Decision) (Withdrawal, bool, error) {
	if d.Reason == "" || d.DecidedBy == "" || d.DecideKey == "" {
		return Withdrawal{}, false, fmt.Errorf("store: reject needs a reason, a decider and a key")
	}
	if d.At.IsZero() {
		d.At = time.Now().UTC()
	}
	return s.decide(ctx, d, WithdrawRejected)
}

// CancelWithdrawal lets a user cancel their own pending request. A cancel of
// an already-cancelled request is a replay; of a sent or rejected one,
// ErrNotCancellable; of someone else's, ErrWithdrawalNotFound.
func (s *Store) CancelWithdrawal(ctx context.Context, telegramID, id int64, txID ledger.TxID, at time.Time) (Withdrawal, bool, error) {
	if at.IsZero() {
		at = time.Now().UTC()
	}
	return s.decide(ctx, Decision{
		ID: id, DecidedBy: fmt.Sprintf("user:%d", telegramID), TxID: txID, At: at,
	}, WithdrawCancelled, telegramID)
}

func (s *Store) decide(ctx context.Context, d Decision, to string, owner ...int64) (Withdrawal, bool, error) {
	// approve is legal only from processing; reject from either open state;
	// cancel only from pending.
	from := []string{WithdrawPending}
	switch to {
	case WithdrawSent:
		from = []string{WithdrawProcessing}
	case WithdrawRejected:
		from = []string{WithdrawPending, WithdrawProcessing}
	}

	dbTx, err := s.pool.Begin(ctx)
	if err != nil {
		return Withdrawal{}, false, fmt.Errorf("store: begin: %w", err)
	}
	defer func() { _ = dbTx.Rollback(ctx) }()

	// (1) The claim. It takes the row lock and succeeds for one caller only.
	var (
		sentTx  any
		hash    any
		reason  any
		decKey  any
		ownerID any
	)
	if len(owner) > 0 {
		ownerID = owner[0]
	}
	if to == WithdrawSent {
		sentTx, hash = string(d.TxID), d.TxHash
	}
	if to == WithdrawRejected {
		reason = d.Reason
	}
	if d.DecideKey != "" {
		decKey = d.DecideKey
	}
	w, err := scanWithdrawal(dbTx.QueryRow(ctx,
		`update withdrawals
		    set status = $2::withdrawal_status, tx_hash = $3, reject_reason = $4,
		        decided_by = $5, decided_at = $6, decide_key = $7, sent_tx = $8::uuid
		  where id = $1 and status::text = any($10) and ($9::bigint is null or telegram_id = $9::bigint)
		returning `+withdrawalColumns,
		d.ID, to, hash, reason, d.DecidedBy, d.At, decKey, sentTx, ownerID, from))
	if err != nil {
		var pgErr *pgconn.PgError
		switch {
		case errors.As(err, &pgErr) && pgErr.Code == "23505" && pgErr.ConstraintName == "withdrawals_tx_hash_key":
			return Withdrawal{}, false, fmt.Errorf("%w: %s", ErrDuplicateTxHash, d.TxHash)
		case errors.Is(err, pgx.ErrNoRows):
			return s.explainRefusal(ctx, dbTx, d, to, owner...)
		default:
			return Withdrawal{}, false, fmt.Errorf("store: claim withdrawal %d: %w", d.ID, err)
		}
	}

	// (2) The money, in the same transaction as the claim.
	hold := WithdrawalHoldID(w.ID)
	switch to {
	case WithdrawSent:
		if err := s.captureWithdrawal(ctx, dbTx, w, d); err != nil {
			return Withdrawal{}, false, err
		}
	default:
		if _, _, err := s.releaseHoldWithin(ctx, dbTx, hold, d.TxID,
			fmt.Sprintf("%s:release", hold), "withdraw.release", d.At); err != nil {
			return Withdrawal{}, false, err
		}
	}

	// (3) The notice, in the same transaction: a decision cannot lose it, and
	// a rolled-back decision leaves none. A user's own cancel is not announced.
	if to == WithdrawSent || to == WithdrawRejected {
		if err := insertNoticeWithin(ctx, dbTx, w, to); err != nil {
			return Withdrawal{}, false, err
		}
	}

	if err := dbTx.Commit(ctx); err != nil {
		return Withdrawal{}, false, fmt.Errorf("store: commit: %w", err)
	}
	return w, false, nil
}

// explainRefusal runs when the claim matched nothing, and says why. It is
// still inside the transaction, so what it reads is what the claim saw.
func (s *Store) explainRefusal(ctx context.Context, dbTx pgx.Tx, d Decision, to string, owner ...int64) (Withdrawal, bool, error) {
	cur, err := scanWithdrawal(dbTx.QueryRow(ctx,
		`select `+withdrawalColumns+` from withdrawals where id = $1`, d.ID))
	if errors.Is(err, pgx.ErrNoRows) {
		return Withdrawal{}, false, fmt.Errorf("%w: %d", ErrWithdrawalNotFound, d.ID)
	}
	if err != nil {
		return Withdrawal{}, false, fmt.Errorf("store: read withdrawal %d: %w", d.ID, err)
	}
	if len(owner) > 0 && cur.TelegramID != owner[0] {
		return Withdrawal{}, false, fmt.Errorf("%w: %d", ErrWithdrawalNotFound, d.ID)
	}

	switch to {
	case WithdrawCancelled:
		if cur.Status == WithdrawCancelled {
			return cur, true, nil
		}
		return cur, false, fmt.Errorf("%w: withdrawal %d is %s", ErrNotCancellable, cur.ID, cur.Status)
	default:
		if to == WithdrawSent && cur.Status == WithdrawPending {
			return cur, false, fmt.Errorf("%w: withdrawal %d is pending; claim it before approving", ErrNotClaimed, cur.ID)
		}
		// The same decision with the same key is a retry, not a second decision.
		if cur.Status == to && cur.DecideKey == d.DecideKey &&
			(to != WithdrawSent || cur.TxHash == d.TxHash) &&
			(to != WithdrawRejected || cur.RejectReason == d.Reason) {
			return cur, true, nil
		}
		return cur, false, fmt.Errorf("%w: withdrawal %d is %s", ErrAlreadyDecided, cur.ID, cur.Status)
	}
}

// captureWithdrawal consumes the hold: payout to the external account, fee to
// revenue. Nothing is left in the hold account and nothing is created.
func (s *Store) captureWithdrawal(ctx context.Context, dbTx pgx.Tx, w Withdrawal, d Decision) error {
	hold, found, err := readHold(ctx, dbTx, w.HoldID, true)
	if err != nil {
		return err
	}
	if !found {
		return fmt.Errorf("%w: %q", ErrHoldNotFound, w.HoldID)
	}
	if hold.State != ledger.HoldStateHeld {
		return fmt.Errorf("%w: hold %q is %s", ErrHoldSettled, w.HoldID, hold.State)
	}
	if hold.Amount.Minor() != w.Amount || hold.Amount.Asset() != w.Asset {
		return fmt.Errorf("store: withdrawal %d is for %d %s but its hold reserves %d %s",
			w.ID, w.Amount, w.Asset, hold.Amount.Minor(), hold.Amount.Asset())
	}

	debit, err := hold.Amount.Neg()
	if err != nil {
		return err
	}
	payout, err := money.New(w.Asset, w.Payout())
	if err != nil {
		return err
	}
	entries := []ledger.Entry{
		{Account: hold.HoldAccount, Amount: debit},
		{Account: d.Chain, Amount: payout},
	}
	if w.Fee > 0 {
		fee, err := money.New(w.Asset, w.Fee)
		if err != nil {
			return err
		}
		entries = append(entries, ledger.Entry{Account: d.Revenue, Amount: fee})
	}
	if _, err := s.postWithin(ctx, dbTx, ledger.Transaction{
		ID:             d.TxID,
		IdempotencyKey: fmt.Sprintf("%s:sent", w.HoldID),
		Reason:         "withdraw.sent",
		CreatedAt:      d.At,
		Entries:        entries,
	}); err != nil {
		return err
	}
	if _, err := dbTx.Exec(ctx,
		`update holds set state = 'captured', captured_minor = $2, settle_tx = $3, settled_at = $4 where id = $1`,
		string(w.HoldID), w.Amount, string(d.TxID), d.At); err != nil {
		return fmt.Errorf("store: settle hold %q: %w", w.HoldID, err)
	}
	return nil
}

// ── reading ────────────────────────────────────────────────────────────────

// Withdrawal reads one request.
func (s *Store) Withdrawal(ctx context.Context, id int64) (Withdrawal, error) {
	w, err := scanWithdrawal(s.pool.QueryRow(ctx, `select `+withdrawalColumns+` from withdrawals where id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return Withdrawal{}, fmt.Errorf("%w: %d", ErrWithdrawalNotFound, id)
	}
	if err != nil {
		return Withdrawal{}, fmt.Errorf("store: read withdrawal %d: %w", id, err)
	}
	return w, nil
}

// WithdrawalFilter selects a page of requests.
type WithdrawalFilter struct {
	TelegramID int64  // 0 = every user
	Status     string // "" = every status
	Before     int64  // only ids below this; 0 = from the newest
	Limit      int
}

// Withdrawals lists requests, newest first, and the cursor for the next page.
func (s *Store) Withdrawals(ctx context.Context, f WithdrawalFilter) ([]Withdrawal, int64, error) {
	if f.Limit <= 0 {
		f.Limit = 20
	}
	rows, err := s.pool.Query(ctx,
		`select `+withdrawalColumns+` from withdrawals
		  where ($1::bigint = 0 or telegram_id = $1::bigint)
		    and ($2::text = '' or status::text = $2::text)
		    and ($3::bigint = 0 or id < $3::bigint)
		  order by id desc limit $4`,
		f.TelegramID, f.Status, f.Before, f.Limit+1)
	if err != nil {
		return nil, 0, fmt.Errorf("store: list withdrawals: %w", err)
	}
	defer rows.Close()
	var out []Withdrawal
	for rows.Next() {
		w, err := scanWithdrawal(rows)
		if err != nil {
			return nil, 0, fmt.Errorf("store: list withdrawals: %w", err)
		}
		out = append(out, w)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	var next int64
	if len(out) > f.Limit {
		out = out[:f.Limit]
		next = out[len(out)-1].ID
	}
	return out, next, nil
}

// WithdrawalTotals are the aggregate payout figures.
type WithdrawalTotals struct {
	// Pending* include processing: a claimed payout may already be on chain.
	PendingCount  int64
	PendingPayout int64
	// Processing* are the claimed subset.
	ProcessingCount  int64
	ProcessingPayout int64
	SentCount        int64
	SentPayout       int64
}

// WithdrawalTotals sums payouts (amount - fee) of open (pending + processing)
// and sent requests.
func (s *Store) WithdrawalTotals(ctx context.Context) (WithdrawalTotals, error) {
	var t WithdrawalTotals
	err := s.pool.QueryRow(ctx,
		`select count(*) filter (where status in ('pending', 'processing')),
		        coalesce(sum(amount_minor - fee_minor) filter (where status in ('pending', 'processing')), 0)::bigint,
		        count(*) filter (where status = 'processing'),
		        coalesce(sum(amount_minor - fee_minor) filter (where status = 'processing'), 0)::bigint,
		        count(*) filter (where status = 'sent'),
		        coalesce(sum(amount_minor - fee_minor) filter (where status = 'sent'), 0)::bigint
		   from withdrawals`).Scan(&t.PendingCount, &t.PendingPayout, &t.ProcessingCount, &t.ProcessingPayout, &t.SentCount, &t.SentPayout)
	if err != nil {
		return WithdrawalTotals{}, fmt.Errorf("store: withdrawal totals: %w", err)
	}
	return t, nil
}

// WithdrawalHoldMismatch is a withdrawal whose row and hold disagree.
type WithdrawalHoldMismatch struct {
	ID     int64
	Status string
}

// AuditWithdrawals returns withdrawals whose state and hold part company
// (migration 0005's withdrawal_holds_mismatch). In a correct system it is
// empty.
func (s *Store) AuditWithdrawals(ctx context.Context) ([]WithdrawalHoldMismatch, error) {
	rows, err := s.pool.Query(ctx, `select withdrawal_id, status::text from withdrawal_holds_mismatch()`)
	if err != nil {
		return nil, fmt.Errorf("store: audit withdrawals: %w", err)
	}
	defer rows.Close()
	var out []WithdrawalHoldMismatch
	for rows.Next() {
		var m WithdrawalHoldMismatch
		if err := rows.Scan(&m.ID, &m.Status); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, rows.Err()
}
