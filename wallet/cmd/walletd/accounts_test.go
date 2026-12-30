package main

import (
	"strings"
	"testing"

	"github.com/mrjvadi/wallet/internal/ledger"
	"github.com/mrjvadi/wallet/internal/payapi"
)

// Which system accounts may go negative is a money decision, so it is pinned:
// only the outside world, the issuance account and the treasury (which mints
// top-ups until the TON watcher replaces it). Everything else, system:ads
// included, holds only money that was paid in.
func TestOnlyTheOutsideWorldAndTheTreasuryMayGoNegative(t *testing.T) {
	allowed := map[ledger.AccountID]bool{
		"chain:ton":              true,
		payapi.IssuanceAccount:   true,
		"system:treasury:CREDIT": true,
		"system:treasury:TON":    true,
	}
	seen := map[ledger.AccountID]bool{}
	for _, a := range systemAccounts() {
		seen[a.ID] = true
		if a.AllowNegative && !allowed[a.ID] {
			t.Errorf("%s may go negative; nothing but %v should", a.ID, allowed)
		}
		if strings.HasPrefix(string(a.ID), "system:ads") && a.AllowNegative {
			t.Errorf("%s: ads payouts could be paid with money no advertiser paid in", a.ID)
		}
	}
	for _, id := range []ledger.AccountID{"system:ads:CREDIT", "system:ads:TON"} {
		if !seen[id] {
			t.Errorf("%s is not opened by walletd", id)
		}
	}
}
