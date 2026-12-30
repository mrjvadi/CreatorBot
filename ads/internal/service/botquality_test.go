package service_test

import (
	"context"
	"testing"
	"time"
)

// One verification system for every source: a bot's pay is multiplied by its
// quality q, exactly as a publisher's is.
func TestBotPayIsMultipliedByQ(t *testing.T) {
	r := setup(t)
	ctx := context.Background()
	seat := r.slots(t, "inst_paid", 1).Slots[0].ChatID
	r.join(t, "inst_paid", seat, 1, true)
	if err := r.store.SetBotQuality(ctx, "inst_paid", 0.5, false); err != nil {
		t.Fatal(err)
	}
	r.now = start.Add(10 * 24 * time.Hour)
	r.member.out = map[[2]int64]bool{{seat, 1}: true}
	if _, err := r.svc.Settle(ctx); err != nil {
		t.Fatal(err)
	}
	gross := price(seat)
	renter := gross / 2
	net := renter - renter*1500/10000
	if got := r.wallet.paidTo("user:7"); got != net {
		t.Fatalf("renter paid %d, want %d (half of the usual share)", got, net)
	}
	if got := r.wallet.paidTo("system:revenue"); got != gross-net {
		t.Fatalf("platform kept %d, want %d", got, gross-net)
	}
}

// A bot whose traffic is a loop (people who join, leave within minutes and
// do the same everywhere) loses pay gradually, then is held and gets no new
// seats; an honest bot keeps q at 1 and keeps being paid.
func TestBotClickerPatternLosesPayGradually(t *testing.T) {
	r := setup(t)
	ctx := context.Background()
	loopSeat := r.slots(t, "inst_paid", 1).Slots[0].ChatID
	honestSeat := r.slots(t, "inst_free", 0).Slots[0].ChatID
	for u := int64(1); u <= 8; u++ {
		r.join(t, "inst_paid", loopSeat, u, true)
		for _, other := range []int64{-901, -902, -903} { // the same quick leave everywhere
			if err := r.store.Credit(ctx, "inst_other", other, u, "granted", r.now); err != nil {
				t.Fatal(err)
			}
			if err := r.store.Observe(ctx, "inst_other", other, u, false, r.now.Add(time.Minute)); err != nil {
				t.Fatal(err)
			}
		}
	}
	r.now = start.Add(2 * time.Minute)
	for u := int64(1); u <= 8; u++ {
		r.join(t, "inst_paid", loopSeat, u, false)
	}
	r.now = start
	for u := int64(101); u <= 107; u++ {
		r.join(t, "inst_free", honestSeat, u, true)
		r.member.out[[2]int64{honestSeat, u}] = true
	}

	var qs []float64
	for range 4 {
		r.now = r.now.Add(24 * time.Hour)
		if err := r.svc.ScoreSources(ctx); err != nil {
			t.Fatal(err)
		}
		q, _, err := r.store.BotQuality(ctx, "inst_paid")
		if err != nil {
			t.Fatal(err)
		}
		qs = append(qs, q)
	}
	for i := 1; i < len(qs); i++ {
		if qs[i] >= qs[i-1] {
			t.Fatalf("q must keep falling: %v", qs)
		}
	}
	if qs[0] < 0.6 || qs[0] >= 1 {
		t.Fatalf("q must fall gradually, not at once: %v", qs)
	}
	if q, blocked, _ := r.store.BotQuality(ctx, "inst_free"); q != 1 || blocked {
		t.Fatalf("an honest bot must keep q = 1, got %v blocked %v", q, blocked)
	}
	if _, blocked, _ := r.store.BotQuality(ctx, "inst_paid"); !blocked {
		t.Fatal("a looping bot should be blocked")
	}

	// No new seats for the blocked bot; the honest one keeps its own.
	if s := r.slots(t, "inst_paid", 2); len(s.Slots) != 0 {
		t.Fatalf("a blocked bot was given seats: %+v", s.Slots)
	}
	if s := r.slots(t, "inst_free", 0); len(s.Slots) != 1 {
		t.Fatalf("an honest bot lost its seat: %+v", s.Slots)
	}

	// Its payout is held; the honest bot is paid.
	r.now = start.Add(8 * 24 * time.Hour)
	rep, err := r.svc.Settle(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Held != 1 || r.wallet.paidTo("user:7") != 0 {
		t.Fatalf("looping bot: %+v paid %d", rep, r.wallet.paidTo("user:7"))
	}
	if r.wallet.paidTo("user:8") == 0 {
		t.Fatal("the honest bot was not paid")
	}
}
