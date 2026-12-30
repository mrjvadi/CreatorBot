package walletapi

import (
	"context"
	"errors"
	"fmt"
	"time"

	walletv1 "github.com/mrjvadi/platform-contracts/wallet/v1"

	"github.com/mrjvadi/wallet/internal/ledger"
	"github.com/mrjvadi/wallet/internal/money"
	"github.com/mrjvadi/wallet/internal/store"
)

// The operator's finance queries. Only AdminRefund (refunds.go) moves money.

// financeStore is what these queries need; the Postgres store has it.
type financeStore interface {
	FinanceTotals(ctx context.Context, from, to time.Time) (store.FinanceTotals, error)
	LedgerTransactions(ctx context.Context, f store.LedgerFilter) (store.LedgerPage, error)
	LedgerTotals(ctx context.Context, f store.LedgerFilter) (count, sum int64, err error)
	LedgerReasons(ctx context.Context) ([]string, error)
	LedgerDetail(ctx context.Context, id string) (store.LedgerDetail, error)
	Audit(ctx context.Context) ([]store.Drift, error)
	TotalByAsset(ctx context.Context) (map[money.Asset]int64, error)
	WithdrawalTotals(ctx context.Context) (store.WithdrawalTotals, error)
}

// finance authorizes an operator and returns the store that can answer.
func (a *API) finance(ctx context.Context, c walletv1.Caller) (financeStore, error) {
	if !a.auth.Authorize(ctx, c.ServiceID, c.ServiceKey, 0) {
		return nil, fault(CodeUnauthenticated, "caller %q is not authorized", c.ServiceID)
	}
	if err := requireService(c, a.access.Admin...); err != nil {
		return nil, err
	}
	fs, ok := a.store.(financeStore)
	if !ok {
		return nil, fault(CodeInternal, "this store has no finance queries")
	}
	return fs, nil
}

func tonAmount(minor int64) money.Amount {
	// New only fails on an empty asset.
	m, _ := money.New(money.AssetTON, minor)
	return m
}

type periodTotals struct {
	store.FinanceTotals
	at time.Time
}

type ledgerChecks struct{ drifted, unbalanced int }

// checkLedger runs the ledger's own checks over every entry.
func checkLedger(ctx context.Context, fs financeStore) (ledgerChecks, error) {
	var out ledgerChecks
	drift, err := fs.Audit(ctx)
	if err != nil {
		return out, err
	}
	byAsset, err := fs.TotalByAsset(ctx)
	if err != nil {
		return out, err
	}
	out.drifted = len(drift)
	for _, sum := range byAsset {
		if sum != 0 {
			out.unbalanced++
		}
	}
	return out, nil
}

func unixOrZero(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.UnixNano()
}

// AdminFinanceOverview answers svc.v1.wallet.admin.finance.overview.
func (a *API) AdminFinanceOverview(ctx context.Context, req walletv1.FinanceOverviewRequest) (walletv1.FinanceOverview, error) {
	var out walletv1.FinanceOverview
	if err := req.Validate(); err != nil {
		return out, fault(CodeInvalidArgument, "%v", err)
	}
	fs, err := a.finance(ctx, req.Caller)
	if err != nil {
		return out, err
	}
	period := [2]int64{unixOrZero(req.From), unixOrZero(req.To)}
	t, err := a.totalsCache.get(ctx, a.clock, period, func(ctx context.Context) (periodTotals, error) {
		t, err := fs.FinanceTotals(ctx, req.From, req.To)
		return periodTotals{t, a.clock.Now()}, err
	})
	if err != nil {
		return out, fault(CodeInternal, "%v", err)
	}
	w, err := fs.WithdrawalTotals(ctx)
	if err != nil {
		return out, fault(CodeInternal, "%v", err)
	}
	checks, err := a.checksCache.get(ctx, a.clock, struct{}{}, func(ctx context.Context) (ledgerChecks, error) {
		return checkLedger(ctx, fs)
	})
	if err != nil {
		return out, fault(CodeInternal, "%v", err)
	}
	return walletv1.FinanceOverview{
		At:           t.at,
		UserBalances: tonAmount(t.FinanceTotals.UserBalances), Held: tonAmount(t.FinanceTotals.Held),
		Deposited: tonAmount(t.FinanceTotals.Deposited), ManualCredit: tonAmount(t.FinanceTotals.ManualCredit), Withdrawn: tonAmount(t.FinanceTotals.Withdrawn),
		Revenue:        tonAmount(t.RevenueSales + t.RevenueAds + t.RevenueFees + t.RevenueOther + t.RevenueRefunds),
		RevenueRefunds: tonAmount(t.FinanceTotals.RevenueRefunds),
		RevenueSales:   tonAmount(t.FinanceTotals.RevenueSales), RevenueAds: tonAmount(t.FinanceTotals.RevenueAds),
		RevenueFees: tonAmount(t.FinanceTotals.RevenueFees), RevenueOther: tonAmount(t.FinanceTotals.RevenueOther),
		PendingWithdrawals: w.PendingCount, PendingWithdrawalAmount: tonAmount(w.PendingPayout),
		DriftedAccounts: checks.drifted, UnbalancedAssets: checks.unbalanced,
	}, nil
}

// AdminLedger answers svc.v1.wallet.admin.ledger.
func (a *API) AdminLedger(ctx context.Context, req walletv1.LedgerRequest) (walletv1.LedgerReply, error) {
	var out walletv1.LedgerReply
	if err := req.Validate(); err != nil {
		return out, fault(CodeInvalidArgument, "%v", err)
	}
	fs, err := a.finance(ctx, req.Caller)
	if err != nil {
		return out, err
	}
	f := store.LedgerFilter{
		Reason: req.Reason, From: req.From, To: req.To,
		MinMinor: req.MinMinor, MaxMinor: req.MaxMinor, Before: req.Before, Limit: req.Limit,
	}
	if req.TelegramID > 0 {
		p := userParty(req.TelegramID)
		f.Accounts = []ledger.AccountID{AccountFor(p, money.AssetTON), HoldAccountFor(p, money.AssetTON)}
	}
	page, err := fs.LedgerTransactions(ctx, f)
	if err != nil {
		return out, fault(CodeInternal, "%v", err)
	}
	// The count and sum cover every match, so they are read apart from the
	// page and may be a moment older.
	all := f
	all.Before, all.Limit = 0, 0
	totals, err := a.ledgerCache.get(ctx, a.clock, fmt.Sprint(all), func(ctx context.Context) ([2]int64, error) {
		count, sum, err := fs.LedgerTotals(ctx, all)
		return [2]int64{count, sum}, err
	})
	if err != nil {
		return out, fault(CodeInternal, "%v", err)
	}
	reasons, err := fs.LedgerReasons(ctx)
	if err != nil {
		return out, fault(CodeInternal, "%v", err)
	}
	out = walletv1.LedgerReply{
		Items: make([]walletv1.LedgerRow, 0, len(page.Items)), NextBefore: page.NextBefore,
		Count: totals[0], Sum: tonAmount(totals[1]), Reasons: reasons,
	}
	for _, x := range page.Items {
		out.Items = append(out.Items, walletv1.LedgerRow{
			TransactionID: x.ID, Seq: x.Seq, Reason: x.Reason, At: x.At,
			Amount: tonAmount(x.Amount), From: x.From, To: x.To,
		})
	}
	return out, nil
}

// AdminLedgerTx answers svc.v1.wallet.admin.ledger.tx.
func (a *API) AdminLedgerTx(ctx context.Context, req walletv1.LedgerTxRequest) (walletv1.LedgerTx, error) {
	var out walletv1.LedgerTx
	if err := req.Validate(); err != nil {
		return out, fault(CodeInvalidArgument, "%v", err)
	}
	fs, err := a.finance(ctx, req.Caller)
	if err != nil {
		return out, err
	}
	d, err := fs.LedgerDetail(ctx, req.TransactionID)
	if errors.Is(err, store.ErrTxNotFound) {
		return out, fault(CodeNotFound, "no such transaction")
	}
	if err != nil {
		return out, fault(CodeInternal, "%v", err)
	}
	out = walletv1.LedgerTx{TransactionID: d.ID, Reason: d.Reason, Reference: d.Reference, At: d.At, Sides: make([]walletv1.LedgerSide, 0, len(d.Sides))}
	for _, s := range d.Sides {
		amount, err := money.New(money.Asset(s.Asset), s.Minor)
		if err != nil {
			return walletv1.LedgerTx{}, fault(CodeInternal, "%v", err)
		}
		after, err := money.New(money.Asset(s.Asset), s.BalanceAfter)
		if err != nil {
			return walletv1.LedgerTx{}, fault(CodeInternal, "%v", err)
		}
		out.Sides = append(out.Sides, walletv1.LedgerSide{Seq: s.Seq, Account: s.Account, Type: s.Type, Amount: amount, BalanceAfter: after})
	}
	if out.Refund, err = a.refundState(ctx, d.ID); err != nil {
		return walletv1.LedgerTx{}, fault(CodeInternal, "%v", err)
	}
	return out, nil
}
