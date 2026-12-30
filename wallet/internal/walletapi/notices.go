package walletapi

import (
	"context"
	"time"

	moneyv1 "github.com/mrjvadi/platform-contracts/money/v1"
	walletv1 "github.com/mrjvadi/platform-contracts/wallet/v1"
)

// Notice delivery tuning. A claimed notice is the claimer's for NoticeLease;
// if it neither acknowledges nor releases it, the lease runs out and the row
// is handed out again (at-least-once). After NoticeMaxAttempts hand-outs a row
// is given up on rather than tried forever.
const (
	NoticeLease       = 2 * time.Minute
	NoticeMaxAttempts = 10
	noticeDefaultTake = 10
)

// NoticesClaim answers svc.v1.wallet.notices.claim: the outbox walletd fills in
// the same transaction as each withdrawal decision, handed to the Telegram
// front end, since walletd itself never talks to Telegram. Only walletbot.
func (a *API) NoticesClaim(ctx context.Context, req walletv1.NoticesClaimRequest) (walletv1.NoticesClaimReply, error) {
	if err := req.Validate(); err != nil {
		return walletv1.NoticesClaimReply{}, fault(CodeInvalidArgument, "%v", err)
	}
	if !a.auth.Authorize(ctx, req.Caller.ServiceID, req.Caller.ServiceKey, 0) {
		return walletv1.NoticesClaimReply{}, fault(CodeUnauthenticated, "caller %q is not authorized", req.Caller.ServiceID)
	}
	if err := requireService(req.Caller, ServiceWalletBot); err != nil {
		return walletv1.NoticesClaimReply{}, err
	}
	limit := req.Limit
	if limit == 0 {
		limit = noticeDefaultTake
	}
	ns, err := a.store.ClaimNotices(ctx, limit, a.clock.Now().UTC(), NoticeLease, NoticeMaxAttempts)
	if err != nil {
		return walletv1.NoticesClaimReply{}, fault(CodeInternal, "claiming notices: %v", err)
	}
	out := walletv1.NoticesClaimReply{Items: make([]walletv1.Notice, 0, len(ns))}
	ton := func(m int64) moneyv1.Amount { return moneyv1.MustNew(moneyv1.AssetTON, m) }
	for _, n := range ns {
		out.Items = append(out.Items, walletv1.Notice{
			ID: n.ID, TelegramID: n.TelegramID, Kind: n.Kind, Attempts: n.Attempts,
			Payload: walletv1.NoticePayload{
				WithdrawalID: n.Payload.WithdrawalID, Amount: ton(n.Payload.AmountMinor), Fee: ton(n.Payload.FeeMinor),
				Payout: ton(n.Payload.PayoutMinor), TxHash: n.Payload.TxHash, Reason: n.Payload.Reason,
			},
		})
	}
	return out, nil
}

// NoticesAck answers svc.v1.wallet.notices.ack. Idempotent.
func (a *API) NoticesAck(ctx context.Context, req walletv1.NoticeAckRequest) (walletv1.NoticeAckReply, error) {
	if err := req.Validate(); err != nil {
		return walletv1.NoticeAckReply{}, fault(CodeInvalidArgument, "%v", err)
	}
	if !a.auth.Authorize(ctx, req.Caller.ServiceID, req.Caller.ServiceKey, 0) {
		return walletv1.NoticeAckReply{}, fault(CodeUnauthenticated, "caller %q is not authorized", req.Caller.ServiceID)
	}
	if err := requireService(req.Caller, ServiceWalletBot); err != nil {
		return walletv1.NoticeAckReply{}, err
	}
	state, err := a.store.AckNotice(ctx, req.ID, req.Outcome, a.clock.Now().UTC(), NoticeMaxAttempts)
	if err != nil {
		return walletv1.NoticeAckReply{}, classify(err)
	}
	return walletv1.NoticeAckReply{ID: req.ID, State: state}, nil
}
