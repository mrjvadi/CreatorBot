package walletapi

import (
	"context"
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"

	moneyv1 "github.com/mrjvadi/platform-contracts/money/v1"
	walletv1 "github.com/mrjvadi/platform-contracts/wallet/v1"

	"github.com/mrjvadi/wallet/internal/ledger"
	"github.com/mrjvadi/wallet/internal/money"
	"github.com/mrjvadi/wallet/internal/store"
	"github.com/mrjvadi/wallet/internal/tonaddr"
)

// Withdrawals are request + operator approval. Nothing here sends TON: the
// request holds the amount, an operator sends it by hand from their own wallet
// and approves with the transaction hash, and only then does the ledger move
// the value out. See WITHDRAW.md for the state machine and the postings.

// chainTON is the account value leaves the ledger into: the party external:ton.
// It is also where deposits come from. It is refused as a destination for every
// caller of Transfer, Pay, Hold and Capture (notExternal); the withdrawal path
// is the only code that posts to it, and migration 0005 makes the database
// refuse any other positive entry on an external account.
func chainTON() ledger.AccountID {
	return AccountFor(walletv1.Party{Kind: walletv1.PartyExternal, ID: "ton"}, money.AssetTON)
}

func toWire(w store.Withdrawal) walletv1.Withdrawal {
	asset := moneyv1.Asset(w.Asset)
	return walletv1.Withdrawal{
		ID: w.ID, TelegramID: w.TelegramID, Status: w.Status,
		Amount:  money.MustNew(asset, w.Amount),
		Fee:     money.MustNew(asset, w.Fee),
		Payout:  money.MustNew(asset, w.Payout()),
		Address: w.Address, Memo: w.Memo, TxHash: w.TxHash, RejectReason: w.RejectReason,
		DecidedBy: w.DecidedBy, DecidedAt: w.DecidedAt, CreatedAt: w.CreatedAt,
		ClaimedBy: w.ClaimedBy, ClaimedAt: w.ClaimedAt,
	}
}

// validMemo accepts valid UTF-8 without control characters, at most the
// contract's limit in bytes. A newline in a memo would survive into the
// operator's panel and the wallet app they paste it into.
func validMemo(m string) bool {
	if len(m) > walletv1.MaxMemoBytes || !utf8.ValidString(m) {
		return false
	}
	for _, r := range m {
		if unicode.IsControl(r) {
			return false
		}
	}
	return true
}

// validTxHash accepts the forms a transaction hash takes (64 hex digits, or
// base64 / base64url) without insisting on one, but nothing with spaces or
// punctuation that is not part of them.
func validTxHash(h string) bool {
	if h == "" || len(h) > walletv1.MaxTxHashChars {
		return false
	}
	for _, r := range h {
		switch {
		case r >= '0' && r <= '9', r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r == '+', r == '/', r == '=', r == '-', r == '_':
		default:
			return false
		}
	}
	return true
}

// WithdrawRequest answers svc.v1.wallet.withdraw.request.
func (a *API) WithdrawRequest(ctx context.Context, req walletv1.WithdrawRequest) (walletv1.WithdrawReply, error) {
	if err := req.Validate(); err != nil {
		return walletv1.WithdrawReply{}, fault(CodeInvalidArgument, "%v", err)
	}
	if !a.auth.Authorize(ctx, req.Caller.ServiceID, req.Caller.ServiceKey, req.TelegramID) {
		return walletv1.WithdrawReply{}, fault(CodeUnauthenticated, "caller %q is not authorized", req.Caller.ServiceID)
	}
	if err := requireService(req.Caller, ServiceWalletBot); err != nil {
		return walletv1.WithdrawReply{}, err
	}
	// TON only. Internal credit is spendable but must never become real money.
	if req.Amount.Asset() != moneyv1.AssetTON {
		return walletv1.WithdrawReply{}, because(CodeFailedPrecondition, walletv1.ReasonNotWithdrawable,
			"%s cannot be withdrawn", req.Amount.Asset())
	}
	if req.Amount.Minor() < a.limits.WithdrawMin {
		return walletv1.WithdrawReply{}, because(CodeInvalidArgument, walletv1.ReasonWithdrawBelowMin,
			"the minimum withdrawal is %d nanoton, asked for %d", a.limits.WithdrawMin, req.Amount.Minor())
	}
	address := strings.TrimSpace(req.Address)
	if _, err := tonaddr.Parse(address); err != nil {
		return walletv1.WithdrawReply{}, because(CodeInvalidArgument, walletv1.ReasonBadAddress, "%v", err)
	}
	if !validMemo(req.Memo) {
		return walletv1.WithdrawReply{}, because(CodeInvalidArgument, walletv1.ReasonBadMemo,
			"the memo must be valid text of at most %d bytes with no control characters", walletv1.MaxMemoBytes)
	}

	user := userParty(req.TelegramID)
	owner := AccountFor(user, money.AssetTON)
	if _, err := a.store.Account(ctx, owner); err != nil {
		if errors.Is(err, store.ErrAccountNotFound) {
			return walletv1.WithdrawReply{}, because(CodeFailedPrecondition, walletv1.ReasonInsufficientFunds,
				"the user has no wallet")
		}
		return walletv1.WithdrawReply{}, fault(CodeInternal, "reading the account: %v", err)
	}
	// The hold account may not exist yet for a user who never held anything.
	if err := a.ensureAccounts(ctx, user, true); err != nil {
		return walletv1.WithdrawReply{}, err
	}

	txID, err := a.ids.NewTxID()
	if err != nil {
		return walletv1.WithdrawReply{}, fault(CodeInternal, "generating a transaction id: %v", err)
	}
	w, replayed, err := a.store.CreateWithdrawal(ctx, store.NewWithdrawal{
		TelegramID:  req.TelegramID,
		Owner:       owner,
		HoldAccount: HoldAccountFor(user, money.AssetTON),
		Amount:      req.Amount,
		Fee:         a.limits.WithdrawFee,
		Address:     address,
		Memo:        req.Memo,
		RequestKey:  a.scoped(req.Caller, req.IdempotencyKey),
		MaxPending:  a.limits.WithdrawMaxPending,
		HoldTxID:    txID,
		At:          a.clock.Now().UTC(),
	})
	if err != nil {
		return walletv1.WithdrawReply{}, classify(err)
	}
	return walletv1.WithdrawReply{Withdrawal: toWire(w), Replayed: replayed}, nil
}

// WithdrawCancel answers svc.v1.wallet.withdraw.cancel.
func (a *API) WithdrawCancel(ctx context.Context, req walletv1.WithdrawCancelRequest) (walletv1.WithdrawReply, error) {
	if err := req.Validate(); err != nil {
		return walletv1.WithdrawReply{}, fault(CodeInvalidArgument, "%v", err)
	}
	if !a.auth.Authorize(ctx, req.Caller.ServiceID, req.Caller.ServiceKey, req.TelegramID) {
		return walletv1.WithdrawReply{}, fault(CodeUnauthenticated, "caller %q is not authorized", req.Caller.ServiceID)
	}
	if err := requireService(req.Caller, ServiceWalletBot); err != nil {
		return walletv1.WithdrawReply{}, err
	}
	txID, err := a.ids.NewTxID()
	if err != nil {
		return walletv1.WithdrawReply{}, fault(CodeInternal, "generating a transaction id: %v", err)
	}
	w, replayed, err := a.store.CancelWithdrawal(ctx, req.TelegramID, req.ID, txID, a.clock.Now().UTC())
	if err != nil {
		return walletv1.WithdrawReply{}, classify(err)
	}
	return walletv1.WithdrawReply{Withdrawal: toWire(w), Replayed: replayed}, nil
}

// Withdrawals answers svc.v1.wallet.withdrawals: one user's own list.
func (a *API) Withdrawals(ctx context.Context, req walletv1.WithdrawalsRequest) (walletv1.WithdrawalList, error) {
	if err := req.Validate(); err != nil {
		return walletv1.WithdrawalList{}, fault(CodeInvalidArgument, "%v", err)
	}
	if !a.auth.Authorize(ctx, req.Caller.ServiceID, req.Caller.ServiceKey, req.TelegramID) {
		return walletv1.WithdrawalList{}, fault(CodeUnauthenticated, "caller %q is not authorized", req.Caller.ServiceID)
	}
	if err := requireService(req.Caller, a.access.Readers...); err != nil {
		return walletv1.WithdrawalList{}, err
	}
	return a.list(ctx, store.WithdrawalFilter{TelegramID: req.TelegramID, Before: req.Before, Limit: req.Limit})
}

// AdminWithdrawals answers svc.v1.wallet.admin.withdrawals.
func (a *API) AdminWithdrawals(ctx context.Context, req walletv1.AdminWithdrawalsRequest) (walletv1.WithdrawalList, error) {
	if err := req.Validate(); err != nil {
		return walletv1.WithdrawalList{}, fault(CodeInvalidArgument, "%v", err)
	}
	if !a.auth.Authorize(ctx, req.Caller.ServiceID, req.Caller.ServiceKey, 0) {
		return walletv1.WithdrawalList{}, fault(CodeUnauthenticated, "caller %q is not authorized", req.Caller.ServiceID)
	}
	if err := requireService(req.Caller, a.access.Admin...); err != nil {
		return walletv1.WithdrawalList{}, err
	}
	return a.list(ctx, store.WithdrawalFilter{Status: req.Status, Before: req.Before, Limit: req.Limit})
}

func (a *API) list(ctx context.Context, f store.WithdrawalFilter) (walletv1.WithdrawalList, error) {
	if f.Limit == 0 {
		f.Limit = walletv1.StatementDefaultLimit
	}
	ws, next, err := a.store.Withdrawals(ctx, f)
	if err != nil {
		return walletv1.WithdrawalList{}, fault(CodeInternal, "listing withdrawals: %v", err)
	}
	out := walletv1.WithdrawalList{Items: make([]walletv1.Withdrawal, 0, len(ws)), NextBefore: next}
	for _, w := range ws {
		out.Items = append(out.Items, toWire(w))
	}
	return out, nil
}

// AdminWithdrawClaim answers svc.v1.wallet.admin.withdraw.claim: "start payout".
//
// The operator claims BEFORE sending the TON. From then on the user cannot
// cancel, which is what stops them seeing the TON arrive, cancelling, and
// keeping both. No money moves; the hold stays.
func (a *API) AdminWithdrawClaim(ctx context.Context, req walletv1.AdminWithdrawClaimRequest) (walletv1.WithdrawReply, error) {
	if err := req.Validate(); err != nil {
		return walletv1.WithdrawReply{}, fault(CodeInvalidArgument, "%v", err)
	}
	if !a.auth.Authorize(ctx, req.Caller.ServiceID, req.Caller.ServiceKey, 0) {
		return walletv1.WithdrawReply{}, fault(CodeUnauthenticated, "caller %q is not authorized", req.Caller.ServiceID)
	}
	if err := requireService(req.Caller, a.access.Admin...); err != nil {
		return walletv1.WithdrawReply{}, err
	}
	w, replayed, err := a.store.ClaimWithdrawal(ctx, req.ID, strings.TrimSpace(req.ClaimedBy),
		a.scoped(req.Caller, req.IdempotencyKey), a.clock.Now().UTC())
	if err != nil {
		return walletv1.WithdrawReply{}, classify(err)
	}
	return walletv1.WithdrawReply{Withdrawal: toWire(w), Replayed: replayed}, nil
}

// AdminWithdrawDecide answers svc.v1.wallet.admin.withdraw.decide.
func (a *API) AdminWithdrawDecide(ctx context.Context, req walletv1.AdminWithdrawDecideRequest) (walletv1.WithdrawReply, error) {
	if err := req.Validate(); err != nil {
		return walletv1.WithdrawReply{}, fault(CodeInvalidArgument, "%v", err)
	}
	if !a.auth.Authorize(ctx, req.Caller.ServiceID, req.Caller.ServiceKey, 0) {
		return walletv1.WithdrawReply{}, fault(CodeUnauthenticated, "caller %q is not authorized", req.Caller.ServiceID)
	}
	if err := requireService(req.Caller, a.access.Admin...); err != nil {
		return walletv1.WithdrawReply{}, err
	}

	txID, err := a.ids.NewTxID()
	if err != nil {
		return walletv1.WithdrawReply{}, fault(CodeInternal, "generating a transaction id: %v", err)
	}
	d := store.Decision{
		ID: req.ID, DecidedBy: strings.TrimSpace(req.DecidedBy),
		DecideKey: a.scoped(req.Caller, req.IdempotencyKey),
		TxID:      txID, At: a.clock.Now().UTC(),
	}

	var (
		w        store.Withdrawal
		replayed bool
	)
	switch req.Decision {
	case walletv1.DecisionApprove:
		d.TxHash = strings.TrimSpace(req.TxHash)
		if !validTxHash(d.TxHash) {
			return walletv1.WithdrawReply{}, because(CodeInvalidArgument, walletv1.ReasonBadTxHash,
				"the transaction hash must be 1-%d letters, digits or + / = - _", walletv1.MaxTxHashChars)
		}
		d.Chain, d.Revenue = chainTON(), a.revenue
		w, replayed, err = a.store.ApproveWithdrawal(ctx, d)
	case walletv1.DecisionReject:
		d.Reason = strings.TrimSpace(req.Reason)
		w, replayed, err = a.store.RejectWithdrawal(ctx, d)
	default:
		return walletv1.WithdrawReply{}, fault(CodeInvalidArgument, "unknown decision %q", req.Decision)
	}
	if err != nil {
		return walletv1.WithdrawReply{}, classify(err)
	}
	return walletv1.WithdrawReply{Withdrawal: toWire(w), Replayed: replayed}, nil
}

// AdminWithdrawTotals answers svc.v1.wallet.admin.withdraw.totals.
func (a *API) AdminWithdrawTotals(ctx context.Context, req walletv1.AdminWithdrawTotalsRequest) (walletv1.AdminWithdrawTotals, error) {
	if err := req.Validate(); err != nil {
		return walletv1.AdminWithdrawTotals{}, fault(CodeInvalidArgument, "%v", err)
	}
	if !a.auth.Authorize(ctx, req.Caller.ServiceID, req.Caller.ServiceKey, 0) {
		return walletv1.AdminWithdrawTotals{}, fault(CodeUnauthenticated, "caller %q is not authorized", req.Caller.ServiceID)
	}
	if err := requireService(req.Caller, a.access.Totals...); err != nil {
		return walletv1.AdminWithdrawTotals{}, err
	}
	t, err := a.store.WithdrawalTotals(ctx)
	if err != nil {
		return walletv1.AdminWithdrawTotals{}, fault(CodeInternal, "totals: %v", err)
	}
	return walletv1.AdminWithdrawTotals{
		PendingCount: t.PendingCount, PendingPayout: money.MustNew(money.AssetTON, t.PendingPayout),
		ProcessingCount: t.ProcessingCount, ProcessingPayout: money.MustNew(money.AssetTON, t.ProcessingPayout),
		SentCount: t.SentCount, SentPayout: money.MustNew(money.AssetTON, t.SentPayout),
	}, nil
}

// Limits answers svc.v1.wallet.limits: the limits walletd enforces, so a front
// end shows these and not a copy. With a telegram_id it adds that person's
// remaining daily transfer allowance (read only; it consumes nothing).
func (a *API) Limits(ctx context.Context, req walletv1.LimitsRequest) (walletv1.LimitsReply, error) {
	if err := req.Validate(); err != nil {
		return walletv1.LimitsReply{}, fault(CodeInvalidArgument, "%v", err)
	}
	if !a.auth.Authorize(ctx, req.Caller.ServiceID, req.Caller.ServiceKey, req.TelegramID) {
		return walletv1.LimitsReply{}, fault(CodeUnauthenticated, "caller %q is not authorized", req.Caller.ServiceID)
	}
	if err := requireService(req.Caller, a.access.Readers...); err != nil {
		return walletv1.LimitsReply{}, err
	}
	l := a.limits
	out := walletv1.LimitsReply{
		WithdrawMin:        moneyv1.MustNew(moneyv1.AssetTON, l.WithdrawMin),
		WithdrawFee:        moneyv1.MustNew(moneyv1.AssetTON, l.WithdrawFee),
		WithdrawMaxPending: l.WithdrawMaxPending,
		P2PMaxPerTransfer:  moneyv1.MustNew(moneyv1.AssetTON, l.P2PMaxPerTransfer),
		P2PDailyCap:        moneyv1.MustNew(moneyv1.AssetTON, l.P2PDailyCap),
	}
	if req.TelegramID > 0 {
		used, err := a.store.P2PUsed(ctx, req.TelegramID, a.clock.Now())
		if err != nil {
			return walletv1.LimitsReply{}, fault(CodeInternal, "reading today's transfers: %v", err)
		}
		left := l.P2PDailyCap - used
		if left < 0 {
			left = 0
		}
		r := moneyv1.MustNew(moneyv1.AssetTON, left)
		out.P2PDailyRemaining = &r
	}
	return out, nil
}
