package console

import (
	"context"

	walletv1 "github.com/mrjvadi/platform-contracts/wallet/v1"
	"github.com/mrjvadi/platform-sdk-go/natsx"
)

// WithdrawalAdmin is the operator's side of TON withdrawals, served by the
// wallet. It is a separate interface (like AdminLister) so a console without it
// turns the routes off with 501 instead of failing to compile.
//
// The idempotency key and the operator's name are decided by the hub from the
// session, never taken from a request body.
type WithdrawalAdmin interface {
	AdminWithdrawals(ctx context.Context, status string, limit int, before int64) (walletv1.WithdrawalList, error)
	AdminWithdrawClaim(ctx context.Context, key string, id int64, by string) (walletv1.WithdrawReply, error)
	AdminWithdrawDecide(ctx context.Context, d WithdrawDecision) (walletv1.WithdrawReply, error)
	AdminWithdrawTotals(ctx context.Context) (walletv1.AdminWithdrawTotals, error)
	// UserStatement reads one user's own ledger lines (svc.v1.wallet.statement).
	UserStatement(ctx context.Context, telegramID int64, limit int) (walletv1.StatementReply, error)
}

// WithdrawDecision is one approve or reject.
type WithdrawDecision struct {
	Key, Decision, TxHash, Reason, By string
	ID                                int64
}

var _ WithdrawalAdmin = (*Client)(nil)

func (c *Client) AdminWithdrawals(ctx context.Context, status string, limit int, before int64) (walletv1.WithdrawalList, error) {
	req := walletv1.AdminWithdrawalsRequest{Caller: c.wallet, Status: status, Limit: limit, Before: before}
	if err := req.Validate(); err != nil {
		return walletv1.WithdrawalList{}, err
	}
	return natsx.Request[walletv1.AdminWithdrawalsRequest, walletv1.WithdrawalList](ctx, c.conn, walletv1.SubjAdminWithdrawals, req)
}

func (c *Client) AdminWithdrawClaim(ctx context.Context, key string, id int64, by string) (walletv1.WithdrawReply, error) {
	req := walletv1.AdminWithdrawClaimRequest{Caller: c.wallet, IdempotencyKey: key, ID: id, ClaimedBy: by}
	if err := req.Validate(); err != nil {
		return walletv1.WithdrawReply{}, err
	}
	return natsx.Request[walletv1.AdminWithdrawClaimRequest, walletv1.WithdrawReply](ctx, c.conn, walletv1.SubjAdminWithdrawClaim, req)
}

func (c *Client) AdminWithdrawDecide(ctx context.Context, d WithdrawDecision) (walletv1.WithdrawReply, error) {
	req := walletv1.AdminWithdrawDecideRequest{Caller: c.wallet, IdempotencyKey: d.Key, ID: d.ID, Decision: d.Decision, TxHash: d.TxHash, Reason: d.Reason, DecidedBy: d.By}
	if err := req.Validate(); err != nil {
		return walletv1.WithdrawReply{}, err
	}
	return natsx.Request[walletv1.AdminWithdrawDecideRequest, walletv1.WithdrawReply](ctx, c.conn, walletv1.SubjAdminWithdrawDecide, req)
}

func (c *Client) AdminWithdrawTotals(ctx context.Context) (walletv1.AdminWithdrawTotals, error) {
	req := walletv1.AdminWithdrawTotalsRequest{Caller: c.wallet}
	return natsx.Request[walletv1.AdminWithdrawTotalsRequest, walletv1.AdminWithdrawTotals](ctx, c.conn, walletv1.SubjAdminWithdrawTotals, req)
}

func (c *Client) UserStatement(ctx context.Context, telegramID int64, limit int) (walletv1.StatementReply, error) {
	req := walletv1.StatementRequest{Caller: c.wallet, TelegramID: telegramID, Limit: limit}
	if err := req.Validate(); err != nil {
		return walletv1.StatementReply{}, err
	}
	return natsx.Request[walletv1.StatementRequest, walletv1.StatementReply](ctx, c.conn, walletv1.SubjStatement, req)
}
