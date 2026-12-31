package store

import (
	"testing"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
)

func TestTrafficStatusOpensOnlyPastBalance(t *testing.T) {
	st := trafficStatus("user:1", 100, 100, nil)
	if st.Open || st.RemainingBytes != 0 {
		t.Fatalf("at balance: %+v", st)
	}
	st = trafficStatus("user:1", 100, 101, []creatorv1.TrafficBotUsage{{Instance: "i1", UsedBytes: 101}})
	if !st.Open || st.OverBytes != 1 {
		t.Fatalf("past balance: %+v", st)
	}
}

func TestGlobalTrafficPriceClosedUntilOwnerSetsIt(t *testing.T) {
	if GlobalTrafficPrice.PriceSet {
		t.Fatal("traffic price must stay unset until the owner sets the one global fixed TON price and unit")
	}
}
