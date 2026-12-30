package walletapi

import (
	"testing"

	walletv1 "github.com/mrjvadi/platform-contracts/wallet/v1"
	"github.com/mrjvadi/wallet/internal/money"
)

// A withdrawal fee must land in the account the balance subject reads for
// party system:revenue. It used to land in a bare "system:revenue" that no
// balance request could see (found by the devstack bot e2e).
func TestWithdrawalFeeLandsWhereRevenueIsRead(t *testing.T) {
	got := New(nil, nil, nil, nil, nil).revenue
	want := AccountFor(walletv1.Party{Kind: walletv1.PartySystem, ID: "revenue"}, money.AssetTON)
	if got != want || got != "system:revenue:TON" {
		t.Fatalf("fee account %q, revenue is read at %q", got, want)
	}
}
