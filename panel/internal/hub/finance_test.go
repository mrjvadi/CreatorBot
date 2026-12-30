package hub

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
	walletv1 "github.com/mrjvadi/platform-contracts/wallet/v1"

	"github.com/mrjvadi/platform-sdk-go/botkit/fa"
)

type financeFake struct {
	*walletFake
	asked    []walletv1.LedgerRequest
	overview []walletv1.FinanceOverviewRequest
}

func (f *financeFake) FinanceOverview(_ context.Context, req walletv1.FinanceOverviewRequest) (walletv1.FinanceOverview, error) {
	f.overview = append(f.overview, req)
	return walletv1.FinanceOverview{UserBalances: ton(5)}, nil
}

// Ledger serves two pages of one row.
func (f *financeFake) Ledger(_ context.Context, req walletv1.LedgerRequest) (walletv1.LedgerReply, error) {
	f.asked = append(f.asked, req)
	row := walletv1.LedgerRow{TransactionID: "a", Reason: "=cmd", At: time.Date(2026, 3, 21, 0, 0, 0, 0, fa.Tehran), Amount: ton(1_500_000_000), From: []string{"user:1:TON"}, To: []string{"system:revenue:TON"}}
	if req.Before != 0 {
		row.TransactionID = "b"
		return walletv1.LedgerReply{Items: []walletv1.LedgerRow{row}}, nil
	}
	return walletv1.LedgerReply{Items: []walletv1.LedgerRow{row}, NextBefore: 7}, nil
}

func (f *financeFake) LedgerTx(_ context.Context, id string) (walletv1.LedgerTx, error) {
	return walletv1.LedgerTx{TransactionID: id}, nil
}

func (f *financeFake) Refund(context.Context, walletv1.RefundRequest) (walletv1.RefundReply, error) {
	return walletv1.RefundReply{}, nil
}
func (f *financeFake) Reconciliations(_ context.Context, _, _ int) (creatorv1.ReconciliationList, error) {
	return creatorv1.ReconciliationList{Items: []creatorv1.Reconcile{{Status: "ok"}}, Total: 1, Watching: true}, nil
}

func financeHarness(t *testing.T) (*harness, *financeFake) {
	h, wf := wdHarness(t)
	f := &financeFake{walletFake: wf}
	h.h.cfg.Console = f
	return h, f
}

var financeRoutes = []string{
	"/api/admin/finance/overview", "/api/admin/finance/ledger", "/api/admin/finance/ledger.csv",
	"/api/admin/finance/ledger/a", "/api/admin/finance/reconciliations",
}

func TestFinanceRoutesAreOperatorOnly(t *testing.T) {
	h, f := financeHarness(t)
	customer := h.login(100)
	for _, p := range financeRoutes {
		expect(t, h.do("GET", p, customer, origin, ""), http.StatusForbidden)
		expect(t, h.do("GET", p, nil, origin, ""), http.StatusUnauthorized)
	}
	if len(f.asked)+len(f.overview) != 0 {
		t.Fatal("a refused caller reached the wallet")
	}
	a := h.login(900)
	for _, p := range financeRoutes {
		expect(t, h.do("GET", p, a, nil, ""), http.StatusOK)
	}
}

func TestFinancePeriodsAreTehranDays(t *testing.T) {
	h, f := financeHarness(t)
	a := h.login(900)
	// The harness clock is 2026-09-21 12:00 UTC.
	expect(t, h.do("GET", "/api/admin/finance/overview?period=7d", a, nil, ""), http.StatusOK)
	want := time.Date(2026, 9, 15, 0, 0, 0, 0, fa.Tehran)
	if got := f.overview[0]; !got.From.Equal(want) || !got.To.IsZero() {
		t.Fatalf("7d: %v to %v", got.From, got.To)
	}
	for _, bad := range []string{"period=year", "period=custom&from=yesterday", "period=custom&from=2026-02-01T00:00:00Z&to=2026-01-01T00:00:00Z"} {
		expect(t, h.do("GET", "/api/admin/finance/overview?"+bad, a, nil, ""), http.StatusBadRequest)
	}
}

func TestLedgerFiltersReachTheWallet(t *testing.T) {
	h, f := financeHarness(t)
	a := h.login(900)
	expect(t, h.do("GET", "/api/admin/finance/ledger?user=42&min=1.5&max=2&reason=p2p&before=9&limit=20", a, nil, ""), http.StatusOK)
	got := f.asked[0]
	if got.TelegramID != 42 || got.MinMinor != 1_500_000_000 || got.MaxMinor != 2_000_000_000 || got.Reason != "p2p" || got.Before != 9 || got.Limit != 20 {
		t.Fatalf("%+v", got)
	}
	for _, bad := range []string{"user=x", "user=-1", "min=abc", "min=-1", "min=3&max=2", "before=0"} {
		expect(t, h.do("GET", "/api/admin/finance/ledger?"+bad, a, nil, ""), http.StatusBadRequest)
	}
}

func TestLedgerCSVReadsEveryPage(t *testing.T) {
	h, _ := financeHarness(t)
	w := h.do("GET", "/api/admin/finance/ledger.csv", h.login(900), nil, "")
	expect(t, w, http.StatusOK)
	lines := strings.Split(strings.TrimSpace(w.Body.String()), "\n")
	if len(lines) != 3 || !strings.Contains(lines[1], "1405/01/01 00:00:00") || !strings.Contains(lines[1], ",'=cmd,1.5,user:1:TON,") || !strings.Contains(lines[2], ",b,") {
		t.Fatalf("csv:\n%s", w.Body.String())
	}
	if !strings.Contains(w.Header().Get("Content-Disposition"), "ledger-2026-09-21.csv") {
		t.Fatal(w.Header().Get("Content-Disposition"))
	}
}

func TestTonText(t *testing.T) {
	for minor, want := range map[int64]string{0: "0", 1: "0.000000001", -1_500_000_000: "-1.5", 10_000_000_000: "10"} {
		if got := tonText(minor); got != want {
			t.Errorf("%d: %s, want %s", minor, got, want)
		}
	}
}
