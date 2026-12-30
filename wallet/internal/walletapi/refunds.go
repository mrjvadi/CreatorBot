package walletapi

import (
	"context"
	"errors"

	walletv1 "github.com/mrjvadi/platform-contracts/wallet/v1"

	"github.com/mrjvadi/wallet/internal/store"
)

// refundStore is what refunds need; the Postgres store has it.
type refundStore interface {
	RefundState(ctx context.Context, originalID string) (store.RefundState, error)
	Refund(ctx context.Context, r store.RefundRequest) (store.Refund, bool, error)
}

// refundState is nil when the store has no refunds.
func (a *API) refundState(ctx context.Context, id string) (*walletv1.RefundState, error) {
	rs, ok := a.store.(refundStore)
	if !ok {
		return nil, nil
	}
	s, err := rs.RefundState(ctx, id)
	if err != nil {
		return nil, err
	}
	out := &walletv1.RefundState{
		Refundable: s.Refundable, Cap: tonAmount(a.refundCap),
		Received: tonAmount(s.Received), Refunded: tonAmount(s.Refunded), Available: tonAmount(s.Available(a.refundCap)),
		Items: make([]walletv1.Refund, 0, len(s.Items)),
	}
	for _, r := range s.Items {
		out.Items = append(out.Items, refundWire(r))
	}
	return out, nil
}

func refundWire(r store.Refund) walletv1.Refund {
	return walletv1.Refund{TransactionID: r.TransactionID, Amount: tonAmount(r.Minor), Actor: r.Actor, Reason: r.Reason, At: r.At}
}

// AdminRefund answers svc.v1.wallet.admin.refund. Who may press the button is
// the panel's to decide; how much can move is decided here.
func (a *API) AdminRefund(ctx context.Context, req walletv1.RefundRequest) (walletv1.RefundReply, error) {
	var out walletv1.RefundReply
	if err := req.Validate(); err != nil {
		return out, fault(CodeInvalidArgument, "%v", err)
	}
	if _, err := a.finance(ctx, req.Caller); err != nil {
		return out, err
	}
	rs, ok := a.store.(refundStore)
	if !ok {
		return out, fault(CodeInternal, "this store has no refunds")
	}
	tx, err := a.ids.NewTxID()
	if err != nil {
		return out, fault(CodeInternal, "%v", err)
	}
	done, replayed, err := rs.Refund(ctx, store.RefundRequest{
		Key: req.Key, OriginalID: req.TransactionID, Minor: req.Minor, Cap: a.refundCap,
		Actor: req.Actor, Reason: req.Reason, TxID: tx, At: a.clock.Now(),
	})
	if err != nil {
		return out, refundFault(err)
	}
	return walletv1.RefundReply{Refund: refundWire(done), Replayed: replayed}, nil
}

func refundFault(err error) error {
	for _, known := range []struct {
		err          error
		code, reason string
	}{
		{store.ErrTxNotFound, CodeNotFound, ""},
		{store.ErrRefundsOff, CodeFailedPrecondition, walletv1.ReasonRefundsOff},
		{store.ErrNotRefundable, CodeFailedPrecondition, walletv1.ReasonNotRefundable},
		{store.ErrOverRefund, CodeFailedPrecondition, walletv1.ReasonOverRefund},
		{store.ErrOverCap, CodeFailedPrecondition, walletv1.ReasonOverRefundCap},
		{store.ErrInsufficientFunds, CodeFailedPrecondition, walletv1.ReasonInsufficientFunds},
		{store.ErrConflict, CodeConflict, walletv1.ReasonKeyReused},
	} {
		if errors.Is(err, known.err) {
			return because(known.code, known.reason, "%v", err)
		}
	}
	return fault(CodeInternal, "%v", err)
}
