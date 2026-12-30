package tonwatch

import (
	"context"
	"os"
	"testing"
)

// TestLiveTestnetShape reads a real page from testnet toncenter to check the
// decoder against the real wire format. Opt-in: TONWATCH_LIVE=1.
func TestLiveTestnetShape(t *testing.T) {
	if os.Getenv("TONWATCH_LIVE") != "1" {
		t.Skip("TONWATCH_LIVE is not set")
	}
	a, err := ParseAddress("-1:3333333333333333333333333333333333333333333333333333333333333333")
	if err != nil {
		t.Fatal(err)
	}
	c := &Client{Base: "https://testnet.toncenter.com/api/v3"}
	txs, err := c.Transactions(context.Background(), a, 106834717000000, 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(txs) == 0 || txs[0].Hash == "" || txs[0].LT == 0 || txs[0].Finality != "finalized" {
		t.Fatalf("%+v", txs)
	}
	t.Logf("%d txs, first lt %d finality %s in=%v", len(txs), txs[0].LT, txs[0].Finality, txs[0].In != nil)
}
