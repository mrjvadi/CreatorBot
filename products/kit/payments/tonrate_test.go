package payments

import (
	"context"
	"testing"
)

func TestTomanDueAskedInTONOnlyWithFreshSharedRate(t *testing.T) {
	due := Due{Amount: 50000, Currency: "IRT"} // one bot, owner price
	m := Method{Kind: KindTON}

	// No rate wired: not offered, never a guessed rate.
	e := &Engine{}
	if _, _, ok := e.asked(context.Background(), m, due); ok {
		t.Fatal("TON offered for a Toman due with no rate source")
	}
	// Stale/absent rate reported by the shared path: not offered.
	e = &Engine{c: Config{TONRate: func(context.Context) (int64, bool) { return 0, false }}}
	if _, _, ok := e.asked(context.Background(), m, due); ok {
		t.Fatal("TON offered with no fresh rate")
	}
	// Fresh rate 250000 Toman/TON: 50000 Toman = 0.2 TON.
	e = &Engine{c: Config{TONRate: func(context.Context) (int64, bool) { return 250000, true }}}
	nano, currency, ok := e.asked(context.Background(), m, due)
	if !ok || currency != "TON" || nano != 200_000_000 {
		t.Fatalf("asked = %d %s %v, want 200000000 TON true", nano, currency, ok)
	}
	// Owner package and RAM prices at the same rate.
	for toman, want := range map[int64]int64{300000: 1_200_000_000, 100000: 400_000_000} {
		nano, _, ok := e.asked(context.Background(), m, Due{Amount: toman, Currency: "IRT"})
		if !ok || nano != want {
			t.Errorf("asked(%d) = %d, want %d", toman, nano, want)
		}
	}
}
