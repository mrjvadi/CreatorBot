package settle

import (
	"testing"
	"time"
)

var policy = Policy{Fee: 1500, Tiers: []Tier{
	{7 * 24 * time.Hour, 10000}, {time.Minute, 1000}, {time.Hour, 2500}, {24 * time.Hour, 5000}, {3 * 24 * time.Hour, 7500},
}}.Normalised()

func TestShareStepsWithStay(t *testing.T) {
	cases := map[time.Duration]int{
		0: 0, 30 * time.Second: 0, time.Minute: 1000, 59 * time.Minute: 1000, time.Hour: 2500,
		23 * time.Hour: 2500, 24 * time.Hour: 5000, 3 * 24 * time.Hour: 7500, 6 * 24 * time.Hour: 7500,
		7 * 24 * time.Hour: 10000, 30 * 24 * time.Hour: 10000,
	}
	for d, want := range cases {
		if got := policy.Share(d); got != want {
			t.Errorf("share(%s) = %d, want %d", d, got, want)
		}
	}
	if policy.MaxStay() != 7*24*time.Hour {
		t.Fatal(policy.MaxStay())
	}
}

// 2000 per member, a half-rate category, a one-day stay: 2000 × 0.5 × 0.5.
func TestEarnedRoundsDownAndOwedNeverClawsBack(t *testing.T) {
	if got := Earned(200000, 5000, 5000); got != 500 {
		t.Fatalf("earned = %d", got)
	}
	if got := Earned(300, 3333, 3333); got != 0 { // 3×0.3333 = 0.99 → 0 → 0
		t.Fatalf("rounding invented money: %d", got)
	}
	if Owed(500, 200) != 300 || Owed(200, 500) != 0 || Owed(0, 0) != 0 {
		t.Fatal("owed")
	}
	fee, net := Split(1000, 1500)
	if fee != 150 || net != 850 {
		t.Fatalf("split: %d %d", fee, net)
	}
	fee, net = Split(7, 1500) // 1.05 → 1
	if fee != 1 || net != 6 {
		t.Fatalf("small split: %d %d", fee, net)
	}
}

// The renter's money over a member's life: paid in steps, summing to the
// full price, never more, however often settlement runs.
func TestIncrementalPayoutSumsToThePriceOnce(t *testing.T) {
	const price, rate = 2000, 10000
	const price100 = price * 100
	paid := int64(0)
	total := int64(0)
	for _, at := range []time.Duration{30 * time.Second, time.Minute, time.Minute, 2 * time.Hour, 2 * time.Hour, 25 * time.Hour, 4 * 24 * time.Hour, 8 * 24 * time.Hour, 40 * 24 * time.Hour} {
		earned := Earned(price100, rate, policy.Share(at))
		owed := Owed(earned, paid)
		paid += owed
		total += owed
	}
	if total != price || paid != price {
		t.Fatalf("paid %d over the member's life, want %d", total, price)
	}
}

func TestViewsAreFlooredOnceOverTheWholeCount(t *testing.T) {
	// 1 minor per 100 views: 99 views earn nothing, 100 earn one, never 99 × 0.01 invented.
	if ViewsEarned(99, 1, 10000) != 0 || ViewsEarned(100, 1, 10000) != 1 || ViewsEarned(250, 1, 10000) != 2 {
		t.Fatal("per-100 floor")
	}
	// Rate applies before the floor: 150 views at 100 per 100, half rate = 75.
	if got := ViewsEarned(150, 100, 5000); got != 75 {
		t.Fatalf("rate: %d", got)
	}
	// The product passes 64 bits; the answer is still exact.
	if got := ViewsEarned(1_000_000, 4_000_000_000_000, 20000); got != 80_000_000_000_000_000 {
		t.Fatalf("large: %d", got)
	}
}

func TestPayingViewsInStepsNeverExceedsTheWholeCountsWorth(t *testing.T) {
	paid := int64(0)
	for n := int64(1); n <= 1000; n += 7 {
		paid += Owed(ViewsEarned(n, 33, 10000), paid)
	}
	if paid > ViewsEarned(1000, 33, 10000) {
		t.Fatalf("paid %d over the whole", paid)
	}
}
