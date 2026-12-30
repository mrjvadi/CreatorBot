package saga_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/mrjvadi/creator/internal/catalog"
	"github.com/mrjvadi/creator/internal/instance"
	"github.com/mrjvadi/creator/internal/purchase"
	"github.com/mrjvadi/creator/internal/saga"
	"github.com/mrjvadi/creator/internal/store"
)

// The console's paths: a free plan, a renewal, and what the provisioner is
// told about the buyer's settings.

func (r *rig) freeOffer(t *testing.T) catalog.Offer {
	t.Helper()
	ctx := context.Background()
	if err := r.store.SavePlan(ctx, catalog.Plan{
		ID: "plan_free", Product: "prod_1", Version: "ver_1", Title: "Free",
		Free: true, Term: catalog.Term{Days: 30}, Renewable: true, CreatedAt: start}); err != nil {
		t.Fatal(err)
	}
	o, err := r.store.Offer(ctx, "plan_free")
	if err != nil {
		t.Fatal(err)
	}
	return o
}

func TestAFreePurchaseNeverTouchesTheWallet(t *testing.T) {
	r := setup(t, saga.Config{})
	if _, err := r.store.WithSettingsKey(make([]byte, 32)); err != nil {
		t.Fatal(err)
	}
	offer := r.freeOffer(t)
	p, err := purchase.New("buy_free", "user_9", offer, r.now)
	if err != nil {
		t.Fatal(err)
	}
	p.Title, p.Username = "My files", "myfilesbot"
	p.Settings = json.RawMessage(`{"bot_token":"123:abc"}`)
	if err := r.store.Begin(context.Background(), p); err != nil {
		t.Fatal(err)
	}
	if !p.Free || p.Kind != purchase.KindNew {
		t.Fatalf("purchase: %+v", p)
	}

	r.sweep(t) // requested -> held, no wallet
	r.sweep(t) // held -> provisioning
	if r.wallet.holds != 0 {
		t.Fatal("a free purchase placed a hold")
	}
	req := r.prov.calls[0].req
	if string(req.Settings) != `{"bot_token":"123:abc"}` || !req.Free || req.PlatformSlots != 1 || req.Product != "echo" || req.Title != "My files" {
		t.Fatalf("provision request: %+v", req)
	}
	r.prov.becomes(instance.ObservedRunning, "")
	r.sweep(t)
	done := r.reload(t, p.ID)
	if done.State != purchase.StateCompleted || r.wallet.captured != 0 {
		t.Fatalf("done: %s captured %d", done.State, r.wallet.captured)
	}
	// The settings came back opened from the store, and the instance knows
	// what it is called and that it is free with its one platform slot.
	if string(done.Settings) != `{"bot_token":"123:abc"}` {
		t.Fatalf("settings: %s", done.Settings)
	}
	owned, err := r.store.InstancesFor(context.Background(), "user_9")
	if err != nil || len(owned) != 1 {
		t.Fatalf("owned: %v %v", owned, err)
	}
	inst := owned[0].Instance
	if inst.Title != "My files" || inst.Username != "myfilesbot" || !inst.Free || inst.PlatformSlots != 1 || inst.AdminURL != "http://10.0.0.1:8081" {
		t.Fatalf("instance: %+v", inst)
	}
	// An operator may take every button off a free bot, and put some back.
	if got, err := r.store.SetPlatformSlots(context.Background(), inst.ID, 0); err != nil || got.PlatformSlots != 0 {
		t.Fatalf("zero: %+v %v", got, err)
	}
	if got, err := r.store.SetPlatformSlots(context.Background(), inst.ID, 3); err != nil || got.PlatformSlots != 3 {
		t.Fatalf("raise: %+v %v", got, err)
	}
}

func TestSettingsAreRefusedWithoutAKeyAndSealedWithOne(t *testing.T) {
	r := setup(t, saga.Config{})
	p, _ := purchase.New("buy_s", "user_1", r.offer, r.now)
	p.Settings = json.RawMessage(`{"bot_token":"secret"}`)
	if err := r.store.Begin(context.Background(), p); err == nil {
		t.Fatal("settings stored without a key")
	}
	if _, err := r.store.WithSettingsKey(make([]byte, 32)); err != nil {
		t.Fatal(err)
	}
	if err := r.store.Begin(context.Background(), p); err != nil {
		t.Fatal(err)
	}
	var raw []byte
	if err := r.store.Pool().QueryRow(context.Background(), `select settings_enc from purchases where id = 'buy_s'`).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	if len(raw) == 0 || string(raw) == `{"bot_token":"secret"}` || contains(raw, "secret") {
		t.Fatalf("settings are not sealed at rest: %q", raw)
	}
	if got := r.reload(t, p.ID); string(got.Settings) != `{"bot_token":"secret"}` {
		t.Fatalf("opened: %s", got.Settings)
	}
}

func contains(b []byte, s string) bool {
	return len(s) > 0 && len(b) >= len(s) && (string(b) == s || indexOf(string(b), s) >= 0)
}

func indexOf(h, n string) int {
	for i := 0; i+len(n) <= len(h); i++ {
		if h[i:i+len(n)] == n {
			return i
		}
	}
	return -1
}

func TestARenewalExtendsTheTermAndChargesOnce(t *testing.T) {
	r := setup(t, saga.Config{})
	ctx := context.Background()
	// Buy first.
	p := r.begin(t, "buy_1", "user_1")
	r.sweep(t)
	r.sweep(t)
	r.prov.becomes(instance.ObservedRunning, "")
	r.sweep(t)
	first := r.reload(t, p.ID)
	sub, _ := r.store.Subscription(ctx, first.Subscription)

	// A newer release lands and the plan moves to it.
	if err := r.store.SaveVersion(ctx, catalog.ProductVersion{ID: "ver_2", Product: "prod_1", Version: "1.1.0", ArtifactRef: "registry/echo@sha256:def", Released: true, CreatedAt: start}); err != nil {
		t.Fatal(err)
	}
	pl := r.offer.Plan
	pl.Version = "ver_2"
	if err := r.store.SavePlan(ctx, pl); err != nil {
		t.Fatal(err)
	}
	offer, _ := r.store.Offer(ctx, "plan_1")

	// Renew, ten days in.
	r.now = r.now.Add(10 * 24 * time.Hour)
	ren, err := purchase.NewRenewal("renew_1", sub, offer, r.now)
	if err != nil {
		t.Fatal(err)
	}
	if ren.Kind != purchase.KindRenewal || ren.Renews != sub.ID || ren.Version != "ver_2" {
		t.Fatalf("renewal: %+v", ren)
	}
	if err := r.store.Begin(ctx, ren); err != nil {
		t.Fatal(err)
	}
	sent := r.prov.sent()
	r.sweep(t) // requested -> held
	r.sweep(t) // held -> completed, straight through settle
	done := r.reload(t, ren.ID)
	if done.State != purchase.StateCompleted || done.Subscription != sub.ID {
		t.Fatalf("renewal: %+v", done)
	}
	if r.wallet.captured != 2 || r.prov.sent() != sent {
		t.Fatalf("captured %d, provisioned %d more", r.wallet.captured, r.prov.sent()-sent)
	}
	after, _ := r.store.Subscription(ctx, sub.ID)
	if after.ExpiresAt.Sub(sub.ExpiresAt) != 30*24*time.Hour || after.Renewals != 1 {
		t.Fatalf("subscription after renewal: %+v", after)
	}
	// R3 (UPGRADE-CHOICE.md): a renewal buys time, not a release. The plan
	// moved to ver_2, and still neither the subscription's release nor the one
	// that runs changed, and nothing was queued to change it.
	if after.Version != "ver_1" {
		t.Fatalf("a renewal moved the subscription's version: %+v", after)
	}
	inst, _, _ := r.store.InstanceFor(ctx, sub.ID)
	if inst.Version != "ver_1" {
		t.Fatalf("a renewal must not change the release the instance runs: %+v", inst)
	}
	var rollouts int
	if err := r.store.Pool().QueryRow(ctx, `select count(*) from rollouts`).Scan(&rollouts); err != nil || rollouts != 0 {
		t.Fatalf("a renewal queued %d rollouts (%v)", rollouts, err)
	}
	var items int
	if err := r.store.Pool().QueryRow(ctx, `select count(*) from rollout_items`).Scan(&items); err != nil || items != 0 {
		t.Fatalf("a renewal queued %d rollout items (%v)", items, err)
	}
	// Sweeping again changes nothing.
	r.sweep(t)
	if r.wallet.captured != 2 {
		t.Fatal("captured again")
	}

	// A renewal for a cancelled subscription gives the money back.
	cancelled, _ := after.Cancel(r.now)
	if err := r.store.SaveSubscription(ctx, cancelled); err != nil {
		t.Fatal(err)
	}
	ren2 := ren
	ren2.ID = "renew_2"
	ren2.State = purchase.StateRequested
	if err := r.store.Begin(ctx, ren2); err != nil {
		t.Fatal(err)
	}
	r.sweep(t)
	r.sweep(t)
	if got := r.reload(t, "renew_2"); got.State != purchase.StateFailed || r.wallet.released != 1 {
		t.Fatalf("renewal of a cancelled subscription: %s released=%d", got.State, r.wallet.released)
	}
}

func TestTopupsAreRecordedAndDecided(t *testing.T) {
	r := setup(t, saga.Config{})
	ctx := context.Background()
	tp, err := r.store.RequestTopup(ctx, "user_1", ton(1_000_000_000), "card", "ref-1")
	if err != nil {
		t.Fatal(err)
	}
	if tp.State != store.TopupPending || tp.TransferKey() == "" {
		t.Fatalf("topup: %+v", tp)
	}
	if _, err := r.store.RequestTopup(ctx, "", ton(1), "card", ""); err == nil {
		t.Fatal("topup without a user")
	}
	mine, _ := r.store.TopupsFor(ctx, "user_1", 10)
	pending, _, _ := r.store.Topups(ctx, store.TopupFilter{PendingOnly: true}, 10, 0)
	if len(mine) != 1 || len(pending) != 1 {
		t.Fatalf("lists: %d %d", len(mine), len(pending))
	}
	if _, err := r.store.ClaimTopup(ctx, tp.ID, "system:treasury"); err != nil {
		t.Fatal(err)
	}
	ok, err := r.store.DecideTopup(ctx, tp.ID, true, "admin:1", "seen")
	if err != nil || ok.State != store.TopupApproved || ok.DecidedBy != "admin:1" || ok.DecidedAt.IsZero() {
		t.Fatalf("approve: %+v %v", ok, err)
	}
	if _, err := r.store.DecideTopup(ctx, tp.ID, false, "admin:1", ""); err == nil {
		t.Fatal("decided twice")
	}
	if pending, _, _ := r.store.Topups(ctx, store.TopupFilter{PendingOnly: true}, 10, 0); len(pending) != 0 {
		t.Fatal("still pending")
	}
	c, err := r.store.Counts(ctx)
	if err != nil || c.PendingTopups != 0 || c.Servers != 1 {
		t.Fatalf("counts: %+v %v", c, err)
	}
	offers, err := r.store.Offers(ctx)
	if err != nil || len(offers) != 1 || offers[0].Plan.ID != "plan_1" {
		t.Fatalf("offers: %+v %v", offers, err)
	}
}
