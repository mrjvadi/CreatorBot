package console

import (
	"context"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
	walletv1 "github.com/mrjvadi/platform-contracts/wallet/v1"
	"github.com/mrjvadi/platform-sdk-go/natsx"
)

// FinanceAdmin is the operator's view of the money: the wallet's
// ledger and creator's reconciliation runs. Separate from Console so a console
// without it turns the routes off with 501.
type FinanceAdmin interface {
	FinanceOverview(ctx context.Context, req walletv1.FinanceOverviewRequest) (walletv1.FinanceOverview, error)
	Ledger(ctx context.Context, req walletv1.LedgerRequest) (walletv1.LedgerReply, error)
	LedgerTx(ctx context.Context, id string) (walletv1.LedgerTx, error)
	Reconciliations(ctx context.Context, limit, offset int) (creatorv1.ReconciliationList, error)
	Refund(ctx context.Context, req walletv1.RefundRequest) (walletv1.RefundReply, error)
}

var _ FinanceAdmin = (*Client)(nil)

// FinanceOverview reads balances and the movements of a period.
func (c *Client) FinanceOverview(ctx context.Context, req walletv1.FinanceOverviewRequest) (walletv1.FinanceOverview, error) {
	req.Caller = c.wallet
	if err := req.Validate(); err != nil {
		return walletv1.FinanceOverview{}, err
	}
	return natsx.Request[walletv1.FinanceOverviewRequest, walletv1.FinanceOverview](ctx, c.conn, walletv1.SubjAdminFinanceOverview, req)
}

// Ledger reads a page of ledger transactions.
func (c *Client) Ledger(ctx context.Context, req walletv1.LedgerRequest) (walletv1.LedgerReply, error) {
	req.Caller = c.wallet
	if err := req.Validate(); err != nil {
		return walletv1.LedgerReply{}, err
	}
	return natsx.Request[walletv1.LedgerRequest, walletv1.LedgerReply](ctx, c.conn, walletv1.SubjAdminLedger, req)
}

// LedgerTx reads one transaction with its sides.
func (c *Client) LedgerTx(ctx context.Context, id string) (walletv1.LedgerTx, error) {
	req := walletv1.LedgerTxRequest{Caller: c.wallet, TransactionID: id}
	if err := req.Validate(); err != nil {
		return walletv1.LedgerTx{}, err
	}
	return natsx.Request[walletv1.LedgerTxRequest, walletv1.LedgerTx](ctx, c.conn, walletv1.SubjAdminLedgerTx, req)
}

// Refund pays money back to who paid it.
func (c *Client) Refund(ctx context.Context, req walletv1.RefundRequest) (walletv1.RefundReply, error) {
	req.Caller = c.wallet
	if err := req.Validate(); err != nil {
		return walletv1.RefundReply{}, err
	}
	return natsx.Request[walletv1.RefundRequest, walletv1.RefundReply](ctx, c.conn, walletv1.SubjAdminRefund, req)
}

// Reconciliations reads past reconciliation runs.
func (c *Client) Reconciliations(ctx context.Context, limit, offset int) (creatorv1.ReconciliationList, error) {
	return ask[creatorv1.ReconciliationsRequest, creatorv1.ReconciliationList](ctx, c, creatorv1.SubjAdminReconciliations,
		creatorv1.ReconciliationsRequest{Caller: c.caller, Limit: limit, Offset: offset})
}
