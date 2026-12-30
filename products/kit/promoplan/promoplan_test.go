package promoplan

import (
	"context"
	"testing"
	"time"

	linkv1 "github.com/mrjvadi/platform-contracts/link/v1"
)

func ids(bs []linkv1.PlanButton) []int64 {
	out := make([]int64, len(bs))
	for i, b := range bs {
		out[i] = b.ID
	}
	return out
}

func equal(a, b []int64) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func (r *rig) setPlan(rev int64, bs ...linkv1.PlanButton) {
	r.prov.plan.Store(&linkv1.Plan{Rev: rev, ValidUntil: r.now().Add(Validity).UnixMilli(), Buttons: bs})
}

func TestThePlanSchemaIsWhatTheStoreExpects(t *testing.T) {
	AssertSchema(t, tenantPool(t, newDB(t), "cons"))
}

func TestAPulledPlanIsShownAndItsRevisionIsAskedNextTime(t *testing.T) {
	r := newRig(t)
	r.setPlan(5, btn(1, -100, 1), btn(2, -200, 9))
	r.puller.Sync(t.Context())
	if got := ids(r.puller.Active(t.Context(), r.now(), 10)); !equal(got, []int64{2, 1}) {
		t.Fatalf("priority order: %v", got)
	}
	r.advance(time.Minute)
	r.puller.Sync(t.Context())
	if r.prov.lastRev.Load() != 5 {
		t.Fatalf("the second pull carried rev %d", r.prov.lastRev.Load())
	}
	if got := r.puller.Active(t.Context(), r.now(), 10); len(got) != 2 {
		t.Fatalf("an unchanged answer must keep the buttons: %v", got)
	}
}

func TestAnUnchangedAnswerExtendsTheValidity(t *testing.T) {
	r := newRig(t)
	r.setPlan(5, btn(1, -100, 1))
	r.puller.Sync(t.Context())
	r.advance(5 * 24 * time.Hour)
	r.setPlan(5, btn(1, -100, 1)) // same rev, valid until 7 days from now
	r.puller.Sync(t.Context())
	r.advance(5 * 24 * time.Hour) // 10 days after the first pull
	if got := r.puller.Active(t.Context(), r.now(), 10); len(got) != 1 {
		t.Fatalf("the plan expired although it was confirmed 5 days ago: %v", got)
	}
}

func TestADownProviderKeepsItsPlanUntilItExpires(t *testing.T) {
	r := newRig(t)
	r.setPlan(1, btn(1, -100, 1))
	r.puller.Sync(t.Context())
	r.prov.halt()
	r.advance(3 * 24 * time.Hour)
	r.puller.Sync(t.Context())
	if got := r.puller.Active(t.Context(), r.now(), 10); len(got) != 1 {
		t.Fatalf("a provider that is down must not remove ads: %v", got)
	}
	r.advance(5 * 24 * time.Hour) // past 7 days since the last good pull
	if got := r.puller.Active(t.Context(), r.now(), 10); len(got) != 0 {
		t.Fatalf("an expired plan was still used: %v", got)
	}
	r.puller.Sync(t.Context())
	if all, _ := r.plans.All(t.Context()); len(all) != 0 {
		t.Fatalf("an expired plan stayed in the database: %v", all)
	}
}

func TestARestartLoadsThePlanFromTheDatabase(t *testing.T) {
	r := newRig(t)
	r.setPlan(1, btn(1, -100, 1))
	r.puller.Sync(t.Context())
	r.prov.halt()
	fresh := r.newPuller()
	if got := fresh.Active(t.Context(), r.now(), 10); len(got) != 0 {
		t.Fatal("nothing is loaded before Load")
	}
	if err := fresh.Load(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := ids(fresh.Active(t.Context(), r.now(), 10)); !equal(got, []int64{1}) {
		t.Fatalf("after a restart with the provider down: %v", got)
	}
}

func TestUnpairingTakesTheAdsOffAtOnce(t *testing.T) {
	r := newRig(t)
	r.setPlan(1, btn(1, -100, 1))
	r.puller.Sync(t.Context())
	store := r.puller.Watch(r.pairs)
	if err := store.Delete(t.Context(), r.prov.self.Address); err != nil {
		t.Fatal(err)
	}
	if got := r.puller.Active(t.Context(), r.now(), 10); len(got) != 0 {
		t.Fatalf("ads stayed after the pairing was removed: %v", got)
	}
	if all, _ := r.plans.All(t.Context()); len(all) != 0 {
		t.Fatalf("the plan stayed in the database: %v", all)
	}
}

func TestAPairingRemovedElsewhereIsNoticedBySync(t *testing.T) {
	r := newRig(t)
	r.setPlan(1, btn(1, -100, 1))
	r.puller.Sync(t.Context())
	if err := r.pairs.Delete(t.Context(), r.prov.self.Address); err != nil {
		t.Fatal(err)
	}
	r.puller.Sync(t.Context())
	if got := r.puller.Active(t.Context(), r.now(), 10); len(got) != 0 {
		t.Fatalf("%v", got)
	}
}

func TestRunPullsAtStartAndWhenAPairingChanges(t *testing.T) {
	r := newRig(t)
	r.setPlan(1, btn(1, -100, 1))
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { r.puller.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	waitFor(t, "the first pull", func() bool { return len(r.puller.Active(ctx, r.now(), 10)) == 1 })
	if err := r.puller.Watch(r.pairs).Delete(ctx, r.prov.self.Address); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the ads to go", func() bool { return len(r.puller.Active(ctx, r.now(), 10)) == 0 })
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestAnInvalidPlanIsNotStored(t *testing.T) {
	r := newRig(t)
	bad := btn(1, -100, 1)
	bad.URL = "https://evil.example/x"
	r.setPlan(1, bad)
	r.puller.Sync(t.Context())
	if got := r.puller.Active(t.Context(), r.now(), 10); len(got) != 0 {
		t.Fatalf("%v", got)
	}
}

func TestActiveChoosesByScheduleChatAndCap(t *testing.T) {
	r := newRig(t)
	night := btn(3, -300, 5)
	night.Windows = []linkv1.Window{{Days: 0x7f, From: 22 * 60, To: 23 * 60}} // not at 12:30
	over := btn(4, -100, 7)                                                   // same chat as 1, higher priority
	r.setPlan(1, btn(1, -100, 1), btn(2, -200, 2), night, over, btn(5, 0, 0), btn(6, 0, 0))
	r.puller.Sync(t.Context())
	got := ids(r.puller.Active(t.Context(), r.now(), 10))
	if !equal(got, []int64{4, 2, 5, 6}) {
		t.Fatalf("schedule, dedupe by chat (highest priority wins), plain links kept: %v", got)
	}
	if got := ids(r.puller.Active(t.Context(), r.now(), 2)); !equal(got, []int64{4, 2}) {
		t.Fatalf("cap: %v", got)
	}
	if got := r.puller.Active(t.Context(), r.now(), 0); len(got) != 0 {
		t.Fatalf("cap 0: %v", got)
	}
	r.advance(10 * time.Hour) // 22:30 in Tehran: the night window is open
	if got := ids(r.puller.Active(t.Context(), r.now(), 10)); !equal(got, []int64{4, 3, 2, 5, 6}) {
		t.Fatalf("at night: %v", got)
	}
}

func TestPlansOfTwoProvidersAreMergedAndDeduped(t *testing.T) {
	r := newRig(t)
	other := "bbbbbbbbbbbbbbbbbbbbbbbbbb"
	r.puller.mu.Lock()
	r.puller.plans[other] = Stored{Provider: other, Rev: 1, ValidUntil: r.now().Add(time.Hour), Buttons: []linkv1.PlanButton{btn(9, -100, 99), btn(10, -400, 3)}}
	r.puller.plans["a"] = Stored{Provider: "a", Rev: 1, ValidUntil: r.now().Add(time.Hour), Buttons: []linkv1.PlanButton{btn(1, -100, 1)}}
	r.puller.mu.Unlock()
	if got := ids(r.puller.Active(t.Context(), r.now(), 10)); !equal(got, []int64{9, 10}) {
		t.Fatalf("%v", got)
	}
}

func TestTwoTenantsNeverSeeEachOthersPlans(t *testing.T) {
	r := newRig(t)
	other := NewPGStore(tenantPool(t, r.db, "stranger"))
	r.setPlan(1, btn(1, -100, 1))
	r.puller.Sync(t.Context())
	if all, err := other.All(t.Context()); err != nil || len(all) != 0 {
		t.Fatalf("a stranger sees %v %v", all, err)
	}
	if err := other.Retain(t.Context(), nil); err != nil {
		t.Fatal(err)
	}
	if all, _ := r.plans.All(t.Context()); len(all) != 1 {
		t.Fatal("a stranger deleted a plan")
	}
}

func TestAProvidersCapLimitsOnlyItsOwnButtonsAndSurvivesARestart(t *testing.T) {
	r := newRig(t)
	other := "bbbbbbbbbbbbbbbbbbbbbbbbbb"
	r.prov.plan.Store(&linkv1.Plan{Rev: 1, ValidUntil: r.now().Add(Validity).UnixMilli(), MaxButtons: 1,
		Buttons: []linkv1.PlanButton{btn(1, -100, 9), btn(2, -200, 8), btn(3, -300, 7)}})
	r.puller.Sync(t.Context())
	r.puller.mu.Lock()
	r.puller.plans[other] = Stored{Provider: other, Rev: 1, ValidUntil: r.now().Add(time.Hour),
		Buttons: []linkv1.PlanButton{btn(10, -400, 1), btn(11, -500, 0)}}
	r.puller.mu.Unlock()
	if got := ids(r.puller.Active(t.Context(), r.now(), 10)); !equal(got, []int64{1, 10, 11}) {
		t.Fatalf("the cap of 1 keeps the best button of its plan only: %v", got)
	}
	if got := ids(r.puller.Active(t.Context(), r.now(), 2)); !equal(got, []int64{1, 10}) {
		t.Fatalf("the bot's own cap still applies overall: %v", got)
	}
	r.prov.halt()
	fresh := r.newPuller()
	if err := fresh.Load(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := ids(fresh.Active(t.Context(), r.now(), 10)); !equal(got, []int64{1}) {
		t.Fatalf("the cap must survive a restart: %v", got)
	}
}

func TestAPlanStoredBeforeTheCapExistedStillLoads(t *testing.T) {
	b, err := decodeBody([]byte(`[{"id":4,"chat_id":-1,"title":"t","url":"https://t.me/x","style":"","mandatory":false,"priority":0,"windows":[],"starts_at":0,"ends_at":0}]`))
	if err != nil || len(b.Buttons) != 1 || b.MaxButtons != 0 {
		t.Fatal(b, err)
	}
}

func TestAProvidersCapAboveTheBotsOwnIsIgnored(t *testing.T) {
	s := Stored{MaxButtons: 9, Buttons: []linkv1.PlanButton{btn(1, -1, 3), btn(2, -2, 2), btn(3, -3, 1)}}
	if got := ids(s.activeAt(time.Now(), 2)); !equal(got, []int64{1, 2}) {
		t.Fatal(got)
	}
}

func TestTheCapIsReadFromTheSettingAndNeverLeavesItsRange(t *testing.T) {
	for raw, want := range map[string]int{"": 5, "0": 0, "3": 3, "10": 10, "11": 5, "-1": 5, "x": 5} {
		if got := ClampMax(raw); got != want {
			t.Errorf("ClampMax(%q) = %d, want %d", raw, got, want)
		}
	}
	if !ValidMax(0) || !ValidMax(10) || ValidMax(11) || ValidMax(-1) {
		t.Error("ValidMax must accept 0..10 only")
	}
}
