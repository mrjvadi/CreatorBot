package walletapi

import (
	"fmt"
	"testing"
	"time"

	walletv1 "github.com/mrjvadi/platform-contracts/wallet/v1"

	"github.com/mrjvadi/wallet/internal/ledger"
	"github.com/mrjvadi/wallet/internal/money"
)

func TestFinanceIsForOperatorsOnly(t *testing.T) {
	r := newRig(t)
	bot := caller("walletbot")
	if _, err := r.api.AdminFinanceOverview(r.ctx, walletv1.FinanceOverviewRequest{Caller: bot}); err == nil {
		t.Fatal("a bot read the finance overview")
	}
	if _, err := r.api.AdminLedger(r.ctx, walletv1.LedgerRequest{Caller: bot}); err == nil {
		t.Fatal("a bot read the ledger")
	}
	if _, err := r.api.AdminLedgerTx(r.ctx, walletv1.LedgerTxRequest{Caller: bot, TransactionID: "x"}); err == nil {
		t.Fatal("a bot read a transaction")
	}
}

func TestFinanceOverviewAndLedger(t *testing.T) {
	r := newRig(t)
	panel := caller("panel")
	// 10 TON arrives from the chain for user 1, 4 TON is issued to user 2 by
	// hand, user 1 sends 3 TON to user 2, user 2 buys for 2 TON.
	r.user(1, 10*oneTON)
	r.user(2, 0)
	r.post("card", "credit.grant", "system:treasury:TON", "user:2:TON", 4*oneTON)
	r.post("send", "p2p", "user:1:TON", "user:2:TON", 3*oneTON)
	r.post("buy", "hold.capture", "user:2:TON", "system:revenue:TON", 2*oneTON)

	o, err := r.api.AdminFinanceOverview(r.ctx, walletv1.FinanceOverviewRequest{Caller: panel})
	if err != nil {
		t.Fatal(err)
	}
	got := []int64{o.UserBalances.Minor(), o.Held.Minor(), o.Deposited.Minor(), o.ManualCredit.Minor(), o.Withdrawn.Minor(), o.Revenue.Minor(), o.RevenueSales.Minor()}
	want := []int64{12 * oneTON, 0, 10 * oneTON, 4 * oneTON, 0, 2 * oneTON, 2 * oneTON}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("overview %v, want %v", got, want)
		}
	}
	if o.DriftedAccounts != 0 || o.UnbalancedAssets != 0 {
		t.Fatalf("ledger checks: %+v", o)
	}
	// A period before anything happened has no movements but the same balances.
	past, err := r.api.AdminFinanceOverview(r.ctx, walletv1.FinanceOverviewRequest{Caller: panel, To: r.clock.Now().Add(-time.Hour)})
	if err != nil || past.Deposited.Minor() != 0 || past.UserBalances.Minor() != 12*oneTON {
		t.Fatalf("past: %+v %v", past, err)
	}

	all, err := r.api.AdminLedger(r.ctx, walletv1.LedgerRequest{Caller: panel, Limit: 2})
	if err != nil {
		t.Fatal(err)
	}
	if all.Count != 4 || len(all.Items) != 2 || all.NextBefore == 0 || all.Sum.Minor() != 19*oneTON {
		t.Fatalf("ledger: count %d items %d sum %d", all.Count, len(all.Items), all.Sum.Minor())
	}
	rest, err := r.api.AdminLedger(r.ctx, walletv1.LedgerRequest{Caller: panel, Before: all.NextBefore})
	if err != nil || len(rest.Items) != 2 || rest.NextBefore != 0 || rest.Count != 4 {
		t.Fatalf("second page: %+v %v", rest, err)
	}
	one, err := r.api.AdminLedger(r.ctx, walletv1.LedgerRequest{Caller: panel, TelegramID: 1, MinMinor: 4 * oneTON})
	if err != nil || one.Count != 1 || one.Items[0].Amount.Minor() != 10*oneTON {
		t.Fatalf("user and amount filter: %+v %v", one, err)
	}

	tx, err := r.api.AdminLedgerTx(r.ctx, walletv1.LedgerTxRequest{Caller: panel, TransactionID: one.Items[0].TransactionID})
	if err != nil || len(tx.Sides) != 2 || tx.Reference == "" {
		t.Fatalf("detail: %+v %v", tx, err)
	}
	if tx.Sides[0].Amount.Minor()+tx.Sides[1].Amount.Minor() != 0 {
		t.Fatalf("sides do not balance: %+v", tx.Sides)
	}
	if _, err := r.api.AdminLedgerTx(r.ctx, walletv1.LedgerTxRequest{Caller: panel, TransactionID: "nope"}); err == nil {
		t.Fatal("an unknown transaction was found")
	}
}

// post writes one movement of minor nanoton from one account to another.
func (r *rig) post(key, reason string, from, to ledger.AccountID, minor int64) {
	r.t.Helper()
	r.seq++
	amt := money.MustPositive(money.AssetTON, minor)
	neg, _ := amt.Neg()
	if _, err := r.st.Post(r.ctx, ledger.Transaction{
		ID: ledger.TxID(fmt.Sprintf("00000000-0000-4000-a000-%012d", r.seq)), IdempotencyKey: key,
		Reason: reason, CreatedAt: r.clock.Now(),
		Entries: []ledger.Entry{{Account: from, Amount: neg}, {Account: to, Amount: amt.Amount()}},
	}); err != nil {
		r.t.Fatal(err)
	}
}
