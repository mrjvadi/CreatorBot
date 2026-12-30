package walletapi

import (
	"context"
	"errors"
	"strconv"

	moneyv1 "github.com/mrjvadi/platform-contracts/money/v1"
	walletv1 "github.com/mrjvadi/platform-contracts/wallet/v1"

	"github.com/mrjvadi/wallet/internal/ledger"
	"github.com/mrjvadi/wallet/internal/money"
	"github.com/mrjvadi/wallet/internal/store"
)

func ledgerAccount(id string) ledger.AccountID { return ledger.AccountID(id) }

func userParty(telegramID int64) walletv1.Party {
	return walletv1.Party{Kind: walletv1.PartyUser, ID: strconv.FormatInt(telegramID, 10)}
}

// P2P answers svc.v1.wallet.p2p: TON from one user to another.
//
// This is the only way the Telegram bot moves money between users, and it is
// deliberately narrower than Transfer: the bot never holds the general
// transfer subject, and the wallet bounds what a compromised bot can do —
// TON only, nothing larger than the per-transfer maximum, nothing beyond the
// sender's daily cap (consumed in the same database transaction as the
// posting), and only to a recipient who already has a wallet.
//
// It does not consult the debit policy and walletbot is not in it: the
// authority to move a user's money here comes from this narrow subject, not
// from a general right to debit users.
func (a *API) P2P(ctx context.Context, req walletv1.P2PRequest) (walletv1.P2PReply, error) {
	if err := req.Validate(); err != nil {
		return walletv1.P2PReply{}, fault(CodeInvalidArgument, "%v", err)
	}
	if !a.auth.Authorize(ctx, req.Caller.ServiceID, req.Caller.ServiceKey, req.FromTelegramID) {
		return walletv1.P2PReply{}, fault(CodeUnauthenticated, "caller %q is not authorized", req.Caller.ServiceID)
	}
	if err := requireService(req.Caller, ServiceWalletBot); err != nil {
		return walletv1.P2PReply{}, err
	}
	if req.Asset != moneyv1.AssetTON || req.Amount.Asset() != moneyv1.AssetTON {
		return walletv1.P2PReply{}, because(CodeInvalidArgument, walletv1.ReasonUnsupportedAsset,
			"only TON can be sent between users, not %s", req.Asset)
	}
	if req.FromTelegramID == req.ToTelegramID {
		return walletv1.P2PReply{}, because(CodeInvalidArgument, walletv1.ReasonSelfTransfer,
			"a user cannot send to themselves")
	}
	if req.Amount.Minor() > a.limits.P2PMaxPerTransfer {
		return walletv1.P2PReply{}, because(CodeInvalidArgument, walletv1.ReasonP2POverLimit,
			"a transfer is at most %d nanoton, asked for %d", a.limits.P2PMaxPerTransfer, req.Amount.Minor())
	}

	from := AccountFor(userParty(req.FromTelegramID), money.AssetTON)
	to := AccountFor(userParty(req.ToTelegramID), money.AssetTON)

	// The recipient must already have a wallet. Opening one on demand would let
	// a mistyped id receive the money, with nobody able to claim it.
	if _, err := a.store.Account(ctx, to); err != nil {
		if errors.Is(err, store.ErrAccountNotFound) {
			return walletv1.P2PReply{}, because(CodeFailedPrecondition, walletv1.ReasonRecipientUnknown,
				"the recipient has no wallet")
		}
		return walletv1.P2PReply{}, fault(CodeInternal, "reading the recipient: %v", err)
	}
	// A sender with no account has nothing; do not open one to find out.
	if _, err := a.store.Account(ctx, from); err != nil {
		if errors.Is(err, store.ErrAccountNotFound) {
			return walletv1.P2PReply{}, because(CodeFailedPrecondition, walletv1.ReasonInsufficientFunds,
				"the sender has no wallet")
		}
		return walletv1.P2PReply{}, fault(CodeInternal, "reading the sender: %v", err)
	}

	txID, err := a.ids.NewTxID()
	if err != nil {
		return walletv1.P2PReply{}, fault(CodeInternal, "generating a transaction id: %v", err)
	}
	debit, err := req.Amount.Neg()
	if err != nil {
		return walletv1.P2PReply{}, fault(CodeInternal, "%v", err)
	}
	now := a.clock.Now().UTC()

	posted, replayed, used, err := a.store.P2PTransfer(ctx, ledger.Transaction{
		ID:             txID,
		IdempotencyKey: a.scoped(req.Caller, req.IdempotencyKey),
		Reason:         "p2p",
		CreatedAt:      now,
		Entries: []ledger.Entry{
			{Account: from, Amount: debit},
			{Account: to, Amount: req.Amount.Amount()},
		},
	}, req.FromTelegramID, now, req.Amount, a.limits.P2PDailyCap)
	if err != nil {
		return walletv1.P2PReply{}, classify(err)
	}

	remaining := a.limits.P2PDailyCap - used
	if remaining < 0 {
		remaining = 0
	}
	return walletv1.P2PReply{
		TransactionID:  string(posted),
		Replayed:       replayed,
		DailyRemaining: money.MustNew(money.AssetTON, remaining),
	}, nil
}

// Statement answers svc.v1.wallet.statement: a user's own ledger entries,
// newest first, cursor paginated.
func (a *API) Statement(ctx context.Context, req walletv1.StatementRequest) (walletv1.StatementReply, error) {
	if err := req.Validate(); err != nil {
		return walletv1.StatementReply{}, fault(CodeInvalidArgument, "%v", err)
	}
	if !a.auth.Authorize(ctx, req.Caller.ServiceID, req.Caller.ServiceKey, req.TelegramID) {
		return walletv1.StatementReply{}, fault(CodeUnauthenticated, "caller %q is not authorized", req.Caller.ServiceID)
	}
	if err := requireService(req.Caller, a.access.Readers...); err != nil {
		return walletv1.StatementReply{}, err
	}
	limit := req.Limit
	if limit == 0 {
		limit = walletv1.StatementDefaultLimit
	}

	rows, next, err := a.store.Statement(ctx, []ledger.AccountID{
		AccountFor(userParty(req.TelegramID), money.AssetTON),
		AccountFor(userParty(req.TelegramID), money.AssetCredit),
	}, req.Before, limit)
	if err != nil {
		return walletv1.StatementReply{}, fault(CodeInternal, "reading the statement: %v", err)
	}
	out := walletv1.StatementReply{Entries: make([]walletv1.StatementEntry, 0, len(rows)), NextBefore: next}
	for _, r := range rows {
		out.Entries = append(out.Entries, walletv1.StatementEntry{
			Seq: r.Seq, TransactionID: string(r.TransactionID), Reason: r.Reason,
			Amount: r.Amount, BalanceAfter: r.BalanceAfter,
			Counterparty: string(r.Counterparty), At: r.At,
		})
	}
	return out, nil
}
