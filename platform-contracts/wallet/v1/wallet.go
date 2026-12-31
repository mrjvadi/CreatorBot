// Package walletv1 is the wallet's contract: what other services may ask it to
// do, and in what shape.
//
// # Why this is not called pay.v2
//
// botpay answers subjects named `pay.balance`, `pay.deduct` and so on, with
// amounts as float64 TON. Those subjects keep working exactly as they are —
// botmanager, ads-bot, revenue-service and every deployed product bot speak
// them today, and breaking them all at once to fix a serialization choice is
// not a trade worth making. The wallet serves them through a shim that lives
// inside the wallet itself, because a compatibility layer is transitional and
// does not belong in the repository of durable contracts.
//
// This package is the durable one. It follows the ecosystem's subject
// convention (G-12), carries amounts as integer minor units, and is what new
// callers use and old callers migrate to.
//
// # Every mutating call is idempotent
//
// Each command carries an IdempotencyKey, and the wallet's ledger honours it by
// replaying the original result rather than applying the effect twice. That is
// what lets a caller retry a timed-out request without reasoning about whether
// the first attempt landed. A caller that generates a fresh key per attempt has
// defeated the mechanism: the key must be derived from the thing being paid
// for, so that a retry produces the identical request.
package walletv1

import (
	"fmt"
	"strings"
	"time"

	moneyv1 "github.com/mrjvadi/platform-contracts/money/v1"
)

// Service is the wallet's identity in a subject.
const Service = "wallet"

// Subjects, following svc.v1.<service>.<endpoint> (G-12).
//
// Each is documented with the metadata every contract must record (PC-05):
// who publishes, who consumes, the kind, the timeout, and whether a retry is
// safe.
const (
	// SubjOpen opens a zero-balance user wallet.
	// producer: walletbot · consumer: wallet · timeout: 2s · retry: safe
	SubjOpen = "svc.v1.wallet.open"

	// SubjBalance — query. Reads a party's balances, one per asset.
	// producer: any service · consumer: wallet · timeout: 2s · retry: safe
	SubjBalance = "svc.v1.wallet.balance"

	// SubjTransfer — command. Moves value between two parties.
	// timeout: 5s · retry: safe with the same key
	SubjTransfer = "svc.v1.wallet.transfer"

	// SubjPay — command. Charges a price, drawing on the spend order
	// (internal credit first, then TON).
	// timeout: 5s · retry: safe with the same key
	SubjPay = "svc.v1.wallet.pay"

	// SubjHold — command. Reserves an amount without charging it.
	// timeout: 5s · retry: safe with the same key
	SubjHold = "svc.v1.wallet.hold"

	// SubjCapture — command. Consumes a hold, moving it to a destination.
	// timeout: 5s · retry: safe with the same key
	SubjCapture = "svc.v1.wallet.capture"

	// SubjRelease — command. Cancels a hold and returns the funds.
	// timeout: 5s · retry: safe with the same key
	SubjRelease = "svc.v1.wallet.release"

	// SubjStatement — query. A user's own ledger entries, newest first, cursor
	// paginated (StatementRequest / StatementReply).
	// producer: walletbot, panel · consumer: wallet · timeout: 3s · retry: safe
	// idempotency: read only · authorization: service HMAC + wallet service list
	// correlation: none; the cursor is the entry sequence, not a page number
	SubjStatement = "svc.v1.wallet.statement"

	// SubjP2P — command. Moves TON from one user to another user. A separate
	// subject from SubjTransfer, so the Telegram bot never holds the general
	// transfer subject (which can debit the treasury, a user, anything the
	// debit policy lists). Only service id "walletbot" may call it, and the
	// wallet itself enforces a per-sender daily cap.
	// producer: walletbot · consumer: wallet · timeout: 5s · retry: safe with
	// the same key (a replay returns the original and consumes no cap)
	// idempotency: IdempotencyKey, scoped by service id
	// authorization: service HMAC + service id == "walletbot"
	SubjP2P = "svc.v1.wallet.p2p"

	// SubjWithdrawRequest — command. Asks to withdraw TON to an address. The
	// amount is held at once; an operator approves in the panel and sends it by
	// hand. Nothing here sends on-chain.
	// producer: walletbot · consumer: wallet · timeout: 5s · retry: safe with
	// the same key (returns the original request, opens no second one)
	// idempotency: IdempotencyKey, scoped by service id, stored on the row
	// authorization: service HMAC + service id == "walletbot"
	SubjWithdrawRequest = "svc.v1.wallet.withdraw.request"

	// SubjLimits — query. The limits the wallet enforces on a person's own
	// transfers and withdrawals, so a front end can show them without keeping
	// a copy that could drift from the wallet's configuration. With a
	// telegram_id it also says how much of that person's daily transfer
	// allowance is left today (LimitsRequest / LimitsReply).
	// producer: walletbot, panel · consumer: wallet · timeout: 2s · retry: safe
	// idempotency: read only · authorization: service HMAC + wallet service list
	// correlation: none; the answer is the configuration at the moment of asking
	SubjLimits = "svc.v1.wallet.limits"

	// SubjTonQuote — query. Converts a Toman price to nanoTON at the live
	// rate walletd reads from baseprog's currency service
	// (svc.v1.currency.symbol, symbol "gram"). This is the one shared
	// Toman-to-TON path: no bot or panel keeps its own rate. No fresh
	// rate means the query fails; there is no guessed-rate quote.
	// producer: creator, panel, walletbot · consumer: wallet · timeout: 3s
	// retry: safe · idempotency: read only
	// authorization: service HMAC + wallet reader/totals service list
	SubjTonQuote = "svc.v1.wallet.ton.quote"

	// SubjNoticesClaim — command. Leases up to `limit` undelivered user notices
	// (a withdrawal was sent or rejected) to the caller for two minutes, so a
	// Telegram front end can tell the user. walletd never holds a Telegram
	// token: it writes each notice in the same transaction as the decision (a
	// transactional outbox) and the bot comes to get them. Rows are taken with
	// FOR UPDATE SKIP LOCKED, so two bot replicas never receive the same row.
	// producer: walletbot · consumer: wallet · timeout: 5s · retry: safe (an
	// unacknowledged lease simply expires and the row comes round again)
	// idempotency: none needed; a claim only leases · authorization: service
	// HMAC + service id == "walletbot"
	// delivery: AT LEAST ONCE. A crash between the Telegram send and the ack
	// repeats the message after the lease; it is never lost.
	SubjNoticesClaim = "svc.v1.wallet.notices.claim"

	// SubjNoticesAck — command. Settles a notice: delivered and dead finish it,
	// retry releases the lease so it is claimed again (until the attempt cap,
	// after which it is dead). Idempotent: a finished notice keeps its first
	// outcome.
	// producer: walletbot · consumer: wallet · timeout: 3s · retry: safe
	// idempotency: the notice's own state · authorization: service HMAC +
	// service id == "walletbot"
	SubjNoticesAck = "svc.v1.wallet.notices.ack"

	// SubjWithdrawals — query. A user's own withdrawal requests, newest first.
	// producer: walletbot, panel · consumer: wallet · timeout: 3s · retry: safe
	// idempotency: read only · authorization: service HMAC + wallet service list
	SubjWithdrawals = "svc.v1.wallet.withdrawals"

	// SubjWithdrawCancel — command. The user cancels their own request, only
	// while it is pending; the hold is released.
	// producer: walletbot · consumer: wallet · timeout: 5s · retry: safe (a
	// second cancel of a cancelled request answers Replayed)
	// idempotency: the request's own state; IdempotencyKey is carried for the
	// ledger posting · authorization: service HMAC + service id == "walletbot"
	SubjWithdrawCancel = "svc.v1.wallet.withdraw.cancel"

	// SubjAdminWithdrawals — query. Every user's withdrawal requests, paged,
	// optionally by status. Operator only: the bot roles get no admin subject.
	// producer: panel · consumer: wallet · timeout: 3s · retry: safe
	// idempotency: read only · authorization: service HMAC + service id in the
	// wallet's admin list (default "panel")
	SubjAdminWithdrawals = "svc.v1.wallet.admin.withdrawals"

	// SubjAdminWithdrawClaim — command. "Start payout": the operator claims a
	// pending request BEFORE sending the TON (pending → processing). From then
	// on the user can no longer cancel it, which is what stops a user from
	// seeing the TON arrive and cancelling to keep both. Atomic on
	// status = 'pending': exactly one operator can claim.
	// producer: panel · consumer: wallet · timeout: 5s · retry: safe with the
	// same key by the same operator (answers Replayed); a claim by anyone else
	// is refused with already_decided
	// idempotency: IdempotencyKey stored with the claim
	// authorization: service HMAC + service id in the wallet's admin list
	SubjAdminWithdrawClaim = "svc.v1.wallet.admin.withdraw.claim"

	// SubjAdminWithdrawDecide — command. Approves (the operator sent the TON
	// by hand and supplies the transaction hash; only from processing, so the
	// request must have been claimed first) or rejects (with a reason; from
	// pending or processing) a request. Exactly one decision can ever be made.
	// producer: panel · consumer: wallet · timeout: 5s · retry: safe with the
	// same key and the same decision (answers Replayed); any other second
	// decision is refused with already_decided
	// idempotency: IdempotencyKey stored with the decision
	// authorization: service HMAC + service id in the wallet's admin list
	SubjAdminWithdrawDecide = "svc.v1.wallet.admin.withdraw.decide"

	// SubjAdminWithdrawTotals — query. How much TON is waiting for an operator
	// and how much has been sent, so creator's reconciler can tell a payout
	// from a loss. No addresses, no users.
	// producer: panel, creator · consumer: wallet · timeout: 3s · retry: safe
	// idempotency: read only · authorization: service HMAC + service id in the
	// wallet's totals list (default "panel", "creator")
	SubjAdminWithdrawTotals = "svc.v1.wallet.admin.withdraw.totals"

	// SubjQueue is the queue group, so several wallet instances share the load.
	SubjQueue = "wallet-workers"
)

// Events the wallet publishes. An event is a fact: past tense, cannot be
// rejected, and carries no instruction (G-11).
const (
	// EventBalanceChanged — a party's balance moved, for any reason. Consumers
	// use it to invalidate a cached balance; it is not a payment notification.
	EventBalanceChanged = "event.wallet.balance.changed.v1"

	// EventHoldSettled — a hold was captured or released.
	EventHoldSettled = "event.wallet.hold.settled.v1"
)

// ── reasons a call is refused ──────────────────────────────────────────────

// Reasons the wallet attaches to a refusal, in errorsv1's DetailReason.
//
// A code says what class of failure this is; these say which one. The first
// three all arrive as CodeFailedPrecondition, because they are all "your
// request was well formed and the world is not in a state where I can do it" —
// and they call for completely different behaviour. A purchase saga turns
// insufficient funds into a refused purchase and tells the buyer; it treats a
// hold that was already settled as a sign that it is re-running a step that
// finished, and carries on; it treats a disabled asset as an operator problem
// and stops.
//
// Without these a caller would have to match on message text, which is not a
// contract: it gets reworded, translated, or has an id appended to it, and the
// caller breaks silently.
const (
	// ReasonInsufficientFunds — the party cannot cover the amount. A normal
	// outcome of asking to spend, not a malfunction.
	ReasonInsufficientFunds = "insufficient_funds"

	// ReasonHoldSettled — the hold has already been captured or released.
	ReasonHoldSettled = "hold_settled"

	// ReasonHoldNotFound — no such reservation. Arrives as CodeNotFound.
	ReasonHoldNotFound = "hold_not_found"

	// ReasonAssetDisabled — the asset exists but is not currently usable.
	ReasonAssetDisabled = "asset_disabled"

	// ReasonNotWithdrawable — the asset may be spent inside the platform but
	// cannot leave it. Internal credit is the case this exists for.
	ReasonNotWithdrawable = "not_withdrawable"

	// ReasonKeyReused — the idempotency key was already used for different
	// work. Arrives as CodeConflict. It means the caller derived the same key
	// for two different requests, which is a bug in the caller, not a
	// transient failure to retry.
	ReasonKeyReused = "key_reused"

	// ReasonRecipientUnknown — the P2P recipient has no wallet account. A
	// mistyped id must not strand money, so the wallet never opens an account
	// for a recipient. Arrives as CodeFailedPrecondition.
	ReasonRecipientUnknown = "recipient_unknown"

	// ReasonSelfTransfer — sender and recipient are the same user.
	// Arrives as CodeInvalidArgument.
	ReasonSelfTransfer = "self_transfer"

	// ReasonDailyCapExceeded — this transfer would take the sender over the
	// per-day P2P limit (UTC day). Arrives as CodeFailedPrecondition.
	ReasonDailyCapExceeded = "daily_cap_exceeded"

	// ReasonP2POverLimit — the single transfer is larger than the per-transfer
	// maximum. Arrives as CodeInvalidArgument.
	ReasonP2POverLimit = "p2p_over_limit"

	// ReasonUnsupportedAsset — P2P and withdrawals are TON only.
	// Arrives as CodeInvalidArgument.
	ReasonUnsupportedAsset = "unsupported_asset"

	// ReasonWithdrawBelowMin — the amount is under the minimum withdrawal.
	// Arrives as CodeInvalidArgument.
	ReasonWithdrawBelowMin = "withdraw_below_min"

	// ReasonBadAddress — the address is not a mainnet TON user-friendly
	// address with a valid checksum. A wrong address burns money, so the wallet
	// refuses rather than guesses. Arrives as CodeInvalidArgument.
	ReasonBadAddress = "bad_address"

	// ReasonBadMemo — the memo is too long or holds control characters.
	// Arrives as CodeInvalidArgument.
	ReasonBadMemo = "bad_memo"

	// ReasonBadTxHash — an approval without a usable transaction hash.
	// Arrives as CodeInvalidArgument.
	ReasonBadTxHash = "bad_tx_hash"

	// ReasonDuplicateTxHash — that transaction hash already settles another
	// withdrawal. Arrives as CodeFailedPrecondition.
	ReasonDuplicateTxHash = "duplicate_tx_hash"

	// ReasonWithdrawPendingLimit — the user already has the maximum number of
	// pending withdrawal requests. Arrives as CodeFailedPrecondition.
	ReasonWithdrawPendingLimit = "withdraw_pending_limit"

	// ReasonNotCancellable — only a pending request can be cancelled; once an
	// operator has claimed it (processing) the user can no longer cancel.
	// Arrives as CodeFailedPrecondition.
	ReasonNotCancellable = "not_cancellable"

	// ReasonAlreadyDecided — the request is no longer pending (approved,
	// rejected or cancelled) and a different decision was attempted.
	// Arrives as CodeFailedPrecondition.
	ReasonAlreadyDecided = "already_decided"

	// ReasonNotClaimed — approving needs the request to be claimed first
	// (SubjAdminWithdrawClaim). Arrives as CodeFailedPrecondition.
	ReasonNotClaimed = "not_claimed"

	// ReasonWithdrawalNotFound — no such withdrawal for that user.
	// Arrives as CodeNotFound.
	ReasonWithdrawalNotFound = "withdrawal_not_found"

	// ReasonServiceNotAllowed — the calling service may not use this subject.
	// Arrives as CodePermissionDenied.
	ReasonServiceNotAllowed = "service_not_allowed"

	// ReasonNoticeNotFound — an ack named a notice that does not exist.
	ReasonNoticeNotFound = "notice_not_found"
)

// ── shared request metadata ────────────────────────────────────────────────

// Caller identifies the service making a request and proves it is entitled to.
//
// The ServiceKey is an HMAC of ServiceID under a master secret only the trusted
// central services hold. It is carried on every request because NATS itself has
// no per-subject authorization in this deployment (G-31): until it does, this
// key is what stands between a NATS client and the ability to mint balances.
// A responder that finds no master secret configured must refuse everything
// rather than let a misconfiguration open the door (G-32).
type Caller struct {
	ServiceID  string `json:"service_id"`
	ServiceKey string `json:"service_key"`
}

// Validate checks the caller identified itself.
func (c Caller) Validate() error {
	switch {
	case c.ServiceID == "":
		return fmt.Errorf("walletv1: service_id is required")
	case strings.ContainsAny(c.ServiceID, " \t\n"):
		return fmt.Errorf("walletv1: service_id %q must not contain whitespace", c.ServiceID)
	case c.ServiceKey == "":
		return fmt.Errorf("walletv1: service_key is required")
	}
	return nil
}

// Party identifies whose money is moving.
//
// It is a pair rather than a bare id so that the wallet is not tied to Telegram:
// a subscriber today is a telegram user, and the wallet should not have to
// change when something else needs a balance.
type Party struct {
	// Kind is what sort of holder this is: "user", "system", "external".
	Kind string `json:"kind"`

	// ID is the holder's identifier within that kind — for a telegram user,
	// the numeric id as a string.
	ID string `json:"id"`
}

// Party kinds.
const (
	PartyUser     = "user"
	PartySystem   = "system"
	PartyExternal = "external"
)

// Validate checks a party is addressable.
func (p Party) Validate() error {
	switch p.Kind {
	case PartyUser, PartySystem, PartyExternal:
	default:
		return fmt.Errorf("walletv1: unknown party kind %q", p.Kind)
	}
	if p.ID == "" {
		return fmt.Errorf("walletv1: party id is required")
	}
	return nil
}

func (p Party) String() string { return p.Kind + ":" + p.ID }

// ── balance ────────────────────────────────────────────────────────────────

// BalanceRequest asks for a party's balances.
type BalanceRequest struct {
	Caller Caller `json:"caller"`
	Party  Party  `json:"party"`
}

// Validate checks the request.
func (r BalanceRequest) Validate() error {
	if err := r.Caller.Validate(); err != nil {
		return err
	}
	return r.Party.Validate()
}

// BalanceReply reports what a party holds.
//
// Spendable and Withdrawable are separate numbers on purpose. botpay reported
// one "total" that added TON and internal credit together, which meant nothing
// downstream could tell how much of a balance could actually be cashed out.
type BalanceReply struct {
	// PerAsset is the balance in each asset the party holds.
	PerAsset []moneyv1.Amount `json:"per_asset"`

	// Spendable is what the party could pay with, across every asset in the
	// spend order, expressed in the unit of account.
	Spendable moneyv1.Amount `json:"spendable"`

	// Withdrawable is the part of that which could leave the wallet. Internal
	// credit counts toward Spendable and never toward this.
	Withdrawable moneyv1.Amount `json:"withdrawable"`
}

// ── transfer and pay ───────────────────────────────────────────────────────

// TransferRequest moves value from one party to another.
type TransferRequest struct {
	Caller         Caller           `json:"caller"`
	IdempotencyKey string           `json:"idempotency_key"`
	From           Party            `json:"from"`
	To             Party            `json:"to"`
	Amount         moneyv1.Positive `json:"amount"`

	// Reason is a stable machine-readable label, e.g. "deposit", "refund".
	Reason string `json:"reason"`
}

// Validate checks the request.
func (r TransferRequest) Validate() error {
	if err := r.Caller.Validate(); err != nil {
		return err
	}
	if err := requireKey(r.IdempotencyKey); err != nil {
		return err
	}
	if err := r.From.Validate(); err != nil {
		return fmt.Errorf("walletv1: from: %w", err)
	}
	if err := r.To.Validate(); err != nil {
		return fmt.Errorf("walletv1: to: %w", err)
	}
	if r.From == r.To {
		return fmt.Errorf("walletv1: from and to are the same party %s", r.From)
	}
	if err := r.Amount.Validate(); err != nil {
		return err
	}
	return requireReason(r.Reason)
}

// PayRequest charges a price, drawing on the spend order.
type PayRequest struct {
	Caller         Caller           `json:"caller"`
	IdempotencyKey string           `json:"idempotency_key"`
	Payer          Party            `json:"payer"`
	Payee          Party            `json:"payee"`
	Price          moneyv1.Positive `json:"price"`
	Reason         string           `json:"reason"`
}

// Validate checks the request.
func (r PayRequest) Validate() error {
	if err := r.Caller.Validate(); err != nil {
		return err
	}
	if err := requireKey(r.IdempotencyKey); err != nil {
		return err
	}
	if err := r.Payer.Validate(); err != nil {
		return fmt.Errorf("walletv1: payer: %w", err)
	}
	if err := r.Payee.Validate(); err != nil {
		return fmt.Errorf("walletv1: payee: %w", err)
	}
	if err := r.Price.Validate(); err != nil {
		return err
	}
	return requireReason(r.Reason)
}

// PayReply reports what a payment drew on.
type PayReply struct {
	TransactionID string `json:"transaction_id"`

	// Replayed is true when this key had already been honoured and the
	// original result was returned unchanged. It is not an error: a caller
	// retrying after a timeout should see this and carry on.
	Replayed bool `json:"replayed"`

	// Drawn shows which asset covered which part of the price, so a receipt
	// can say "3 credit and 2 TON" rather than a single opaque figure.
	Drawn []moneyv1.Amount `json:"drawn"`
}

// ── holds ──────────────────────────────────────────────────────────────────

// HoldRequest reserves an amount without charging it.
type HoldRequest struct {
	Caller         Caller `json:"caller"`
	IdempotencyKey string `json:"idempotency_key"`

	// HoldID is chosen by the caller and must be derived from whatever the
	// hold is for, so that a retry addresses the same reservation instead of
	// opening a second one.
	HoldID string           `json:"hold_id"`
	Party  Party            `json:"party"`
	Amount moneyv1.Positive `json:"amount"`
	Reason string           `json:"reason"`
}

// Validate checks the request.
func (r HoldRequest) Validate() error {
	if err := r.Caller.Validate(); err != nil {
		return err
	}
	if err := requireKey(r.IdempotencyKey); err != nil {
		return err
	}
	if r.HoldID == "" {
		return fmt.Errorf("walletv1: hold_id is required")
	}
	if err := r.Party.Validate(); err != nil {
		return err
	}
	if err := r.Amount.Validate(); err != nil {
		return err
	}
	return requireReason(r.Reason)
}

// CaptureRequest consumes a hold.
type CaptureRequest struct {
	Caller         Caller `json:"caller"`
	IdempotencyKey string `json:"idempotency_key"`
	HoldID         string `json:"hold_id"`

	// Destination is where the captured value goes.
	Destination Party `json:"destination"`

	// Amount may be less than the hold; the remainder returns to the holder in
	// the same transaction, so nothing is stranded.
	Amount moneyv1.Positive `json:"amount"`
}

// Validate checks the request.
func (r CaptureRequest) Validate() error {
	if err := r.Caller.Validate(); err != nil {
		return err
	}
	if err := requireKey(r.IdempotencyKey); err != nil {
		return err
	}
	if r.HoldID == "" {
		return fmt.Errorf("walletv1: hold_id is required")
	}
	if err := r.Destination.Validate(); err != nil {
		return err
	}
	return r.Amount.Validate()
}

// ReleaseRequest cancels a hold and returns the funds.
type ReleaseRequest struct {
	Caller         Caller `json:"caller"`
	IdempotencyKey string `json:"idempotency_key"`
	HoldID         string `json:"hold_id"`
}

// Validate checks the request.
func (r ReleaseRequest) Validate() error {
	if err := r.Caller.Validate(); err != nil {
		return err
	}
	if err := requireKey(r.IdempotencyKey); err != nil {
		return err
	}
	if r.HoldID == "" {
		return fmt.Errorf("walletv1: hold_id is required")
	}
	return nil
}

// HoldReply reports the state of a hold after a command.
type HoldReply struct {
	HoldID        string `json:"hold_id"`
	TransactionID string `json:"transaction_id"`
	State         string `json:"state"`
	Replayed      bool   `json:"replayed"`
}

// Hold states as they appear on the wire.
const (
	HoldHeld     = "held"
	HoldCaptured = "captured"
	HoldReleased = "released"
)

// ── statement ──────────────────────────────────────────────────────────────

// Statement page sizes.
const (
	StatementDefaultLimit = 20
	StatementMaxLimit     = 100
)

// StatementRequest asks for a user's own ledger entries, newest first.
type StatementRequest struct {
	Caller     Caller `json:"caller"`
	TelegramID int64  `json:"telegram_id"`

	// Limit is the page size; 0 means StatementDefaultLimit.
	Limit int `json:"limit,omitempty"`

	// Before is the cursor: only entries with Seq < Before are returned. Zero
	// means "from the newest". Pass the previous reply's NextBefore.
	Before int64 `json:"before,omitempty"`
}

// Validate checks the request.
func (r StatementRequest) Validate() error {
	if err := r.Caller.Validate(); err != nil {
		return err
	}
	if r.TelegramID <= 0 {
		return fmt.Errorf("walletv1: telegram_id must be positive")
	}
	return validPage(r.Limit, r.Before)
}

// StatementEntry is one line of a user's statement. Amount is signed from the
// user's side: negative is money leaving the user's TON or credit balance.
type StatementEntry struct {
	Seq           int64  `json:"seq"`
	TransactionID string `json:"transaction_id"`

	// Reason is the machine-readable label of the movement: "deposit",
	// "p2p", "withdraw.hold", "withdraw.release", "withdraw.sent", ...
	Reason       string         `json:"reason"`
	Amount       moneyv1.Amount `json:"amount"`
	BalanceAfter moneyv1.Amount `json:"balance_after"`

	// Counterparty is the other account of the movement when there is exactly
	// one (for P2P, the other user's account), and empty otherwise.
	Counterparty string    `json:"counterparty,omitempty"`
	At           time.Time `json:"at"`
}

// StatementReply is one page.
type StatementReply struct {
	Entries []StatementEntry `json:"entries"`

	// NextBefore is the cursor for the next (older) page; zero when this was
	// the last page.
	NextBefore int64 `json:"next_before,omitempty"`
}

// ── P2P ────────────────────────────────────────────────────────────────────

// P2PRequest moves TON from one user to another.
type P2PRequest struct {
	Caller         Caller `json:"caller"`
	IdempotencyKey string `json:"idempotency_key"`

	FromTelegramID int64 `json:"from_telegram_id"`
	ToTelegramID   int64 `json:"to_telegram_id"`

	// Asset must equal Amount's asset; the wallet accepts TON only.
	Asset  moneyv1.Asset    `json:"asset"`
	Amount moneyv1.Positive `json:"amount"`
}

// Validate checks the request. Whether the asset is TON, the cap and the
// recipient's existence are the wallet's decisions, not the contract's.
func (r P2PRequest) Validate() error {
	if err := r.Caller.Validate(); err != nil {
		return err
	}
	if err := requireKey(r.IdempotencyKey); err != nil {
		return err
	}
	if r.FromTelegramID <= 0 || r.ToTelegramID <= 0 {
		return fmt.Errorf("walletv1: from_telegram_id and to_telegram_id must be positive")
	}
	if err := r.Amount.Validate(); err != nil {
		return err
	}
	if r.Asset == "" || r.Asset != r.Amount.Asset() {
		return fmt.Errorf("walletv1: asset %q does not match the amount's asset %q", r.Asset, r.Amount.Asset())
	}
	return nil
}

// P2PReply reports the transfer.
type P2PReply struct {
	TransactionID string `json:"transaction_id"`

	// Replayed is true when the key had already been honoured; no cap was
	// consumed by this call.
	Replayed bool `json:"replayed"`

	// DailyRemaining is how much the sender may still send today (UTC day).
	DailyRemaining moneyv1.Amount `json:"daily_remaining"`
}

// ── withdrawals ────────────────────────────────────────────────────────────

// Withdrawal limits that are part of the contract because both ends validate
// them.
const (
	// MaxMemoBytes is the longest memo (comment) a withdrawal may carry.
	MaxMemoBytes = 120

	// MaxAddressChars bounds the address field before the wallet parses it.
	MaxAddressChars = 128

	// MaxTxHashChars bounds the transaction hash an operator supplies.
	MaxTxHashChars = 128

	// MaxReasonChars bounds a rejection reason.
	MaxReasonChars = 500
)

// Withdrawal statuses.
const (
	WithdrawPending = "pending"

	// WithdrawProcessing: an operator claimed the request and may already have
	// sent the TON. The hold stays; the user cannot cancel.
	WithdrawProcessing = "processing"
	WithdrawSent       = "sent"
	WithdrawRejected   = "rejected"
	WithdrawCancelled  = "cancelled"
)

// Decisions an operator can make.
const (
	DecisionApprove = "approve"
	DecisionReject  = "reject"
)

// LimitsRequest asks for the wallet's limits.
type LimitsRequest struct {
	Caller Caller `json:"caller"`

	// TelegramID, when set (> 0), also asks for that person's remaining
	// daily transfer allowance. Zero means "just the configuration".
	TelegramID int64 `json:"telegram_id,omitempty"`
}

// Validate checks the request.
func (r LimitsRequest) Validate() error {
	if err := r.Caller.Validate(); err != nil {
		return err
	}
	if r.TelegramID < 0 {
		return fmt.Errorf("walletv1: telegram_id must not be negative")
	}
	return nil
}

// LimitsReply is what the wallet enforces right now. Amounts are TON (the
// only asset that can be transferred between users or withdrawn).
type LimitsReply struct {
	// WithdrawMin is the smallest withdrawal; WithdrawFee is taken out of
	// the requested amount, so the person receives amount - fee.
	WithdrawMin moneyv1.Amount `json:"withdraw_min"`
	WithdrawFee moneyv1.Amount `json:"withdraw_fee"`

	// WithdrawMaxPending is how many withdrawal requests one person may have
	// open (pending or processing) at once.
	WithdrawMaxPending int `json:"withdraw_max_pending"`

	// P2PMaxPerTransfer is the largest single user-to-user transfer;
	// P2PDailyCap is the most one person may send in a day.
	P2PMaxPerTransfer moneyv1.Amount `json:"p2p_max_per_transfer"`
	P2PDailyCap       moneyv1.Amount `json:"p2p_daily_cap"`

	// P2PDailyRemaining is set only when the request carried a telegram_id:
	// what that person may still send today.
	P2PDailyRemaining *moneyv1.Amount `json:"p2p_daily_remaining,omitempty"`
}

// TonQuoteRequest asks what a Toman price costs in TON right now.
type TonQuoteRequest struct {
	Caller Caller `json:"caller"`

	// Toman is the price to convert, whole Toman, positive.
	Toman int64 `json:"toman"`
}

// Validate checks the request.
func (r TonQuoteRequest) Validate() error {
	if err := r.Caller.Validate(); err != nil {
		return err
	}
	if r.Toman <= 0 {
		return fmt.Errorf("walletv1: toman must be positive")
	}
	return nil
}

// TonQuoteReply is the conversion and the rate it used, so a caller can
// show both and an auditor can re-derive the amount.
type TonQuoteReply struct {
	Toman       int64     `json:"toman"`
	NanoTON     int64     `json:"nano_ton"`
	TomanPerTON int64     `json:"toman_per_ton"`
	RateAt      time.Time `json:"rate_at"`
	// SourceSymbol is baseprog's catalog symbol the rate came from ("gram").
	SourceSymbol string `json:"source_symbol"`
}

// ── user notices (outbox) ─────────────────────────────────────────────────

// Notice kinds.
const (
	NoticeWithdrawSent     = "withdraw_sent"
	NoticeWithdrawRejected = "withdraw_rejected"
	// NoticeRefund: an operator paid money back. Only Payload.Amount is set.
	NoticeRefund = "refund"
)

// Notice ack outcomes.
const (
	// OutcomeDelivered — the message reached the user.
	OutcomeDelivered = "delivered"
	// OutcomeRetry — try again later (network error, rate limit).
	OutcomeRetry = "retry"
	// OutcomeDead — it can never be delivered (the user blocked the bot or the
	// chat is gone); give up.
	OutcomeDead = "dead"
)

// Notice states reported by an ack.
const (
	NoticeStateOpen = "open"
)

// NoticesMaxClaim bounds one claim.
const NoticesMaxClaim = 50

// NoticesClaimRequest asks for notices to deliver.
type NoticesClaimRequest struct {
	Caller Caller `json:"caller"`

	// Limit is how many to lease, 0 meaning a small default.
	Limit int `json:"limit,omitempty"`
}

// Validate checks the request.
func (r NoticesClaimRequest) Validate() error {
	if err := r.Caller.Validate(); err != nil {
		return err
	}
	if r.Limit < 0 || r.Limit > NoticesMaxClaim {
		return fmt.Errorf("walletv1: limit must be between 0 and %d", NoticesMaxClaim)
	}
	return nil
}

// NoticePayload is what a notice says. TxHash is set on withdraw_sent,
// Reason (operator free text, so a front end must escape it) on
// withdraw_rejected. Payout is what reached the user's address.
type NoticePayload struct {
	WithdrawalID int64          `json:"withdrawal_id"`
	Amount       moneyv1.Amount `json:"amount"`
	Fee          moneyv1.Amount `json:"fee"`
	Payout       moneyv1.Amount `json:"payout"`
	TxHash       string         `json:"tx_hash,omitempty"`
	Reason       string         `json:"reason,omitempty"`
}

// Notice is one message owed to a user.
type Notice struct {
	ID         int64         `json:"id"`
	TelegramID int64         `json:"telegram_id"`
	Kind       string        `json:"kind"`
	Payload    NoticePayload `json:"payload"`

	// Attempts counts how many times this notice has been handed out,
	// including this one.
	Attempts int `json:"attempts"`
}

// NoticesClaimReply is the leased notices, oldest first.
type NoticesClaimReply struct {
	Items []Notice `json:"items"`
}

// NoticeAckRequest settles one notice.
type NoticeAckRequest struct {
	Caller  Caller `json:"caller"`
	ID      int64  `json:"id"`
	Outcome string `json:"outcome"`
}

// Validate checks the request.
func (r NoticeAckRequest) Validate() error {
	if err := r.Caller.Validate(); err != nil {
		return err
	}
	if r.ID <= 0 {
		return fmt.Errorf("walletv1: id must be positive")
	}
	switch r.Outcome {
	case OutcomeDelivered, OutcomeRetry, OutcomeDead:
		return nil
	}
	return fmt.Errorf("walletv1: outcome must be %q, %q or %q", OutcomeDelivered, OutcomeRetry, OutcomeDead)
}

// NoticeAckReply says what the notice is now: "delivered" or "dead" (finished;
// a retry past the attempt cap reports dead), or "open" (will be claimed again).
type NoticeAckReply struct {
	ID    int64  `json:"id"`
	State string `json:"state"`
}

// Withdrawal is a withdrawal request as the wallet records it.
type Withdrawal struct {
	ID         int64  `json:"id"`
	TelegramID int64  `json:"telegram_id"`
	Status     string `json:"status"`

	// Amount is what leaves the user's balance. Fee goes to the platform on
	// approval. Payout (Amount - Fee) is what the operator sends on-chain.
	Amount moneyv1.Amount `json:"amount"`
	Fee    moneyv1.Amount `json:"fee"`
	Payout moneyv1.Amount `json:"payout"`

	Address string `json:"address"`
	Memo    string `json:"memo,omitempty"`

	// ClaimedBy and ClaimedAt: the operator who started the payout; set from
	// "processing" onward.
	ClaimedBy string     `json:"claimed_by,omitempty"`
	ClaimedAt *time.Time `json:"claimed_at,omitempty"`

	// TxHash is the on-chain transaction the operator reported; set only when
	// Status is "sent".
	TxHash       string     `json:"tx_hash,omitempty"`
	RejectReason string     `json:"reject_reason,omitempty"`
	DecidedBy    string     `json:"decided_by,omitempty"`
	DecidedAt    *time.Time `json:"decided_at,omitempty"`
	CreatedAt    time.Time  `json:"created_at"`
}

// WithdrawRequest files a withdrawal request.
type WithdrawRequest struct {
	Caller         Caller `json:"caller"`
	IdempotencyKey string `json:"idempotency_key"`
	TelegramID     int64  `json:"telegram_id"`

	// Amount is the total taken from the user, fee included. TON only.
	Amount moneyv1.Positive `json:"amount"`

	// Address is a TON user-friendly address (the wallet checks it).
	Address string `json:"address"`

	// Memo is an optional comment, at most MaxMemoBytes bytes.
	Memo string `json:"memo,omitempty"`
}

// Validate checks the request's shape.
func (r WithdrawRequest) Validate() error {
	if err := r.Caller.Validate(); err != nil {
		return err
	}
	if err := requireKey(r.IdempotencyKey); err != nil {
		return err
	}
	if r.TelegramID <= 0 {
		return fmt.Errorf("walletv1: telegram_id must be positive")
	}
	if err := r.Amount.Validate(); err != nil {
		return err
	}
	if r.Address == "" || len(r.Address) > MaxAddressChars {
		return fmt.Errorf("walletv1: address is required and at most %d characters", MaxAddressChars)
	}
	if len(r.Memo) > MaxMemoBytes {
		return fmt.Errorf("walletv1: memo is %d bytes, limit is %d", len(r.Memo), MaxMemoBytes)
	}
	return nil
}

// WithdrawReply carries one withdrawal.
type WithdrawReply struct {
	Withdrawal Withdrawal `json:"withdrawal"`

	// Replayed is true when this call found the work already done: the same
	// request key, a repeated cancel, or a repeated identical decision.
	Replayed bool `json:"replayed"`
}

// WithdrawCancelRequest cancels the user's own pending request.
type WithdrawCancelRequest struct {
	Caller         Caller `json:"caller"`
	IdempotencyKey string `json:"idempotency_key"`
	TelegramID     int64  `json:"telegram_id"`
	ID             int64  `json:"id"`
}

// Validate checks the request.
func (r WithdrawCancelRequest) Validate() error {
	if err := r.Caller.Validate(); err != nil {
		return err
	}
	if err := requireKey(r.IdempotencyKey); err != nil {
		return err
	}
	if r.TelegramID <= 0 || r.ID <= 0 {
		return fmt.Errorf("walletv1: telegram_id and id must be positive")
	}
	return nil
}

// WithdrawalsRequest lists one user's requests, newest first.
type WithdrawalsRequest struct {
	Caller     Caller `json:"caller"`
	TelegramID int64  `json:"telegram_id"`
	Limit      int    `json:"limit,omitempty"`

	// Before is the cursor: only requests with ID < Before; zero is newest.
	Before int64 `json:"before,omitempty"`
}

// Validate checks the request.
func (r WithdrawalsRequest) Validate() error {
	if err := r.Caller.Validate(); err != nil {
		return err
	}
	if r.TelegramID <= 0 {
		return fmt.Errorf("walletv1: telegram_id must be positive")
	}
	return validPage(r.Limit, r.Before)
}

// WithdrawalList is one page of withdrawals.
type WithdrawalList struct {
	Items []Withdrawal `json:"items"`

	// NextBefore is the cursor for the next (older) page; zero on the last.
	NextBefore int64 `json:"next_before,omitempty"`
}

// AdminWithdrawalsRequest lists every user's requests, newest first.
type AdminWithdrawalsRequest struct {
	Caller Caller `json:"caller"`

	// Status filters to one status; empty means all.
	Status string `json:"status,omitempty"`
	Limit  int    `json:"limit,omitempty"`
	Before int64  `json:"before,omitempty"`
}

// Validate checks the request.
func (r AdminWithdrawalsRequest) Validate() error {
	if err := r.Caller.Validate(); err != nil {
		return err
	}
	switch r.Status {
	case "", WithdrawPending, WithdrawProcessing, WithdrawSent, WithdrawRejected, WithdrawCancelled:
	default:
		return fmt.Errorf("walletv1: unknown withdrawal status %q", r.Status)
	}
	return validPage(r.Limit, r.Before)
}

// AdminWithdrawClaimRequest claims a pending request ("start payout").
type AdminWithdrawClaimRequest struct {
	Caller         Caller `json:"caller"`
	IdempotencyKey string `json:"idempotency_key"`
	ID             int64  `json:"id"`

	// ClaimedBy names the operator, for the audit trail.
	ClaimedBy string `json:"claimed_by"`
}

// Validate checks the request.
func (r AdminWithdrawClaimRequest) Validate() error {
	if err := r.Caller.Validate(); err != nil {
		return err
	}
	if err := requireKey(r.IdempotencyKey); err != nil {
		return err
	}
	if r.ID <= 0 {
		return fmt.Errorf("walletv1: id must be positive")
	}
	if strings.TrimSpace(r.ClaimedBy) == "" {
		return fmt.Errorf("walletv1: claimed_by is required: a claim with no name cannot be audited")
	}
	return nil
}

// AdminWithdrawDecideRequest approves or rejects a pending request.
type AdminWithdrawDecideRequest struct {
	Caller         Caller `json:"caller"`
	IdempotencyKey string `json:"idempotency_key"`
	ID             int64  `json:"id"`

	// Decision is DecisionApprove or DecisionReject.
	Decision string `json:"decision"`

	// TxHash is required to approve: the operator sent the TON by hand.
	TxHash string `json:"tx_hash,omitempty"`

	// Reason is required to reject, and shown to the user.
	Reason string `json:"reason,omitempty"`

	// DecidedBy names the operator, for the audit trail.
	DecidedBy string `json:"decided_by"`
}

// Validate checks the request's shape.
func (r AdminWithdrawDecideRequest) Validate() error {
	if err := r.Caller.Validate(); err != nil {
		return err
	}
	if err := requireKey(r.IdempotencyKey); err != nil {
		return err
	}
	if r.ID <= 0 {
		return fmt.Errorf("walletv1: id must be positive")
	}
	if strings.TrimSpace(r.DecidedBy) == "" {
		return fmt.Errorf("walletv1: decided_by is required: a decision with no name cannot be audited")
	}
	switch r.Decision {
	case DecisionApprove:
		if strings.TrimSpace(r.TxHash) == "" {
			return fmt.Errorf("walletv1: approving needs the transaction hash")
		}
		if len(r.TxHash) > MaxTxHashChars {
			return fmt.Errorf("walletv1: tx_hash is longer than %d characters", MaxTxHashChars)
		}
	case DecisionReject:
		if strings.TrimSpace(r.Reason) == "" {
			return fmt.Errorf("walletv1: rejecting needs a reason")
		}
		if len(r.Reason) > MaxReasonChars {
			return fmt.Errorf("walletv1: reason is longer than %d characters", MaxReasonChars)
		}
	default:
		return fmt.Errorf("walletv1: decision must be %q or %q", DecisionApprove, DecisionReject)
	}
	return nil
}

// AdminWithdrawTotalsRequest asks for the aggregate figures.
type AdminWithdrawTotalsRequest struct {
	Caller Caller `json:"caller"`
}

// Validate checks the request.
func (r AdminWithdrawTotalsRequest) Validate() error { return r.Caller.Validate() }

// AdminWithdrawTotals is what a reconciler needs, with no personal data.
type AdminWithdrawTotals struct {
	// PendingCount and PendingPayout: every request not yet approved or
	// rejected, i.e. pending AND processing. The payout (amount minus fee) of
	// a claimed request may already be on its way on-chain, so it stays in the
	// reconciler's in-flight allowance until approved.
	PendingCount  int64          `json:"pending_count"`
	PendingPayout moneyv1.Amount `json:"pending_payout"`

	// ProcessingCount and ProcessingPayout are the claimed subset of the
	// above: the payouts an operator has started.
	ProcessingCount  int64          `json:"processing_count"`
	ProcessingPayout moneyv1.Amount `json:"processing_payout"`

	// SentCount and SentPayout: approved requests. The ledger has already
	// moved SentPayout to chain:ton.
	SentCount  int64          `json:"sent_count"`
	SentPayout moneyv1.Amount `json:"sent_payout"`
}

func validPage(limit int, before int64) error {
	if limit < 0 || limit > StatementMaxLimit {
		return fmt.Errorf("walletv1: limit must be between 0 and %d", StatementMaxLimit)
	}
	if before < 0 {
		return fmt.Errorf("walletv1: before must not be negative")
	}
	return nil
}

// ── events ─────────────────────────────────────────────────────────────────

// BalanceChanged says a party's balance moved.
type BalanceChanged struct {
	Party Party `json:"party"`

	// Reason is why, as a label: "deposit", "payment", "refund", "transfer".
	Reason string `json:"reason"`

	// Balances is the new state, so a consumer can refresh a cache without a
	// follow-up query.
	Balances []moneyv1.Amount `json:"balances"`
}

// HoldSettled says a hold reached its end.
type HoldSettled struct {
	HoldID string `json:"hold_id"`
	Party  Party  `json:"party"`
	State  string `json:"state"`

	// Captured is how much was actually taken. It is the zero amount on a
	// release.
	Captured moneyv1.Amount `json:"captured"`
}

// ── shared validation ──────────────────────────────────────────────────────

func requireKey(key string) error {
	if key == "" {
		return fmt.Errorf("walletv1: idempotency_key is required: without one a retry charges twice")
	}
	if len(key) > 200 {
		return fmt.Errorf("walletv1: idempotency_key is %d characters, limit is 200", len(key))
	}
	return nil
}

func requireReason(reason string) error {
	if reason == "" {
		return fmt.Errorf("walletv1: reason is required: an unlabelled movement cannot be explained to anyone later")
	}
	return nil
}
