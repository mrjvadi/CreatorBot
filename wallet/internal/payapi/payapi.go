// Package payapi answers the legacy `pay.*` requests against the new ledger.
//
// It is deliberately transport-free: every handler takes a decoded request and
// returns a decoded reply, and nothing here imports NATS. Wiring a subject to a
// handler is a dozen lines that belong in cmd/walletd; keeping it out means the
// part with the decisions in it can be tested without a broker.
//
// What each handler must preserve is documented in CONSUMERS.md, which was
// written from the ten consumer repositories rather than from botpay's own
// documentation. Three findings shaped this code:
//
//   - Every client caches balances in Redis under `wallet:<telegram_id>` and
//     reads that cache before asking. Only the `wallet.updated` event
//     invalidates it. A wallet that does not publish that event leaves every
//     service showing a stale balance after a successful payment.
//   - Clients detect insufficient funds by a numeric code, not by error text,
//     so the codes are fixed.
//   - botpay fell back to `reason` when neither a ref nor an idempotency key
//     was sent. Two services sending the same reason for different work then
//     collided. This refuses instead.
package payapi

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/mrjvadi/wallet/internal/ledger"
	"github.com/mrjvadi/wallet/internal/money"
	"github.com/mrjvadi/wallet/internal/payapi/legacy"
	"github.com/mrjvadi/wallet/internal/policy"
)

// Ledger is the slice of the store these handlers need.
//
// An interface declared by the consumer, so the handlers can be tested against
// an in-memory ledger rather than a database.
type Ledger interface {
	Balances(ctx context.Context, ids []ledger.AccountID) (map[ledger.AccountID]money.Amount, error)
	Post(ctx context.Context, tx ledger.Transaction) (ledger.PostResult, error)
	OpenAccount(ctx context.Context, a ledger.Account) error
	Account(ctx context.Context, id ledger.AccountID) (ledger.Account, error)
}

// Publisher is how the handlers announce what happened.
//
// Publishing is best-effort from the caller's point of view — a payment that
// succeeded is not undone because an event failed to send — but a dropped
// wallet.updated leaves stale balances everywhere, so failures are worth
// logging loudly.
type Publisher interface {
	Publish(ctx context.Context, subject string, payload any) error
}

// Authorizer decides whether a service may act on a user's account.
type Authorizer interface {
	// Authorize reports whether serviceID, presenting serviceKey, may act for
	// telegramID. An implementation with no master secret configured must
	// return false for everything (G-32).
	Authorize(ctx context.Context, serviceID, serviceKey string, telegramID int64) bool
}

// IDs generates transaction identifiers.
type IDs interface {
	NewTxID() (ledger.TxID, error)
}

// Clock is the time source, injected so tests are not at the mercy of one.
type Clock interface{ Now() time.Time }

// API answers the legacy requests.
type API struct {
	ledger Ledger
	payer  *policy.Payer
	auth   Authorizer
	pub    Publisher
	ids    IDs
	clock  Clock

	// revenue is where payments land. It is a system account, not the
	// platform's spendable balance: splitting revenue is revenue-service's
	// job, not the wallet's (CB-04).
	revenue ledger.AccountID
}

// New builds the API.
func New(l Ledger, payer *policy.Payer, auth Authorizer, pub Publisher, ids IDs, clock Clock, revenue ledger.AccountID) *API {
	return &API{ledger: l, payer: payer, auth: auth, pub: pub, ids: ids, clock: clock, revenue: revenue}
}

// ── account naming ─────────────────────────────────────────────────────────

// UserAccount is the account id for one user's balance in one asset.
//
// The shape is fixed here rather than at each call site because a typo in an
// account id is not a compile error — it silently addresses an account that
// does not exist, or worse, one that does.
func UserAccount(telegramID int64, asset money.Asset) ledger.AccountID {
	return ledger.AccountID(fmt.Sprintf("user:%d:%s", telegramID, asset))
}

// userAccounts maps every asset to that user's account, for the payer.
func (a *API) userAccounts(telegramID int64) policy.Accounts {
	return policy.Accounts{
		money.AssetTON:    UserAccount(telegramID, money.AssetTON),
		money.AssetCredit: UserAccount(telegramID, money.AssetCredit),
	}
}

// ── balance ────────────────────────────────────────────────────────────────

// Balance answers `pay.balance`.
func (a *API) Balance(ctx context.Context, req legacy.BalanceRequest) legacy.BalanceResponse {
	if !a.auth.Authorize(ctx, req.ServiceID, req.ServiceKey, req.TelegramID) {
		return legacy.BalanceResponse{TelegramID: req.TelegramID, Error: "unauthorized"}
	}

	accounts := a.userAccounts(req.TelegramID)
	ids := make([]ledger.AccountID, 0, len(accounts))
	for _, id := range accounts {
		ids = append(ids, id)
	}
	balances, err := a.ledger.Balances(ctx, ids)
	if err != nil {
		return legacy.BalanceResponse{TelegramID: req.TelegramID, Error: "internal"}
	}

	// A user who has never transacted has no accounts yet. That is a zero
	// balance, not an error: reporting it as one would make every new user's
	// first screen a failure.
	ton, err := legacy.FromNano(balances[accounts[money.AssetTON]].Minor())
	if err != nil {
		return legacy.BalanceResponse{TelegramID: req.TelegramID, Error: err.Error()}
	}
	credit, err := legacy.FromNano(balances[accounts[money.AssetCredit]].Minor())
	if err != nil {
		return legacy.BalanceResponse{TelegramID: req.TelegramID, Error: err.Error()}
	}

	return legacy.BalanceResponse{
		TelegramID: req.TelegramID,
		TONBalance: ton,
		Credit:     credit,
		// Total is what botpay reported and callers read. It is the figure that
		// hid how much of a balance could be withdrawn; the wallet's own
		// contract reports Spendable and Withdrawable separately instead.
		Total: ton + credit,
		// Frozen was botpay's held-funds column. Holds now live in their own
		// accounts, so nothing is frozen in place and this is always zero.
		Frozen: 0,
	}
}

// ── authorize ──────────────────────────────────────────────────────────────

// Authorize answers `pay.authorize`.
func (a *API) Authorize(ctx context.Context, req legacy.AuthorizeRequest) legacy.AuthorizeResponse {
	if !a.auth.Authorize(ctx, req.ServiceID, req.ServiceKey, req.TelegramID) {
		return legacy.AuthorizeResponse{Authorized: false, Error: "unauthorized"}
	}
	return legacy.AuthorizeResponse{Authorized: true}
}

// ── deduct ─────────────────────────────────────────────────────────────────

// Deduct answers `pay.deduct`: charge a user, drawing internal credit first.
func (a *API) Deduct(ctx context.Context, req legacy.DeductRequest) legacy.DeductResponse {
	if !a.auth.Authorize(ctx, req.ServiceID, req.ServiceKey, req.TelegramID) {
		return legacy.DeductResponse{Error: "unauthorized", Code: legacy.ErrCodeUnauthorized}
	}

	price, err := legacy.ToNano(req.AmountTON)
	if err != nil {
		return legacy.DeductResponse{Error: err.Error(), Code: legacy.ErrCodeInternal}
	}

	key, err := legacy.IdempotencyKeyFor(req.ServiceID, req.TelegramID, req.Ref, req.IdempotencyKey)
	if err != nil {
		return legacy.DeductResponse{Error: err.Error(), Code: legacy.ErrCodeInternal}
	}

	if err := a.ensureAccounts(ctx, req.TelegramID); err != nil {
		return legacy.DeductResponse{Error: "internal", Code: legacy.ErrCodeInternal}
	}

	txID, err := a.ids.NewTxID()
	if err != nil {
		return legacy.DeductResponse{Error: "internal", Code: legacy.ErrCodeInternal}
	}

	reason := req.Reason
	if reason == "" {
		reason = "payment"
	}

	_, _, err = a.payer.Pay(ctx, txID, key, reason,
		a.userAccounts(req.TelegramID), a.revenueAccounts(), price, a.clock.Now())
	if err != nil {
		return legacy.DeductResponse{
			Success: false,
			Error:   err.Error(),
			Code:    classify(err),
		}
	}

	newBalance := a.reportBalance(ctx, req.TelegramID)
	a.announce(ctx, req.TelegramID, "payment")
	a.announceCompletion(ctx, req, newBalance)

	return legacy.DeductResponse{Success: true, NewBalance: newBalance, TxID: string(txID)}
}

// ── credit ─────────────────────────────────────────────────────────────────

// Credit answers `pay.credit`: issue internal credit to a user.
//
// The funds come from a system issuance account rather than from nowhere, so
// the ledger stays balanced and the total issued is a number anyone can read
// off the issuance account's balance.
func (a *API) Credit(ctx context.Context, req legacy.CreditRequest) legacy.DeductResponse {
	if !a.auth.Authorize(ctx, req.ServiceID, req.ServiceKey, req.TelegramID) {
		return legacy.DeductResponse{Error: "unauthorized", Code: legacy.ErrCodeUnauthorized}
	}

	// botpay refused a credit with no ref, and so does this: without one there
	// is nothing to make the grant idempotent, and a retried reward would be
	// paid twice.
	if req.Ref == "" {
		return legacy.DeductResponse{Success: false, Error: "ref is required", Code: legacy.ErrCodeInternal}
	}

	amount, err := legacy.ToNano(req.AmountTON)
	if err != nil {
		return legacy.DeductResponse{Error: err.Error(), Code: legacy.ErrCodeInternal}
	}
	// The legacy API speaks TON; a credit grant lands in the internal currency.
	granted, err := money.NewPositive(money.AssetCredit, amount.Minor())
	if err != nil {
		return legacy.DeductResponse{Error: err.Error(), Code: legacy.ErrCodeInternal}
	}

	key, err := legacy.IdempotencyKeyFor(req.ServiceID, req.TelegramID, req.Ref, "")
	if err != nil {
		return legacy.DeductResponse{Error: err.Error(), Code: legacy.ErrCodeInternal}
	}

	if err := a.ensureAccounts(ctx, req.TelegramID); err != nil {
		return legacy.DeductResponse{Error: "internal", Code: legacy.ErrCodeInternal}
	}
	txID, err := a.ids.NewTxID()
	if err != nil {
		return legacy.DeductResponse{Error: "internal", Code: legacy.ErrCodeInternal}
	}

	debit, err := granted.Neg()
	if err != nil {
		return legacy.DeductResponse{Error: "internal", Code: legacy.ErrCodeInternal}
	}
	if _, err := a.ledger.Post(ctx, ledger.Transaction{
		ID:             txID,
		IdempotencyKey: key,
		Reason:         "credit.grant",
		CreatedAt:      a.clock.Now(),
		Entries: []ledger.Entry{
			{Account: IssuanceAccount, Amount: debit},
			{Account: UserAccount(req.TelegramID, money.AssetCredit), Amount: granted.Amount()},
		},
	}); err != nil {
		return legacy.DeductResponse{Success: false, Error: err.Error(), Code: classify(err)}
	}

	newBalance := a.reportBalance(ctx, req.TelegramID)
	a.announce(ctx, req.TelegramID, "credit")
	return legacy.DeductResponse{Success: true, NewBalance: newBalance, TxID: string(txID)}
}

// ── transfer ───────────────────────────────────────────────────────────────

// Transfer answers `pay.transfer`: move value between two users.
//
// The split between TON and internal credit is preserved deliberately: botpay
// did the same, so that non-withdrawable credit cannot be laundered into
// withdrawable TON by passing it through another account.
func (a *API) Transfer(ctx context.Context, req legacy.TransferRequest) legacy.DeductResponse {
	if !a.auth.Authorize(ctx, req.ServiceID, req.ServiceKey, req.TelegramID) {
		return legacy.DeductResponse{Error: "unauthorized", Code: legacy.ErrCodeUnauthorized}
	}
	if req.ToTelegramID == req.TelegramID {
		return legacy.DeductResponse{Error: "cannot transfer to yourself", Code: legacy.ErrCodeInternal}
	}

	price, err := legacy.ToNano(req.AmountTON)
	if err != nil {
		return legacy.DeductResponse{Error: err.Error(), Code: legacy.ErrCodeInternal}
	}
	key, err := legacy.IdempotencyKeyFor(req.ServiceID, req.TelegramID,
		fmt.Sprintf("transfer:%d:%s", req.ToTelegramID, req.Description), "")
	if err != nil {
		return legacy.DeductResponse{Error: err.Error(), Code: legacy.ErrCodeInternal}
	}

	for _, id := range []int64{req.TelegramID, req.ToTelegramID} {
		if err := a.ensureAccounts(ctx, id); err != nil {
			return legacy.DeductResponse{Error: "internal", Code: legacy.ErrCodeInternal}
		}
	}
	txID, err := a.ids.NewTxID()
	if err != nil {
		return legacy.DeductResponse{Error: "internal", Code: legacy.ErrCodeInternal}
	}

	if _, _, err := a.payer.Pay(ctx, txID, key, "transfer",
		a.userAccounts(req.TelegramID), a.userAccounts(req.ToTelegramID), price, a.clock.Now()); err != nil {
		return legacy.DeductResponse{Success: false, Error: err.Error(), Code: classify(err)}
	}

	newBalance := a.reportBalance(ctx, req.TelegramID)
	a.announce(ctx, req.TelegramID, "transfer")
	a.announce(ctx, req.ToTelegramID, "transfer")
	return legacy.DeductResponse{Success: true, NewBalance: newBalance, TxID: string(txID)}
}

// ── shared plumbing ────────────────────────────────────────────────────────

// IssuanceAccount is where internal credit is issued from. Its balance, always
// negative, is exactly how much credit the platform has put into circulation.
const IssuanceAccount ledger.AccountID = "system:issuance:CREDIT"

func (a *API) revenueAccounts() policy.Accounts {
	return policy.Accounts{
		money.AssetTON:    a.revenue,
		money.AssetCredit: ledger.AccountID(string(a.revenue) + ":CREDIT"),
	}
}

// ensureAccounts opens a user's accounts if this is their first movement.
// Opening an account that exists is an error from the store, which is fine —
// it means the work was already done.
func (a *API) ensureAccounts(ctx context.Context, telegramID int64) error {
	for _, asset := range []money.Asset{money.AssetTON, money.AssetCredit} {
		id := UserAccount(telegramID, asset)
		if _, err := a.ledger.Account(ctx, id); err == nil {
			continue
		}
		err := a.ledger.OpenAccount(ctx, ledger.Account{
			ID:    id,
			Owner: fmt.Sprintf("%d", telegramID),
			Asset: asset,
			Type:  ledger.TypeUser,
		})
		// A concurrent request may have opened it between the check and here.
		if err != nil {
			if _, exists := a.ledger.Account(ctx, id); exists == nil {
				continue
			}
			return err
		}
	}
	return nil
}

// reportBalance returns the user's spendable total in the legacy float shape.
// A failure here is not worth turning a successful payment into an error, so
// it reports zero rather than failing the call.
func (a *API) reportBalance(ctx context.Context, telegramID int64) float64 {
	accounts := a.userAccounts(telegramID)
	ids := make([]ledger.AccountID, 0, len(accounts))
	for _, id := range accounts {
		ids = append(ids, id)
	}
	balances, err := a.ledger.Balances(ctx, ids)
	if err != nil {
		return 0
	}
	var total int64
	for _, b := range balances {
		total += b.Minor()
	}
	ton, err := legacy.FromNano(total)
	if err != nil {
		return 0
	}
	return ton
}

// announce publishes wallet.updated.
//
// This is the one event that must not be dropped: every client reads a cached
// balance from Redis first and only this invalidates it. Without it, a user
// who just paid keeps seeing their old balance until the TTL expires.
func (a *API) announce(ctx context.Context, telegramID int64, reason string) {
	if a.pub == nil {
		return
	}
	_ = a.pub.Publish(ctx, legacy.EventWalletUpdated, legacy.WalletUpdatedEvent{
		TelegramID: telegramID,
		Reason:     reason,
	})
}

// announceCompletion publishes pay.completed.<service_id>, which is how a
// service learns its own user's payment finished.
func (a *API) announceCompletion(ctx context.Context, req legacy.DeductRequest, newBalance float64) {
	if a.pub == nil {
		return
	}
	_ = a.pub.Publish(ctx, legacy.PayCompletedSubject(req.ServiceID), map[string]any{
		"service_id":  req.ServiceID,
		"telegram_id": req.TelegramID,
		"amount_ton":  req.AmountTON,
		"reason":      req.Reason,
		"ref":         req.Ref,
		"metadata":    req.Metadata,
		"success":     true,
	})
}

// classify turns a domain error into the numeric code clients switch on.
// They detect insufficient funds by this code, not by the message text, so a
// misclassification here shows up as a confusing error in a bot rather than as
// a clean "not enough balance".
func classify(err error) legacy.ErrorCode {
	switch {
	case err == nil:
		return legacy.ErrCodeNone
	case errors.Is(err, ErrInsufficientFunds):
		return legacy.ErrCodeInsufficientBalance
	// The store and the payer report the same condition in their own words.
	// Matching on the text is fragile, which is exactly why the wallet's own
	// contract carries a stable error code instead — this is one more thing
	// the legacy surface makes worse and that migrating away from it fixes.
	case strings.Contains(err.Error(), "insufficient"):
		return legacy.ErrCodeInsufficientBalance
	default:
		return legacy.ErrCodeInternal
	}
}

// ErrInsufficientFunds is what the handlers classify as code 2.
var ErrInsufficientFunds = errors.New("payapi: insufficient funds")
