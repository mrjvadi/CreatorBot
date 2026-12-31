// Package walletapi answers the wallet's own contract, `svc.v1.wallet.*`.
//
// It is the surface that replaces `pay.*`. The differences are not cosmetic:
//
//   - Amounts are integer minor units, so no value is lost converting to and
//     from float64 the way botpay's TONToNano did on 1.8% of ordinary prices.
//   - A party is a kind and an id rather than a bare telegram id, so the wallet
//     is not tied to Telegram.
//   - Holds are here. `pay.*` never had them, which is why creator's purchase
//     saga could not have been built against it: there was no way to reserve
//     money while provisioning ran.
//   - An idempotency key is required by the contract's own validation rather
//     than reconstructed from whatever fields happened to be set.
//
// Like payapi, nothing here imports NATS. A handler takes a decoded request and
// returns a decoded reply.
package walletapi

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	moneyv1 "github.com/mrjvadi/platform-contracts/money/v1"
	walletv1 "github.com/mrjvadi/platform-contracts/wallet/v1"

	walletauth "github.com/mrjvadi/wallet/internal/auth"
	"github.com/mrjvadi/wallet/internal/ledger"
	"github.com/mrjvadi/wallet/internal/money"
	"github.com/mrjvadi/wallet/internal/policy"
	"github.com/mrjvadi/wallet/internal/store"
)

// Store is the slice of the durable ledger this API needs.
type Store interface {
	Balances(ctx context.Context, ids []ledger.AccountID) (map[ledger.AccountID]money.Amount, error)
	Account(ctx context.Context, id ledger.AccountID) (ledger.Account, error)
	OpenAccount(ctx context.Context, a ledger.Account) error

	PlaceHold(ctx context.Context, id ledger.HoldID, txID ledger.TxID, key string,
		owner, holdAccount ledger.AccountID, amount money.Positive, at time.Time) (store.Hold, bool, error)
	CaptureHold(ctx context.Context, id ledger.HoldID, txID ledger.TxID, key string,
		destination ledger.AccountID, amount money.Positive, at time.Time) (store.Hold, bool, error)
	ReleaseHold(ctx context.Context, id ledger.HoldID, txID ledger.TxID, key string,
		at time.Time) (store.Hold, bool, error)

	// Statement, user-to-user transfers and withdrawals (p2p.go, withdraw.go).
	Statement(ctx context.Context, accounts []ledger.AccountID, before int64, limit int) ([]store.StatementRow, int64, error)
	P2PTransfer(ctx context.Context, tx ledger.Transaction, sender int64, day time.Time,
		amount money.Positive, capMinor int64) (posted ledger.TxID, replayed bool, usedAfter int64, err error)
	P2PUsed(ctx context.Context, sender int64, day time.Time) (int64, error)
	ClaimNotices(ctx context.Context, limit int, now time.Time, lease time.Duration, maxAttempts int) ([]store.Notice, error)
	AckNotice(ctx context.Context, id int64, outcome string, now time.Time, maxAttempts int) (string, error)
	CreateWithdrawal(ctx context.Context, n store.NewWithdrawal) (store.Withdrawal, bool, error)
	ClaimWithdrawal(ctx context.Context, id int64, claimedBy, claimKey string, at time.Time) (store.Withdrawal, bool, error)
	ApproveWithdrawal(ctx context.Context, d store.Decision) (store.Withdrawal, bool, error)
	RejectWithdrawal(ctx context.Context, d store.Decision) (store.Withdrawal, bool, error)
	CancelWithdrawal(ctx context.Context, telegramID, id int64, txID ledger.TxID, at time.Time) (store.Withdrawal, bool, error)
	Withdrawals(ctx context.Context, f store.WithdrawalFilter) ([]store.Withdrawal, int64, error)
	WithdrawalTotals(ctx context.Context) (store.WithdrawalTotals, error)
}

// Authorizer decides whether a caller may act.
type Authorizer interface {
	Authorize(ctx context.Context, serviceID, serviceKey string, telegramID int64) bool
}

// DebitPolicy decides whose money a service may take. See auth.DebitPolicy.
type DebitPolicy interface {
	MayDebit(service, kind, id string) bool
}

// IDs generates transaction identifiers.
type IDs interface{ NewTxID() (ledger.TxID, error) }

// Clock is the time source.
type Clock interface{ Now() time.Time }

// API answers the wallet's contract.
type API struct {
	store Store
	payer *policy.Payer
	auth  Authorizer
	ids   IDs
	clock Clock
	debit DebitPolicy

	limits Limits
	access Access

	// tonQuote is the shared baseprog-backed Toman-to-TON path; nil fails
	// every quote closed (WithTonQuoter).
	tonQuote TonQuoter
	// The finance pages' sums, kept for a short while (WithFinanceCache).
	totalsCache reportCache[[2]int64, periodTotals]
	checksCache reportCache[struct{}, ledgerChecks]
	ledgerCache reportCache[string, [2]int64]

	// refundCap is the refund cap per original transaction; 0 = no refunds.
	refundCap int64

	// revenue is where a withdrawal's fee lands.
	revenue ledger.AccountID

	// assets is the set of assets an account is opened in for every party.
	assets []money.Asset
}

// New builds the API.
func New(s Store, payer *policy.Payer, auth Authorizer, ids IDs, clock Clock) *API {
	return &API{
		store: s, payer: payer, auth: auth, ids: ids, clock: clock,
		debit:  walletauth.DefaultDebitPolicy(),
		limits: DefaultLimits(),
		access: DefaultAccess(),
		// Where a withdrawal fee lands: the account the platform's revenue is
		// READ from (balance of party system:revenue, asset TON), not the
		// legacy bare "system:revenue" that nothing under v1 reads.
		revenue: AccountFor(walletv1.Party{Kind: walletv1.PartySystem, ID: "revenue"}, money.AssetTON),
		assets:  []money.Asset{money.AssetTON, money.AssetCredit},
	}
}

// WithDebitPolicy replaces the built-in policy of which parties each service
// may debit. A nil policy allows no debit at all.
func (a *API) WithDebitPolicy(p DebitPolicy) *API {
	a.debit = p
	return a
}

// mayDebit refuses a caller drawing on a party its service has no rule for.
// It runs after authentication and before anything is opened or read, so a
// refused request leaves no trace in the ledger.
func (a *API) mayDebit(c walletv1.Caller, p walletv1.Party) error {
	if a.debit != nil && a.debit.MayDebit(c.ServiceID, p.Kind, p.ID) {
		return nil
	}
	return because(CodePermissionDenied, ReasonDebitNotAllowed,
		"service %q may not debit %s", c.ServiceID, p)
}

// ReasonExternalParty marks a refusal to treat the outside world as a holder.
const ReasonExternalParty = "external_party_not_allowed"

// notExternal refuses an external party where only a holder makes sense.
//
// The outside world may be drawn on (a deposit is a transfer out of
// external:ton, see walletd's systemAccounts) but nothing may be moved INTO it
// or held on it: there is no withdrawal flow, so a transfer to external:ton
// would take a user's money out of the ledger with nothing leaving the chain.
func notExternal(what string, p walletv1.Party) error {
	if p.Kind == walletv1.PartyExternal {
		return because(CodeInvalidArgument, ReasonExternalParty, "%s may not be the external party %s", what, p)
	}
	return nil
}

// ReasonDebitNotAllowed marks a refusal by the debit policy.
const ReasonDebitNotAllowed = "debit_not_allowed"

// ── errors callers can tell apart ──────────────────────────────────────────

// Fault is a refusal a caller should be able to classify without reading text.
//
// Code is the class; Reason, when present, is which one. Insufficient funds and
// a hold that was already settled are both CodeFailedPrecondition, and a
// purchase saga has to do completely different things about them — refuse the
// purchase and tell the buyer, or shrug and carry on with a step it is
// re-running. Without the reason the only way to tell them apart is the message
// text, and text is not a contract.
type Fault struct {
	Code    string
	Reason  string
	Message string
}

func (f Fault) Error() string {
	if f.Reason != "" {
		return f.Code + " (" + f.Reason + "): " + f.Message
	}
	return f.Code + ": " + f.Message
}

// Fault codes, matching errors/v1 so a transport can map them straight through.
const (
	CodeUnauthenticated    = "unauthenticated"
	CodePermissionDenied   = "permission_denied"
	CodeInvalidArgument    = "invalid_argument"
	CodeFailedPrecondition = "failed_precondition"
	CodeNotFound           = "not_found"
	CodeConflict           = "conflict"
	CodeInternal           = "internal"
)

func fault(code, format string, args ...any) error {
	return Fault{Code: code, Message: fmt.Sprintf(format, args...)}
}

// because is fault with a machine-readable reason attached.
func because(code, reason, format string, args ...any) error {
	return Fault{Code: code, Reason: reason, Message: fmt.Sprintf(format, args...)}
}

// ── account naming ─────────────────────────────────────────────────────────

// AccountFor is the account holding one asset for one party.
//
// An external party is the outside world, not a holder: external:ton is the
// account chain:ton for TON (the id names the asset, lower case), and for any
// other asset the name of an account that is never opened, so it reads zero and
// cannot be drawn on.
func AccountFor(p walletv1.Party, asset money.Asset) ledger.AccountID {
	if p.Kind == walletv1.PartyExternal {
		if strings.EqualFold(p.ID, string(asset)) {
			return ledger.AccountID("chain:" + strings.ToLower(p.ID))
		}
	}
	return ledger.AccountID(fmt.Sprintf("%s:%s:%s", p.Kind, p.ID, asset))
}

// HoldAccountFor is where a party's reserved funds sit.
func HoldAccountFor(p walletv1.Party, asset money.Asset) ledger.AccountID {
	return ledger.AccountID(fmt.Sprintf("hold:%s:%s", p.ID, asset))
}

func (a *API) accountsFor(p walletv1.Party) policy.Accounts {
	out := make(policy.Accounts, len(a.assets))
	for _, asset := range a.assets {
		out[asset] = AccountFor(p, asset)
	}
	return out
}

// ensureAccounts opens a party's accounts on first use.
//
// A party that has never transacted has none, and a balance of zero is not a
// reason to refuse them. Opening one that already exists is not an error worth
// stopping for — it means a concurrent request got there first.
func (a *API) ensureAccounts(ctx context.Context, p walletv1.Party, withHold bool) error {
	if p.Kind == walletv1.PartyExternal {
		return nil // the outside world is opened by walletd at start, never on demand
	}
	kind := ledger.TypeUser
	if p.Kind == walletv1.PartySystem {
		kind = ledger.TypeSystem
	}

	for _, asset := range a.assets {
		if err := a.open(ctx, AccountFor(p, asset), p.ID, asset, kind); err != nil {
			return err
		}
		if withHold && kind == ledger.TypeUser {
			if err := a.open(ctx, HoldAccountFor(p, asset), p.ID, asset, ledger.TypeHold); err != nil {
				return err
			}
		}
	}
	return nil
}

func (a *API) open(ctx context.Context, id ledger.AccountID, owner string, asset money.Asset, kind ledger.AccountType) error {
	if _, err := a.store.Account(ctx, id); err == nil {
		return nil
	}
	if err := a.store.OpenAccount(ctx, ledger.Account{
		ID: id, Owner: owner, Asset: asset, Type: kind,
	}); err != nil {
		// A concurrent request may have opened it between the check and here.
		if _, exists := a.store.Account(ctx, id); exists == nil {
			return nil
		}
		return fault(CodeInternal, "opening account %q: %v", id, err)
	}
	return nil
}

// ── balance ────────────────────────────────────────────────────────────────

// Open initializes a wallet with zero balance for a verified walletbot user.
func (a *API) Open(ctx context.Context, req walletv1.BalanceRequest) (struct{}, error) {
	out := struct{}{}
	if err := req.Validate(); err != nil {
		return out, fault(CodeInvalidArgument, "%v", err)
	}
	if req.Party.Kind != walletv1.PartyUser {
		return out, fault(CodeInvalidArgument, "a user party is required")
	}
	if !a.auth.Authorize(ctx, req.Caller.ServiceID, req.Caller.ServiceKey, 0) {
		return out, fault(CodeUnauthenticated, "caller is not authorized")
	}
	if err := requireService(req.Caller, ServiceWalletBot); err != nil {
		return out, err
	}
	return out, a.ensureAccounts(ctx, req.Party, false)
}

// Balance answers svc.v1.wallet.balance.
func (a *API) Balance(ctx context.Context, req walletv1.BalanceRequest) (walletv1.BalanceReply, error) {
	if err := req.Validate(); err != nil {
		return walletv1.BalanceReply{}, fault(CodeInvalidArgument, "%v", err)
	}
	if !a.auth.Authorize(ctx, req.Caller.ServiceID, req.Caller.ServiceKey, 0) {
		return walletv1.BalanceReply{}, fault(CodeUnauthenticated, "caller %q is not authorized", req.Caller.ServiceID)
	}

	accounts := a.accountsFor(req.Party)
	ids := make([]ledger.AccountID, 0, len(accounts))
	for _, id := range accounts {
		ids = append(ids, id)
	}
	balances, err := a.store.Balances(ctx, ids)
	if err != nil {
		return walletv1.BalanceReply{}, fault(CodeInternal, "reading balances: %v", err)
	}

	reply := walletv1.BalanceReply{}
	for _, asset := range a.assets {
		amount, ok := balances[accounts[asset]]
		if !ok {
			amount = money.Zero(asset)
		}
		reply.PerAsset = append(reply.PerAsset, amount)
	}

	// Two separate numbers, because they answer different questions: what can
	// this party buy with, and what could they actually take out. botpay's
	// single "total" could not distinguish them.
	if reply.Spendable, err = a.payer.Spendable(ctx, accounts); err != nil {
		return walletv1.BalanceReply{}, fault(CodeInternal, "computing spendable: %v", err)
	}
	if reply.Withdrawable, err = a.payer.Withdrawable(ctx, accounts); err != nil {
		return walletv1.BalanceReply{}, fault(CodeInternal, "computing withdrawable: %v", err)
	}
	return reply, nil
}

// ── pay and transfer ───────────────────────────────────────────────────────

// Pay answers svc.v1.wallet.pay: charge a price, drawing internal credit first.
func (a *API) Pay(ctx context.Context, req walletv1.PayRequest) (walletv1.PayReply, error) {
	if err := req.Validate(); err != nil {
		return walletv1.PayReply{}, fault(CodeInvalidArgument, "%v", err)
	}
	if !a.auth.Authorize(ctx, req.Caller.ServiceID, req.Caller.ServiceKey, 0) {
		return walletv1.PayReply{}, fault(CodeUnauthenticated, "caller %q is not authorized", req.Caller.ServiceID)
	}
	if err := a.guardGeneral(req.Caller); err != nil {
		return walletv1.PayReply{}, err
	}
	if err := errors.Join(notExternal("a payer", req.Payer), notExternal("a payee", req.Payee)); err != nil {
		return walletv1.PayReply{}, err
	}
	if err := a.mayDebit(req.Caller, req.Payer); err != nil {
		return walletv1.PayReply{}, err
	}
	if err := a.ensureAccounts(ctx, req.Payer, false); err != nil {
		return walletv1.PayReply{}, err
	}
	if err := a.ensureAccounts(ctx, req.Payee, false); err != nil {
		return walletv1.PayReply{}, err
	}

	txID, err := a.ids.NewTxID()
	if err != nil {
		return walletv1.PayReply{}, fault(CodeInternal, "generating a transaction id: %v", err)
	}

	res, steps, err := a.payer.Pay(ctx, txID, a.scoped(req.Caller, req.IdempotencyKey), req.Reason,
		a.accountsFor(req.Payer), a.accountsFor(req.Payee), req.Price, a.clock.Now())
	if err != nil {
		return walletv1.PayReply{}, classify(err)
	}

	drawn := make([]moneyv1.Amount, 0, len(steps))
	for _, s := range steps {
		drawn = append(drawn, s.Amount.Amount())
	}
	return walletv1.PayReply{
		TransactionID: string(res.Transaction.ID),
		Replayed:      res.Replayed,
		Drawn:         drawn,
	}, nil
}

// Transfer answers svc.v1.wallet.transfer.
func (a *API) Transfer(ctx context.Context, req walletv1.TransferRequest) (walletv1.PayReply, error) {
	if err := req.Validate(); err != nil {
		return walletv1.PayReply{}, fault(CodeInvalidArgument, "%v", err)
	}
	if !a.auth.Authorize(ctx, req.Caller.ServiceID, req.Caller.ServiceKey, 0) {
		return walletv1.PayReply{}, fault(CodeUnauthenticated, "caller %q is not authorized", req.Caller.ServiceID)
	}
	if err := a.guardGeneral(req.Caller); err != nil {
		return walletv1.PayReply{}, err
	}
	if err := notExternal("the destination of a transfer", req.To); err != nil {
		return walletv1.PayReply{}, err
	}
	if err := a.mayDebit(req.Caller, req.From); err != nil {
		return walletv1.PayReply{}, err
	}
	if err := a.ensureAccounts(ctx, req.From, false); err != nil {
		return walletv1.PayReply{}, err
	}
	if err := a.ensureAccounts(ctx, req.To, false); err != nil {
		return walletv1.PayReply{}, err
	}

	txID, err := a.ids.NewTxID()
	if err != nil {
		return walletv1.PayReply{}, fault(CodeInternal, "generating a transaction id: %v", err)
	}

	// A transfer goes through the payer for the same reason a payment does:
	// the credit/TON split has to be preserved, or non-withdrawable credit
	// could be turned into withdrawable TON by passing it through an account.
	res, steps, err := a.payer.Pay(ctx, txID, a.scoped(req.Caller, req.IdempotencyKey), req.Reason,
		a.accountsFor(req.From), a.accountsFor(req.To), req.Amount, a.clock.Now())
	if err != nil {
		return walletv1.PayReply{}, classify(err)
	}

	drawn := make([]moneyv1.Amount, 0, len(steps))
	for _, s := range steps {
		drawn = append(drawn, s.Amount.Amount())
	}
	return walletv1.PayReply{
		TransactionID: string(res.Transaction.ID),
		Replayed:      res.Replayed,
		Drawn:         drawn,
	}, nil
}

// ── holds ──────────────────────────────────────────────────────────────────

// Hold answers svc.v1.wallet.hold: reserve an amount without charging it.
func (a *API) Hold(ctx context.Context, req walletv1.HoldRequest) (walletv1.HoldReply, error) {
	if err := req.Validate(); err != nil {
		return walletv1.HoldReply{}, fault(CodeInvalidArgument, "%v", err)
	}
	if !a.auth.Authorize(ctx, req.Caller.ServiceID, req.Caller.ServiceKey, 0) {
		return walletv1.HoldReply{}, fault(CodeUnauthenticated, "caller %q is not authorized", req.Caller.ServiceID)
	}
	if err := a.guardGeneral(req.Caller); err != nil {
		return walletv1.HoldReply{}, err
	}
	if err := notExternal("a hold", req.Party); err != nil {
		return walletv1.HoldReply{}, err
	}
	if err := a.mayDebit(req.Caller, req.Party); err != nil {
		return walletv1.HoldReply{}, err
	}
	if err := a.ensureAccounts(ctx, req.Party, true); err != nil {
		return walletv1.HoldReply{}, err
	}

	txID, err := a.ids.NewTxID()
	if err != nil {
		return walletv1.HoldReply{}, fault(CodeInternal, "generating a transaction id: %v", err)
	}

	asset := req.Amount.Asset()
	held, replayed, err := a.store.PlaceHold(ctx,
		ledger.HoldID(a.scoped(req.Caller, req.HoldID)), txID,
		a.scoped(req.Caller, req.IdempotencyKey),
		AccountFor(req.Party, asset), HoldAccountFor(req.Party, asset),
		req.Amount, a.clock.Now())
	if err != nil {
		return walletv1.HoldReply{}, classify(err)
	}
	return walletv1.HoldReply{
		HoldID:        req.HoldID,
		TransactionID: string(held.PlaceTx),
		State:         string(held.State),
		Replayed:      replayed,
	}, nil
}

// Capture answers svc.v1.wallet.capture.
func (a *API) Capture(ctx context.Context, req walletv1.CaptureRequest) (walletv1.HoldReply, error) {
	if err := req.Validate(); err != nil {
		return walletv1.HoldReply{}, fault(CodeInvalidArgument, "%v", err)
	}
	if !a.auth.Authorize(ctx, req.Caller.ServiceID, req.Caller.ServiceKey, 0) {
		return walletv1.HoldReply{}, fault(CodeUnauthenticated, "caller %q is not authorized", req.Caller.ServiceID)
	}
	if err := a.guardGeneral(req.Caller); err != nil {
		return walletv1.HoldReply{}, err
	}
	if err := notExternal("the destination of a capture", req.Destination); err != nil {
		return walletv1.HoldReply{}, err
	}
	if err := a.ensureAccounts(ctx, req.Destination, false); err != nil {
		return walletv1.HoldReply{}, err
	}

	txID, err := a.ids.NewTxID()
	if err != nil {
		return walletv1.HoldReply{}, fault(CodeInternal, "generating a transaction id: %v", err)
	}

	settled, replayed, err := a.store.CaptureHold(ctx,
		ledger.HoldID(a.scoped(req.Caller, req.HoldID)), txID,
		a.scoped(req.Caller, req.IdempotencyKey),
		AccountFor(req.Destination, req.Amount.Asset()), req.Amount, a.clock.Now())
	if err != nil {
		return walletv1.HoldReply{}, classify(err)
	}
	return walletv1.HoldReply{
		HoldID:        req.HoldID,
		TransactionID: string(settled.SettleTx),
		State:         string(settled.State),
		Replayed:      replayed,
	}, nil
}

// Release answers svc.v1.wallet.release.
func (a *API) Release(ctx context.Context, req walletv1.ReleaseRequest) (walletv1.HoldReply, error) {
	if err := req.Validate(); err != nil {
		return walletv1.HoldReply{}, fault(CodeInvalidArgument, "%v", err)
	}
	if !a.auth.Authorize(ctx, req.Caller.ServiceID, req.Caller.ServiceKey, 0) {
		return walletv1.HoldReply{}, fault(CodeUnauthenticated, "caller %q is not authorized", req.Caller.ServiceID)
	}
	if err := a.guardGeneral(req.Caller); err != nil {
		return walletv1.HoldReply{}, err
	}

	txID, err := a.ids.NewTxID()
	if err != nil {
		return walletv1.HoldReply{}, fault(CodeInternal, "generating a transaction id: %v", err)
	}

	settled, replayed, err := a.store.ReleaseHold(ctx,
		ledger.HoldID(a.scoped(req.Caller, req.HoldID)), txID,
		a.scoped(req.Caller, req.IdempotencyKey), a.clock.Now())
	if err != nil {
		return walletv1.HoldReply{}, classify(err)
	}
	return walletv1.HoldReply{
		HoldID:        req.HoldID,
		TransactionID: string(settled.SettleTx),
		State:         string(settled.State),
		Replayed:      replayed,
	}, nil
}

// ── shared ─────────────────────────────────────────────────────────────────

// scoped namespaces a caller-supplied key or id by the calling service.
//
// Two services can each pick "order-42" without either knowing about the other,
// and neither should find the wallet replaying the other's work back at them.
// Scoping makes that impossible without asking callers to coordinate.
func (a *API) scoped(c walletv1.Caller, key string) string {
	return c.ServiceID + ":" + key
}

// classify turns a domain or storage error into a Fault a caller can act on.
//
// Insufficient funds is the one that matters most: it is a normal outcome of
// asking to spend, not a malfunction, and a caller that cannot tell it apart
// will either retry forever or show a user the wrong message.
func classify(err error) error {
	var f Fault
	switch {
	case err == nil:
		return nil
	case errors.As(err, &f):
		return err
	case errors.Is(err, store.ErrInsufficientFunds):
		return because(CodeFailedPrecondition, walletv1.ReasonInsufficientFunds, "%v", err)
	case errors.Is(err, store.ErrHoldNotFound):
		return because(CodeNotFound, walletv1.ReasonHoldNotFound, "%v", err)
	case errors.Is(err, store.ErrHoldSettled):
		return because(CodeFailedPrecondition, walletv1.ReasonHoldSettled, "%v", err)
	case errors.Is(err, store.ErrConflict):
		return because(CodeConflict, walletv1.ReasonKeyReused, "%v", err)
	case errors.Is(err, store.ErrDailyCapExceeded):
		return because(CodeFailedPrecondition, walletv1.ReasonDailyCapExceeded, "%v", err)
	case errors.Is(err, store.ErrNoticeNotFound):
		return because(CodeNotFound, walletv1.ReasonNoticeNotFound, "%v", err)
	case errors.Is(err, store.ErrWithdrawalNotFound):
		return because(CodeNotFound, walletv1.ReasonWithdrawalNotFound, "%v", err)
	case errors.Is(err, store.ErrWithdrawPendingLimit):
		return because(CodeFailedPrecondition, walletv1.ReasonWithdrawPendingLimit, "%v", err)
	case errors.Is(err, store.ErrAlreadyDecided):
		return because(CodeFailedPrecondition, walletv1.ReasonAlreadyDecided, "%v", err)
	case errors.Is(err, store.ErrNotClaimed):
		return because(CodeFailedPrecondition, walletv1.ReasonNotClaimed, "%v", err)
	case errors.Is(err, store.ErrNotCancellable):
		return because(CodeFailedPrecondition, walletv1.ReasonNotCancellable, "%v", err)
	case errors.Is(err, store.ErrDuplicateTxHash):
		return because(CodeFailedPrecondition, walletv1.ReasonDuplicateTxHash, "%v", err)
	default:
		// The payer reports the same condition in its own words. Matching on
		// text is fragile, which is why the store carries sentinel errors —
		// this branch is the seam where the two meet and is worth keeping thin.
		if isInsufficient(err) {
			return because(CodeFailedPrecondition, walletv1.ReasonInsufficientFunds, "%v", err)
		}
		return fault(CodeInternal, "%v", err)
	}
}

// isInsufficient recognises the payer's own phrasing for a price the party
// cannot cover. It exists only because the spend policy predates the store's
// sentinel errors; when the policy gains one, this goes away.
func isInsufficient(err error) bool {
	return err != nil && strings.Contains(err.Error(), "insufficient")
}
