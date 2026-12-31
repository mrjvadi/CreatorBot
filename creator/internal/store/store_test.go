package store_test

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	moneyv1 "github.com/mrjvadi/platform-contracts/money/v1"

	"github.com/mrjvadi/creator/internal/catalog"
	"github.com/mrjvadi/creator/internal/instance"
	"github.com/mrjvadi/creator/internal/placement"
	"github.com/mrjvadi/creator/internal/purchase"
	"github.com/mrjvadi/creator/internal/store"
	"github.com/mrjvadi/creator/internal/subscription"
)

// These tests run against a real Postgres, because half of what is being
// tested lives in the schema: the partial unique index that stops a second
// in-flight purchase, the trigger that refuses to reprice a published plan, the
// check constraints that tie a state to the facts it implies. A fake would pass
// every one of them and prove nothing.
//
//	CREATOR_TEST_DSN='postgres://.../creator_test' go test ./internal/store/
func open(t *testing.T) *store.Store {
	t.Helper()
	dsn := os.Getenv("CREATOR_TEST_DSN")
	if dsn == "" {
		t.Skip("CREATOR_TEST_DSN is not set")
	}
	exclusive(t, dsn)

	pool, err := pgxpool.New(context.Background(), dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	_, err = pool.Exec(context.Background(),
		`truncate traffic_reports, traffic_usage, traffic_ledger, traffic_accounts, instances, subscriptions, purchases, plans, product_versions, products, servers, topups cascade`)
	if err != nil {
		t.Fatalf("reset: %v", err)
	}
	t.Cleanup(pool.Close)
	return store.FromPool(pool)
}

// exclusive takes a database-wide advisory lock for the duration of one test.
//
// Every test that touches this database starts by truncating the whole schema,
// so two running at once destroy each other's fixtures. `go test ./...` runs
// packages in parallel by default and the saga tests use the same database, so
// without this, running the suite the obvious way fails in ways that look like
// real bugs and are not.
//
// The lock is held on its own connection — a pool hands out a different
// connection each call, and a session-level lock taken on one of those would be
// released the moment that connection went back — and dropped when it closes.
//
// The saga tests carry a copy of this, because an external test package cannot
// be imported from another one. Both must name the same lock.
func exclusive(t *testing.T, dsn string) {
	t.Helper()
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect for lock: %v", err)
	}
	if _, err := conn.Exec(ctx, `select pg_advisory_lock(hashtext('creator-tests'))`); err != nil {
		_ = conn.Close(ctx)
		t.Fatalf("lock: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close(ctx) })
}

var at = time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)

func ton(minor int64) moneyv1.Positive {
	return moneyv1.MustPositive(moneyv1.AssetTON, minor)
}

// seed puts a sellable offer in the catalog and returns it.
func seed(t *testing.T, s *store.Store) catalog.Offer {
	t.Helper()
	ctx := context.Background()

	product := catalog.Product{ID: "prod_1", Slug: "echo", Title: "Echo Bot", CreatedAt: at}
	if err := s.SaveProduct(ctx, product); err != nil {
		t.Fatalf("save product: %v", err)
	}
	version := catalog.ProductVersion{
		ID: "ver_1", Product: "prod_1", Version: "1.0.0",
		ArtifactRef: "registry/echo@sha256:abc", Released: true, CreatedAt: at,
	}
	if err := s.SaveVersion(ctx, version); err != nil {
		t.Fatalf("save version: %v", err)
	}
	plan := catalog.Plan{
		ID: "plan_1", Product: "prod_1", Version: "ver_1", Title: "Pro monthly",
		Price: ton(2_500_000_000), Term: catalog.Term{Days: 30},
		Renewable: true, GracePeriodDays: 3, CreatedAt: at,
	}
	if err := s.SavePlan(ctx, plan); err != nil {
		t.Fatalf("save plan: %v", err)
	}
	if err := s.SaveServer(ctx, placement.Server{
		ID: "srv_1", Region: "eu", Capacity: 10, MemoryFreeMB: 4096, LastSeen: at,
	}); err != nil {
		t.Fatalf("save server: %v", err)
	}

	offer, err := s.Offer(ctx, "plan_1")
	if err != nil {
		t.Fatalf("offer: %v", err)
	}
	return offer
}

// ── the catalog ────────────────────────────────────────────────────────────

func TestAnOfferComesBackWholeAndSellable(t *testing.T) {
	s := open(t)
	offer := seed(t, s)

	if err := offer.Sellable(); err != nil {
		t.Fatalf("the seeded offer should be sellable: %v", err)
	}
	if offer.Plan.Price.Minor() != 2_500_000_000 {
		t.Errorf("price came back as %d", offer.Plan.Price.Minor())
	}
	if offer.Plan.Price.Asset() != moneyv1.AssetTON {
		t.Errorf("asset came back as %q", offer.Plan.Price.Asset())
	}
	if offer.Product.Title != "Echo Bot" || offer.Version.ArtifactRef == "" {
		t.Errorf("offer did not come back whole: %+v", offer)
	}
}

func TestAPriceStoredWithoutItsAssetCannotHappen(t *testing.T) {
	// The two columns are always read together, so a bigint can never be
	// interpreted as the wrong currency. Prove the pairing survives a round
	// trip rather than trusting that it does.
	s := open(t)
	ctx := context.Background()
	seed(t, s)

	if _, err := s.Pool().Exec(ctx, `update plans set price_asset = '' where id = 'plan_1'`); err == nil {
		t.Fatal("the schema must refuse a price with no asset")
	}
}

func TestAPublishedPriceCannotBeEdited(t *testing.T) {
	// A subscription already sold has to keep saying what it was sold at.
	// Repricing is archiving this plan and publishing another one.
	s := open(t)
	ctx := context.Background()
	offer := seed(t, s)

	repriced := offer.Plan
	repriced.Price = ton(9_900_000_000)
	err := s.SavePlan(ctx, repriced)
	if err == nil {
		t.Fatal("the database must refuse to reprice a published plan")
	}
	if !strings.Contains(err.Error(), "immutable") {
		t.Fatalf("the refusal should say why: %v", err)
	}

	// The stored price is untouched.
	got, err := s.Plan(ctx, "plan_1")
	if err != nil {
		t.Fatal(err)
	}
	if got.Price.Minor() != 2_500_000_000 {
		t.Fatalf("the price moved to %d", got.Price.Minor())
	}
}

func TestAPlanCannotSellAnotherProductsVersion(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	seed(t, s)

	if err := s.SaveProduct(ctx, catalog.Product{
		ID: "prod_2", Slug: "other", Title: "Other", CreatedAt: at}); err != nil {
		t.Fatal(err)
	}
	err := s.SavePlan(ctx, catalog.Plan{
		ID: "plan_x", Product: "prod_2", Version: "ver_1", Title: "wrong",
		Price: ton(1_000_000_000), Term: catalog.Term{Days: 30}, CreatedAt: at,
	})
	if err == nil {
		t.Fatal("a plan selling another product's version must be refused")
	}
}

// ── one purchase at a time ─────────────────────────────────────────────────

func newPurchase(t *testing.T, offer catalog.Offer, id purchase.ID, user subscription.UserID) purchase.Purchase {
	t.Helper()
	p, err := purchase.New(id, user, offer, at)
	if err != nil {
		t.Fatalf("new purchase: %v", err)
	}
	return p
}

func TestASecondPurchaseOfTheSamePlanIsRefused(t *testing.T) {
	// A double-tap, or a second tab, must not open a second hold against the
	// same balance.
	s := open(t)
	ctx := context.Background()
	offer := seed(t, s)

	if err := s.Begin(ctx, newPurchase(t, offer, "buy_1", "user_1")); err != nil {
		t.Fatalf("first purchase: %v", err)
	}
	err := s.Begin(ctx, newPurchase(t, offer, "buy_2", "user_1"))
	if !errors.Is(err, store.ErrConflict) {
		t.Fatalf("the second purchase must conflict, got %v", err)
	}

	// And the caller can say what the buyer already has going, rather than
	// only refusing.
	live, ok, err := s.InFlightFor(ctx, "user_1", "plan_1")
	if err != nil || !ok {
		t.Fatalf("the live purchase should be findable: %v %v", ok, err)
	}
	if live.ID != "buy_1" {
		t.Fatalf("found %q", live.ID)
	}
}

func TestADifferentBuyerIsNotBlocked(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	offer := seed(t, s)

	if err := s.Begin(ctx, newPurchase(t, offer, "buy_1", "user_1")); err != nil {
		t.Fatal(err)
	}
	if err := s.Begin(ctx, newPurchase(t, offer, "buy_2", "user_2")); err != nil {
		t.Fatalf("another buyer must not be blocked: %v", err)
	}
}

func TestAFinishedPurchaseFreesThePlanForAnother(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	offer := seed(t, s)

	p := newPurchase(t, offer, "buy_1", "user_1")
	if err := s.Begin(ctx, p); err != nil {
		t.Fatal(err)
	}
	refused, err := p.Refused("no funds", at)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Advance(ctx, purchase.StateRequested, refused); err != nil {
		t.Fatalf("refusing: %v", err)
	}
	if err := s.Begin(ctx, newPurchase(t, offer, "buy_2", "user_1")); err != nil {
		t.Fatalf("after the first ended, a retry must be allowed: %v", err)
	}
}

// ── the guard that stops two runners settling one purchase ─────────────────

func TestOnlyOneRunnerCanAdvanceAPurchase(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	offer := seed(t, s)

	p := newPurchase(t, offer, "buy_1", "user_1")
	if err := s.Begin(ctx, p); err != nil {
		t.Fatal(err)
	}

	// Two runners both read the purchase in 'requested' and both place the
	// hold — the wallet replays the second, since the key is derived. Both
	// then try to record it.
	first, _ := p.Held(at)
	second, _ := p.Held(at)

	if _, err := s.Advance(ctx, purchase.StateRequested, first); err != nil {
		t.Fatalf("the first runner should win: %v", err)
	}
	_, err := s.Advance(ctx, purchase.StateRequested, second)
	if !errors.Is(err, store.ErrStateMoved) {
		t.Fatalf("the second runner must be told it lost, got %v", err)
	}
}

func TestAdvanceRefusesToCompleteAPurchase(t *testing.T) {
	// Completion is not a plain state change: it carries a subscription and an
	// instance. Letting it through here would write a completed purchase with
	// neither — the exact state the schema exists to forbid.
	s := open(t)
	ctx := context.Background()
	offer := seed(t, s)

	p := newPurchase(t, offer, "buy_1", "user_1")
	if err := s.Begin(ctx, p); err != nil {
		t.Fatal(err)
	}
	held, _ := p.Held(at)
	prov, _ := held.Provisioning(held.InstanceID(), "srv_1", at)
	done, _ := prov.Completed("sub_1", at)

	if _, err := s.Advance(ctx, purchase.StateProvisioning, done); err == nil {
		t.Fatal("Advance must refuse a completion")
	}
}

func TestProvisioningPinsTheServerItWasPlacedOn(t *testing.T) {
	// A resumed saga must re-send the identical provision request. If the
	// server were not stored, placement would run again and could answer with
	// a different machine.
	s := open(t)
	ctx := context.Background()
	offer := seed(t, s)

	p := newPurchase(t, offer, "buy_1", "user_1")
	if err := s.Begin(ctx, p); err != nil {
		t.Fatal(err)
	}
	held, _ := p.Held(at)
	if _, err := s.Advance(ctx, purchase.StateRequested, held); err != nil {
		t.Fatal(err)
	}
	prov, _ := held.Provisioning(held.InstanceID(), "srv_1", at)
	if _, err := s.Advance(ctx, purchase.StateHeld, prov); err != nil {
		t.Fatal(err)
	}

	back, err := s.Purchase(ctx, "buy_1")
	if err != nil {
		t.Fatal(err)
	}
	if back.Server != "srv_1" {
		t.Fatalf("the placement was not pinned: server = %q", back.Server)
	}
	if back.Instance != "inst:buy_1" {
		t.Fatalf("the instance id was not pinned: %q", back.Instance)
	}
	// And the id a resumed runner would mint is the same one.
	if back.InstanceID() != "inst:buy_1" {
		t.Fatalf("a resumed runner would mint %q instead", back.InstanceID())
	}
}

func TestAPurchaseCannotEnterProvisioningWithoutAServer(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	offer := seed(t, s)

	p := newPurchase(t, offer, "buy_1", "user_1")
	if err := s.Begin(ctx, p); err != nil {
		t.Fatal(err)
	}
	held, _ := p.Held(at)
	if _, err := s.Advance(ctx, purchase.StateRequested, held); err != nil {
		t.Fatal(err)
	}

	// Go refuses it.
	if _, err := held.Provisioning("inst_1", "", at); err == nil {
		t.Fatal("the domain must refuse provisioning with no server")
	}

	// And so does the database, for a write that never came through the domain.
	_, err := s.Pool().Exec(ctx,
		`update purchases set state = 'provisioning', instance_id = 'i' where id = 'buy_1'`)
	if err == nil {
		t.Fatal("the schema must refuse a provisioning purchase with no server")
	}
}

// ── completion is one transaction ──────────────────────────────────────────

func complete(t *testing.T, s *store.Store, offer catalog.Offer, id purchase.ID, user subscription.UserID) (
	purchase.Purchase, subscription.Subscription, instance.Instance,
) {
	t.Helper()
	ctx := context.Background()

	p := newPurchase(t, offer, id, user)
	if err := s.Begin(ctx, p); err != nil {
		t.Fatal(err)
	}
	held, _ := p.Held(at)
	if _, err := s.Advance(ctx, purchase.StateRequested, held); err != nil {
		t.Fatal(err)
	}
	prov, _ := held.Provisioning(held.InstanceID(), "srv_1", at)
	stored, err := s.Advance(ctx, purchase.StateHeld, prov)
	if err != nil {
		t.Fatal(err)
	}

	sub, err := subscription.Start(subscription.ID("sub:"+id), user, offer.Plan, offer.Version.ID, at)
	if err != nil {
		t.Fatal(err)
	}
	inst, err := instance.New(instance.ID(stored.Instance), sub.ID, offer.Product.ID, offer.Version.ID, at)
	if err != nil {
		t.Fatal(err)
	}
	inst, err = inst.PlaceOn(instance.ServerID(stored.Server), at)
	if err != nil {
		t.Fatal(err)
	}
	done, err := stored.Completed(sub.ID, at)
	if err != nil {
		t.Fatal(err)
	}
	return done, sub, inst
}

func TestCompletionLandsTogether(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	offer := seed(t, s)

	done, sub, inst := complete(t, s, offer, "buy_1", "user_1")
	out, err := s.Complete(ctx, done, sub, inst)
	if err != nil {
		t.Fatalf("complete: %v", err)
	}
	if out.State != purchase.StateCompleted || out.Subscription != sub.ID {
		t.Fatalf("purchase came back as %+v", out)
	}

	gotSub, err := s.Subscription(ctx, sub.ID)
	if err != nil {
		t.Fatalf("the subscription must exist: %v", err)
	}
	if gotSub.ExpiresAt.Sub(gotSub.StartedAt) != 30*24*time.Hour {
		t.Errorf("term came back as %v", gotSub.ExpiresAt.Sub(gotSub.StartedAt))
	}
	gotInst, found, err := s.InstanceFor(ctx, sub.ID)
	if err != nil || !found {
		t.Fatalf("the instance must exist: %v %v", found, err)
	}
	if gotInst.Server != "srv_1" {
		t.Errorf("instance is on %q", gotInst.Server)
	}
}

func TestCompletingTwiceChangesNothing(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	offer := seed(t, s)

	done, sub, inst := complete(t, s, offer, "buy_1", "user_1")
	if _, err := s.Complete(ctx, done, sub, inst); err != nil {
		t.Fatal(err)
	}
	_, err := s.Complete(ctx, done, sub, inst)
	if err == nil {
		t.Fatal("completing twice must be refused")
	}

	// Crucially, the second attempt left no second subscription behind.
	var subs int
	if err := s.Pool().QueryRow(ctx, `select count(*) from subscriptions`).Scan(&subs); err != nil {
		t.Fatal(err)
	}
	if subs != 1 {
		t.Fatalf("the failed attempt wrote %d subscriptions", subs)
	}
}

func TestAFailedCompletionWritesNothingAtAll(t *testing.T) {
	// This is the reason completion is a transaction. If the instance cannot
	// be written — here, because it names a server that does not exist — the
	// subscription must not survive either. A subscription with no purchase
	// pointing at it is revenue nobody can explain.
	s := open(t)
	ctx := context.Background()
	offer := seed(t, s)

	done, sub, inst := complete(t, s, offer, "buy_1", "user_1")
	inst.Server = "srv_nonexistent"
	done.Server = "srv_nonexistent"

	if _, err := s.Complete(ctx, done, sub, inst); err == nil {
		t.Fatal("an instance on a server that does not exist must be refused")
	}

	var subs, insts int
	if err := s.Pool().QueryRow(ctx, `select count(*) from subscriptions`).Scan(&subs); err != nil {
		t.Fatal(err)
	}
	if err := s.Pool().QueryRow(ctx, `select count(*) from instances`).Scan(&insts); err != nil {
		t.Fatal(err)
	}
	if subs != 0 || insts != 0 {
		t.Fatalf("the rolled-back completion left %d subscriptions and %d instances", subs, insts)
	}
	back, err := s.Purchase(ctx, "buy_1")
	if err != nil {
		t.Fatal(err)
	}
	if back.State != purchase.StateProvisioning {
		t.Fatalf("the purchase moved to %s despite the failure", back.State)
	}
}

func TestCompletionRefusesArgumentsThatDisagree(t *testing.T) {
	// Three objects that disagree about which purchase they belong to would
	// otherwise be written down and believed.
	s := open(t)
	ctx := context.Background()
	offer := seed(t, s)

	done, sub, inst := complete(t, s, offer, "buy_1", "user_1")

	cases := map[string]func(){
		"an instance serving a different subscription": func() { inst.Subscription = "sub_other" },
		"a different instance than was provisioned":    func() { inst.ID = "inst_other" },
		"a subscription for a different user":          func() { sub.User = "user_2" },
		"a subscription for a different plan":          func() { sub.Plan = "plan_other" },
		"a subscription on a different version":        func() { sub.Version = "ver_other" },
	}
	for name, corrupt := range cases {
		t.Run(name, func(t *testing.T) {
			d, sb, in := done, sub, inst
			defer func() { done, sub, inst = d, sb, in }()
			corrupt()
			if _, err := s.Complete(ctx, done, sub, inst); err == nil {
				t.Fatalf("%s must be refused", name)
			}
			done, sub, inst = d, sb, in
		})
	}
}

func TestOneLiveInstancePerSubscription(t *testing.T) {
	// Two would mean two containers billed as one.
	s := open(t)
	ctx := context.Background()
	offer := seed(t, s)

	done, sub, inst := complete(t, s, offer, "buy_1", "user_1")
	if _, err := s.Complete(ctx, done, sub, inst); err != nil {
		t.Fatal(err)
	}
	_, err := s.Pool().Exec(ctx, `
		insert into instances (id, subscription_id, product_id, version_id, server_id, desired, observed)
		values ('inst_second', $1, 'prod_1', 'ver_1', 'srv_1', 'running', 'unknown')`, string(sub.ID))
	if err == nil {
		t.Fatal("a second live instance for one subscription must be refused")
	}
}

// ── resuming ───────────────────────────────────────────────────────────────

func TestUnfinishedFindsWhatARestartMustPickUp(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	offer := seed(t, s)

	// One finished, one still held.
	done, sub, inst := complete(t, s, offer, "buy_done", "user_1")
	if _, err := s.Complete(ctx, done, sub, inst); err != nil {
		t.Fatal(err)
	}
	p := newPurchase(t, offer, "buy_open", "user_2")
	if err := s.Begin(ctx, p); err != nil {
		t.Fatal(err)
	}
	held, _ := p.Held(at)
	if _, err := s.Advance(ctx, purchase.StateRequested, held); err != nil {
		t.Fatal(err)
	}

	open, err := s.Unfinished(ctx, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(open) != 1 || open[0].ID != "buy_open" {
		t.Fatalf("unfinished returned %+v", open)
	}
	if open[0].Next() != purchase.ActionProvision {
		t.Fatalf("a held purchase should next be provisioned, got %q", open[0].Next())
	}
}

func TestStuckFindsMoneyHeldAndNotSettled(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	offer := seed(t, s)

	p := newPurchase(t, offer, "buy_1", "user_1")
	if err := s.Begin(ctx, p); err != nil {
		t.Fatal(err)
	}
	held, _ := p.Held(at)
	if _, err := s.Advance(ctx, purchase.StateRequested, held); err != nil {
		t.Fatal(err)
	}

	// Nothing is stuck yet.
	stuck, err := s.Stuck(ctx, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if len(stuck) != 0 {
		t.Fatalf("nothing should be stuck yet, got %d", len(stuck))
	}

	// updated_at cannot be forged: the trigger rewrites it on every update, so
	// even a direct SQL statement cannot make a purchase look older than it is.
	// That is what makes "stuck for two hours" mean something.
	if _, err := s.Pool().Exec(ctx,
		`update purchases set updated_at = now() - interval '2 hours' where id = 'buy_1'`); err != nil {
		t.Fatal(err)
	}
	stuck, err = s.Stuck(ctx, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if len(stuck) != 0 {
		t.Fatal("updated_at must not be movable by an ordinary update")
	}

	// So age it the only way there is: by turning that guard off for a moment.
	if _, err := s.Pool().Exec(ctx, `alter table purchases disable trigger purchases_touch_updated_at`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Pool().Exec(ctx,
		`update purchases set updated_at = now() - interval '2 hours' where id = 'buy_1'`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Pool().Exec(ctx, `alter table purchases enable trigger purchases_touch_updated_at`); err != nil {
		t.Fatal(err)
	}
	stuck, err = s.Stuck(ctx, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if len(stuck) != 1 || stuck[0].ID != "buy_1" {
		t.Fatalf("stuck returned %+v", stuck)
	}
	if stuck[0].Price.Minor() != 2_500_000_000 {
		t.Errorf("a stuck purchase must report what is held: %d", stuck[0].Price.Minor())
	}
}

// ── reports ────────────────────────────────────────────────────────────────

func TestAStaleReportIsDropped(t *testing.T) {
	// Reports travel over a network and arrive out of order. A delayed
	// "provisioning" landing after "running" would make a healthy instance
	// look stuck, and a reconciler would act on it.
	s := open(t)
	ctx := context.Background()
	offer := seed(t, s)

	done, sub, inst := complete(t, s, offer, "buy_1", "user_1")
	if _, err := s.Complete(ctx, done, sub, inst); err != nil {
		t.Fatal(err)
	}

	later := at.Add(time.Minute)
	if _, applied, err := s.Report(ctx, inst.ID, instance.ObservedRunning, "", later); err != nil || !applied {
		t.Fatalf("the newer report should apply: %v %v", applied, err)
	}
	got, applied, err := s.Report(ctx, inst.ID, instance.ObservedProvisioning, "", at)
	if err != nil {
		t.Fatal(err)
	}
	if applied {
		t.Fatal("a report older than the stored one must be dropped")
	}
	_ = got

	back, err := s.Instance(ctx, inst.ID)
	if err != nil {
		t.Fatal(err)
	}
	if back.Observed != instance.ObservedRunning {
		t.Fatalf("the stale report overwrote the newer one: %s", back.Observed)
	}
}

func TestUnknownIsNotSomethingThatCanBeObserved(t *testing.T) {
	// The schema ties observed='unknown' to observed_at is null. "I have heard
	// nothing" is the absence of a report, not a report.
	s := open(t)
	ctx := context.Background()
	offer := seed(t, s)

	done, sub, inst := complete(t, s, offer, "buy_1", "user_1")
	if _, err := s.Complete(ctx, done, sub, inst); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Report(ctx, inst.ID, instance.ObservedUnknown, "", at); err == nil {
		t.Fatal("reporting 'unknown' must be refused")
	}
	if _, _, err := s.Report(ctx, inst.ID, instance.ObservedRunning, "", time.Time{}); err == nil {
		t.Fatal("a report with no time must be refused")
	}
}

func TestSilenceCountsAsUnhealthy(t *testing.T) {
	// An instance nobody has heard from is not a running instance, and
	// treating it as one is how a dead container keeps being billed.
	s := open(t)
	ctx := context.Background()
	offer := seed(t, s)

	done, sub, inst := complete(t, s, offer, "buy_1", "user_1")
	if _, err := s.Complete(ctx, done, sub, inst); err != nil {
		t.Fatal(err)
	}

	now := time.Now()
	if _, _, err := s.Report(ctx, inst.ID, instance.ObservedRunning, "", now); err != nil {
		t.Fatal(err)
	}
	bad, err := s.Unhealthy(ctx, now, time.Minute, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(bad) != 0 {
		t.Fatalf("a freshly-reported running instance is healthy, got %+v", bad)
	}

	if _, _, err := s.Report(ctx, inst.ID, instance.ObservedRunning, "", now.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	// The stale report was dropped, so age the stored one directly.
	if _, err := s.Pool().Exec(ctx,
		`update instances set observed_at = now() - interval '1 hour' where id = $1`, string(inst.ID)); err != nil {
		t.Fatal(err)
	}
	bad, err = s.Unhealthy(ctx, time.Now(), time.Minute, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(bad) != 1 {
		t.Fatalf("an instance that went quiet must show up, got %d", len(bad))
	}
}

// ── the fleet ──────────────────────────────────────────────────────────────

func TestUsedIsCountedNotKept(t *testing.T) {
	// A counter the service increments is a counter that drifts the first time
	// a process dies between starting an instance and bumping it.
	s := open(t)
	ctx := context.Background()
	offer := seed(t, s)

	servers, err := s.Servers(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(servers) != 1 || servers[0].Used != 0 {
		t.Fatalf("an empty server should be used 0: %+v", servers)
	}

	done, sub, inst := complete(t, s, offer, "buy_1", "user_1")
	if _, err := s.Complete(ctx, done, sub, inst); err != nil {
		t.Fatal(err)
	}

	servers, err = s.Servers(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if servers[0].Used != 1 || servers[0].Free() != 9 {
		t.Fatalf("used/free came back as %d/%d", servers[0].Used, servers[0].Free())
	}

	// And a removed instance stops counting.
	if _, err := s.Want(ctx, inst.ID, instance.DesiredRemoved, at); err != nil {
		t.Fatal(err)
	}
	servers, err = s.Servers(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if servers[0].Used != 0 {
		t.Fatalf("a removed instance still counts: used = %d", servers[0].Used)
	}
}

func TestASilentServerIsNotAnEmptyOne(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	seed(t, s)

	used, capacity, err := s.Utilisation(ctx, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if capacity != 0 {
		t.Fatalf("a server last seen in March is not usable capacity today, got %d", capacity)
	}
	_ = used

	if err := s.SaveServer(ctx, placement.Server{
		ID: "srv_1", Region: "eu", Capacity: 10, MemoryFreeMB: 4096, LastSeen: time.Now(),
	}); err != nil {
		t.Fatal(err)
	}
	_, capacity, err = s.Utilisation(ctx, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if capacity != 10 {
		t.Fatalf("a server heard from just now is usable, got %d", capacity)
	}
}

// ── renewals ───────────────────────────────────────────────────────────────

func TestRenewalsAreFoundBeforeTheyExpire(t *testing.T) {
	// Renewing exactly at expiry means every renewal races the moment the
	// thing stops working.
	s := open(t)
	ctx := context.Background()
	offer := seed(t, s)

	done, sub, inst := complete(t, s, offer, "buy_1", "user_1")
	if _, err := s.Complete(ctx, done, sub, inst); err != nil {
		t.Fatal(err)
	}

	justBefore := sub.ExpiresAt.Add(-25 * time.Hour)
	due, err := s.DueForRenewal(ctx, justBefore, 24*time.Hour, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(due) != 0 {
		t.Fatalf("too early, got %d", len(due))
	}
	due, err = s.DueForRenewal(ctx, sub.ExpiresAt.Add(-23*time.Hour), 24*time.Hour, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(due) != 1 {
		t.Fatalf("inside the window it should be due, got %d", len(due))
	}

	// A cancelled subscription is never due.
	cancelled, err := due[0].Cancel(at)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SaveSubscription(ctx, cancelled); err != nil {
		t.Fatal(err)
	}
	due, err = s.DueForRenewal(ctx, sub.ExpiresAt, 24*time.Hour, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(due) != 0 {
		t.Fatalf("a cancelled subscription must not be renewed, got %d", len(due))
	}
}

func TestARenewalExtendsTheTermAndNothingElse(t *testing.T) {
	// A renewal must not quietly upgrade someone to a build they did not buy.
	s := open(t)
	ctx := context.Background()
	offer := seed(t, s)

	done, sub, inst := complete(t, s, offer, "buy_1", "user_1")
	if _, err := s.Complete(ctx, done, sub, inst); err != nil {
		t.Fatal(err)
	}

	renewed, err := sub.Renew(offer.Plan, sub.ExpiresAt.Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	renewed.Version = "ver_sneaky" // a caller trying to move the version along
	if err := s.SaveSubscription(ctx, renewed); err != nil {
		t.Fatal(err)
	}

	back, err := s.Subscription(ctx, sub.ID)
	if err != nil {
		t.Fatal(err)
	}
	if back.Version != offer.Version.ID {
		t.Fatalf("the renewal moved the version to %q", back.Version)
	}
	if back.Renewals != 1 {
		t.Fatalf("renewals = %d", back.Renewals)
	}
	if !back.ExpiresAt.After(sub.ExpiresAt) {
		t.Fatalf("the term did not move: %v -> %v", sub.ExpiresAt, back.ExpiresAt)
	}
}

func TestGraceCannotEndBeforeTheTerm(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	offer := seed(t, s)

	done, sub, inst := complete(t, s, offer, "buy_1", "user_1")
	if _, err := s.Complete(ctx, done, sub, inst); err != nil {
		t.Fatal(err)
	}
	broken := sub
	broken.GraceUntil = sub.ExpiresAt.Add(-time.Hour)
	if err := s.SaveSubscription(ctx, broken); err == nil {
		t.Fatal("a grace period ending before the term must be refused")
	}
}

// ── found in review ────────────────────────────────────────────────────────

func TestACancelledSubscriptionStillInItsTermIsNotLapsed(t *testing.T) {
	// Cancelling means "do not renew", not "stop now": someone who cancels
	// mid-term keeps what they paid for. A reconciler that read a cancelled
	// subscription as lapsed would tear down a paid-for instance the moment
	// the customer pressed cancel.
	s := open(t)
	ctx := context.Background()
	offer := seed(t, s)

	done, sub, inst := complete(t, s, offer, "buy_1", "user_1")
	if _, err := s.Complete(ctx, done, sub, inst); err != nil {
		t.Fatal(err)
	}
	cancelled, err := sub.Cancel(at.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SaveSubscription(ctx, cancelled); err != nil {
		t.Fatal(err)
	}

	// A day into a thirty-day term.
	lapsed, err := s.Lapsed(ctx, at.Add(24*time.Hour), 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(lapsed) != 0 {
		t.Fatalf("a cancelled subscription with 29 days left was reported lapsed")
	}

	// Past its grace it is, like any other.
	lapsed, err = s.Lapsed(ctx, sub.GraceUntil.Add(time.Hour), 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(lapsed) != 1 {
		t.Fatalf("past grace it should be lapsed, got %d", len(lapsed))
	}
}

func TestAPurchaseBeingProvisionedOccupiesASlot(t *testing.T) {
	// The instance row is only written when the purchase completes. Between
	// asking for the container and the answer coming back, the server is
	// doing the work but nothing counts it — so placement keeps choosing the
	// same machine and a burst of purchases overcommits it.
	s := open(t)
	ctx := context.Background()
	offer := seed(t, s)

	p := newPurchase(t, offer, "buy_1", "user_1")
	if err := s.Begin(ctx, p); err != nil {
		t.Fatal(err)
	}
	held, _ := p.Held(at)
	if _, err := s.Advance(ctx, purchase.StateRequested, held); err != nil {
		t.Fatal(err)
	}
	prov, _ := held.Provisioning(held.InstanceID(), "srv_1", at)
	if _, err := s.Advance(ctx, purchase.StateHeld, prov); err != nil {
		t.Fatal(err)
	}

	servers, err := s.Servers(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if servers[0].Used != 1 {
		t.Fatalf("a purchase in provisioning must count against the server: used = %d", servers[0].Used)
	}
}

func TestAServersImagesRoundTrip(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	seed(t, s)

	srv := placement.Server{
		ID: "srv_img", Region: "eu", Capacity: 5, MemoryFreeMB: 1024, LastSeen: time.Now(),
		Images: []string{"registry/echo@sha256:abc", "registry/echo@sha256:def"},
	}
	if err := s.SaveServer(ctx, srv); err != nil {
		t.Fatal(err)
	}
	find := func() placement.Server {
		servers, err := s.Servers(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, got := range servers {
			if got.ID == "srv_img" {
				return got
			}
		}
		t.Fatal("server not listed")
		return placement.Server{}
	}
	got := find()
	if len(got.Images) != 2 || got.Images[0] != srv.Images[0] || got.Images[1] != srv.Images[1] {
		t.Fatalf("images: %v", got.Images)
	}

	// A later heartbeat replaces the list: an image removed from the machine
	// must stop attracting placements.
	srv.Images = nil
	if err := s.SaveServer(ctx, srv); err != nil {
		t.Fatal(err)
	}
	if got := find(); len(got.Images) != 0 {
		t.Fatalf("images after the machine dropped them: %v", got.Images)
	}
}

func TestAVersionsMemoryAndAPlansRegionRoundTrip(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	offer := seed(t, s)

	// Unset means the service default, so a fresh offer carries zero and "".
	if offer.Version.MemoryMB != 0 || offer.Plan.Region != "" {
		t.Fatalf("defaults: memory %d region %q", offer.Version.MemoryMB, offer.Plan.Region)
	}

	v := offer.Version
	v.MemoryMB = 768
	if err := s.SaveVersion(ctx, v); err != nil {
		t.Fatal(err)
	}
	pl := offer.Plan
	pl.Region = "de"
	if err := s.SavePlan(ctx, pl); err != nil {
		t.Fatal(err)
	}

	got, err := s.Offer(ctx, "plan_1")
	if err != nil {
		t.Fatal(err)
	}
	if got.Version.MemoryMB != 768 || got.Plan.Region != "de" {
		t.Fatalf("offer: memory %d region %q", got.Version.MemoryMB, got.Plan.Region)
	}
	if ver, _ := s.Version(ctx, "ver_1"); ver.MemoryMB != 768 {
		t.Fatalf("version: %+v", ver)
	}
	if plan, _ := s.Plan(ctx, "plan_1"); plan.Region != "de" {
		t.Fatalf("plan: %+v", plan)
	}
	offers, err := s.Offers(ctx)
	if err != nil || len(offers) != 1 || offers[0].Version.MemoryMB != 768 || offers[0].Plan.Region != "de" {
		t.Fatalf("offers: %+v %v", offers, err)
	}
}

func TestANegativeVersionMemoryIsRefused(t *testing.T) {
	s := open(t)
	offer := seed(t, s)
	v := offer.Version
	v.MemoryMB = -1
	if err := s.SaveVersion(context.Background(), v); err == nil {
		t.Fatal("a version needing negative memory was saved")
	}
}

// ── domains ────────────────────────────────────────────────────────────────

func TestCompletionRecordsTheDefaultHostInTheSameTransaction(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	offer := seed(t, s)

	done, sub, inst := complete(t, s, offer, "buy_1", "user_1")
	if _, err := s.CompleteWith(ctx, done, sub, inst, "abcde23456.examplebots.com"); err != nil {
		t.Fatal(err)
	}
	d, err := s.Domain(ctx, "abcde23456.examplebots.com")
	if err != nil {
		t.Fatal(err)
	}
	if d.Instance != string(inst.ID) || d.Kind != "default" || d.State != "active" || !d.Canonical {
		t.Fatalf("default domain: %+v", d)
	}
	o, err := s.Owned(ctx, inst.ID)
	if err != nil || o.PublicHost != "abcde23456.examplebots.com" {
		t.Fatalf("owned: %q %v", o.PublicHost, err)
	}
}

func TestADefaultHostThatCannotBeWrittenTakesTheWholeCompletionWithIt(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	offer := seed(t, s)

	// Another instance already holds the host: the completion must write nothing.
	d1, sub1, inst1 := complete(t, s, offer, "buy_1", "user_1")
	if _, err := s.CompleteWith(ctx, d1, sub1, inst1, "same.examplebots.com"); err != nil {
		t.Fatal(err)
	}
	d2, sub2, inst2 := complete(t, s, offer, "buy_2", "user_2")
	if _, err := s.CompleteWith(ctx, d2, sub2, inst2, "same.examplebots.com"); err == nil {
		t.Fatal("two instances got one default host")
	}
	var subs, insts int
	if err := s.Pool().QueryRow(ctx, `select (select count(*) from subscriptions), (select count(*) from instances)`).
		Scan(&subs, &insts); err != nil {
		t.Fatal(err)
	}
	if subs != 1 || insts != 1 {
		t.Fatalf("the failed completion left %d subscriptions and %d instances", subs, insts)
	}
	if p, _ := s.Purchase(ctx, "buy_2"); p.State == purchase.StateCompleted {
		t.Fatal("the purchase was marked completed")
	}
}

func TestServerPlacementPauseSurvivesHeartbeat(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	server := placement.Server{ID: "srv_operator_pause", Capacity: 10, LastSeen: at}
	if err := s.SaveServer(ctx, server); err != nil {
		t.Fatal(err)
	}
	set := func(paused bool) {
		t.Helper()
		if err := s.SetServerPolicy(ctx, string(server.ID), "user:42", &paused, nil, nil, "scheduled maintenance"); err != nil {
			t.Fatal(err)
		}
	}
	check := func(paused, draining bool) {
		t.Helper()
		rows, err := s.Servers(ctx)
		if err != nil || len(rows) != 1 || rows[0].PlacementPaused != paused || rows[0].Draining != draining {
			t.Fatalf("servers = %+v, %v; want paused=%v draining=%v", rows, err, paused, draining)
		}
	}
	set(true)
	set(true)
	if err := s.SaveServer(ctx, server); err != nil {
		t.Fatal(err)
	}
	check(true, true)
	server.Draining = true
	if err := s.SaveServer(ctx, server); err != nil {
		t.Fatal(err)
	}
	set(false)
	check(false, true)
}

func TestServerCapacityAndRoleSurviveHeartbeat(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	server := placement.Server{ID: "srv_policy", Capacity: 20, LastSeen: at}
	if err := s.SaveServer(ctx, server); err != nil {
		t.Fatal(err)
	}
	role, capacity := "backup", 8
	if err := s.SetServerPolicy(ctx, string(server.ID), "user:42", nil, &capacity, &role, "backup host"); err != nil {
		t.Fatal(err)
	}
	// The operator's number is the real limit: above the agent's own
	// capacity is accepted (the agent enforces its ceiling itself).
	tooHigh := 21
	if err := s.SetServerPolicy(ctx, string(server.ID), "user:42", nil, &tooHigh, nil, "capacity"); err != nil {
		t.Fatalf("an override above the agent capacity must be accepted, got %v", err)
	}
	if err := s.SetServerPolicy(ctx, string(server.ID), "user:42", nil, &capacity, nil, "capacity back"); err != nil {
		t.Fatal(err)
	}
	server.Capacity = 5
	if err := s.SaveServer(ctx, server); err != nil {
		t.Fatal(err)
	}
	rows, err := s.Servers(ctx)
	if err != nil || len(rows) != 1 || rows[0].Role != "backup" || rows[0].Capacity != 8 || rows[0].AgentCapacity != 5 || rows[0].HostKnown {
		t.Fatalf("unexpected servers %+v: %v", rows, err)
	}
}

func TestServerHostFactsRoundTripAndOldAgentReadsUnknown(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	server := placement.Server{ID: "srv_host", Capacity: 10, LastSeen: at,
		HostKnown: true, MemTotalMB: 8192, MemAvailableMB: 3700, CPUCount: 4, Load1: 0.5, Load5: 0.4}
	if err := s.SaveServer(ctx, server); err != nil {
		t.Fatal(err)
	}
	rows, err := s.Servers(ctx)
	if err != nil || len(rows) != 1 {
		t.Fatal(rows, err)
	}
	if r := rows[0]; !r.HostKnown || r.MemTotalMB != 8192 || r.MemAvailableMB != 3700 || r.CPUCount != 4 || r.Load1 != 0.5 {
		t.Fatalf("host facts lost: %+v", r)
	}
	// An older agent's heartbeat (no facts) must overwrite them with unknown.
	server.HostKnown = false
	if err := s.SaveServer(ctx, server); err != nil {
		t.Fatal(err)
	}
	rows, _ = s.Servers(ctx)
	if rows[0].HostKnown || rows[0].MemTotalMB != 0 {
		t.Fatalf("an old agent must read as unknown: %+v", rows[0])
	}
}

func TestOperatorCapacityIsTheRealLimitInUtilisation(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	if err := s.SaveServer(ctx, placement.Server{ID: "srv_cap", Capacity: 4, LastSeen: time.Now()}); err != nil {
		t.Fatal(err)
	}
	n := 40
	if err := s.SetServerPolicy(ctx, "srv_cap", "user:1", nil, &n, nil, "more"); err != nil {
		t.Fatal(err)
	}
	_, capacity, err := s.Utilisation(ctx, time.Hour)
	if err != nil || capacity != 40 {
		t.Fatalf("capacity = %d, %v; want the operator's 40", capacity, err)
	}
}
