package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"testing"
	"time"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"

	"github.com/mrjvadi/creator/internal/api"
	"github.com/mrjvadi/creator/internal/catalog"
)

type fakeTeardown struct {
	mu    sync.Mutex
	calls []string
	fail  bool
}

func (f *fakeTeardown) Teardown(_ context.Context, key, _, _ string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail {
		return fmt.Errorf("agent down")
	}
	f.calls = append(f.calls, key)
	return nil
}

type pkgRig struct {
	*rig
	td *fakeTeardown
}

func pkgSetup(t *testing.T) *pkgRig {
	r := setup(t)
	td := &fakeTeardown{}
	r.api.WithPackages(r.store, td)
	return &pkgRig{r, td}
}

func (r *pkgRig) plan(t *testing.T, key string, mut func(*creatorv1.AdminPackagePlanCreate)) string {
	t.Helper()
	req := creatorv1.AdminPackagePlanCreate{Caller: r.hub, Key: key + "-12345678", Title: key, PriceMinor: 2_000_000_000,
		TermDays: 30, Renewable: true, GraceDays: 3, MaxBots: 2, RAMMB: 130, CPUMillis: 250}
	if mut != nil {
		mut(&req)
	}
	c, err := r.api.AdminPackagePlanCreate(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	return c.ID
}

func (r *pkgRig) buyPackage(t *testing.T, user, plan, key string) creatorv1.Package {
	t.Helper()
	ctx := context.Background()
	o, err := r.api.PackageBuy(ctx, creatorv1.PackageBuyRequest{Caller: r.hub, User: user, Plan: plan, Key: key})
	if err != nil {
		t.Fatal(err)
	}
	r.sweep(t)
	r.sweep(t)
	list, err := r.api.Packages(ctx, creatorv1.ForUser{Caller: r.hub, User: user})
	if err != nil || len(list.Items) == 0 {
		t.Fatalf("package not created: order %+v list %+v err %v", o, list, err)
	}
	return list.Items[0]
}

func (r *pkgRig) bot(user, pkg, name, key string) error {
	_, err := r.api.PackageBotCreate(context.Background(), creatorv1.PackageBotRequest{Caller: r.hub, User: user,
		Package: pkg, Product: "uploader", Username: name, Title: name, Key: key,
		Settings: json.RawMessage(`{"bot_token":"1:a"}`)})
	return err
}

func (r *pkgRig) reason(err error) string {
	_, reason := code(err)
	return reason
}

func TestBuyingAPackageCapturesOnceAndProvisionsNothing(t *testing.T) {
	r := pkgSetup(t)
	pid := r.plan(t, "two-ton", nil)
	pk := r.buyPackage(t, "user:7", pid, "k1")
	if r.wallet.holds != 1 || pk.Plan.MaxBots != 2 || pk.State != "active" || pk.Used.Bots != 0 || len(r.prov.seen) != 0 {
		t.Fatalf("holds=%d provisioned=%d pkg=%+v", r.wallet.holds, len(r.prov.seen), pk)
	}
	// the same key is the same order: no second hold, no second package
	if _, err := r.api.PackageBuy(context.Background(), creatorv1.PackageBuyRequest{Caller: r.hub, User: "user:7", Plan: pid, Key: "k1"}); err != nil {
		t.Fatal(err)
	}
	r.sweep(t)
	list, _ := r.api.Packages(context.Background(), creatorv1.ForUser{Caller: r.hub, User: "user:7"})
	if len(list.Items) != 1 || r.wallet.holds != 1 {
		t.Fatalf("a retried form bought twice: %d packages, %d holds", len(list.Items), r.wallet.holds)
	}
	// a customer may own several
	r.buyPackage(t, "user:7", pid, "k2")
	if list, _ = r.api.Packages(context.Background(), creatorv1.ForUser{Caller: r.hub, User: "user:7"}); len(list.Items) != 2 {
		t.Fatalf("want two packages, got %d", len(list.Items))
	}
}

func TestPoorBuyerGetsNoPackage(t *testing.T) {
	r := pkgSetup(t)
	pid := r.plan(t, "poor", nil)
	r.wallet.broke = true
	o, err := r.api.PackageBuy(context.Background(), creatorv1.PackageBuyRequest{Caller: r.hub, User: "user:7", Plan: pid, Key: "p1"})
	if err != nil || o.State != "refused" {
		t.Fatalf("order: %+v %v", o, err)
	}
	if list, _ := r.api.Packages(context.Background(), creatorv1.ForUser{Caller: r.hub, User: "user:7"}); len(list.Items) != 0 {
		t.Fatal("a refused buy created a package")
	}
}

func TestBotsInsideAPackageAreLimitedAndNamedByReason(t *testing.T) {
	r := pkgSetup(t)
	ctx := context.Background()
	pid := r.plan(t, "limits", nil) // 2 bots, 130 MB, 250 millis => the second bot fits, the third not
	pk := r.buyPackage(t, "user:7", pid, "k1")
	for i, name := range []string{"firstbot", "secondbot"} {
		if err := r.bot("user:7", pk.ID, name, fmt.Sprint("b", i)); err != nil {
			t.Fatalf("bot %d: %v", i, err)
		}
	}
	if err := r.bot("user:7", pk.ID, "thirdbot", "b3"); r.reason(err) != creatorv1.ReasonPackageBots {
		t.Fatalf("want bots limit, got %v", err)
	}
	r.sweep(t)
	r.sweep(t)
	list, _ := r.api.Packages(ctx, creatorv1.ForUser{Caller: r.hub, User: "user:7"})
	got := list.Items[0]
	if got.Used.Bots != 2 || got.Used.RAMMB != 120 || got.Full != "bots" || len(got.Bots) != 2 {
		t.Fatalf("package: %+v", got)
	}
	inst, _ := r.api.Instances(ctx, creatorv1.ForUser{Caller: r.hub, User: "user:7"})
	if len(inst.Items) != 2 || inst.Items[0].Package != got.ID || inst.Items[0].Free {
		t.Fatalf("instances: %+v", inst.Items)
	}
	// both bots mirror the package's term
	if !inst.Items[0].ExpiresAt.Equal(got.ExpiresAt) || !inst.Items[1].GraceUntil.Equal(got.GraceUntil) {
		t.Fatalf("a bot's term is not the package's: %v vs %v", inst.Items[0].ExpiresAt, got.ExpiresAt)
	}
	// someone else's package is not found
	if err := r.bot("user:8", pk.ID, "intruderbot", "x"); r.reason(err) != "" {
		t.Logf("code %v", err)
	}
	if c, _ := code(r.bot("user:8", pk.ID, "intruderbot", "x2")); c != api.CodeNotFound {
		t.Fatal("another user could use the package")
	}
}

func TestRamCpuAndProductLimits(t *testing.T) {
	r := pkgSetup(t)
	ram := r.plan(t, "ram", func(q *creatorv1.AdminPackagePlanCreate) { q.MaxBots, q.RAMMB, q.CPUMillis = 5, 100, 1000 })
	cpu := r.plan(t, "cpu", func(q *creatorv1.AdminPackagePlanCreate) { q.MaxBots, q.RAMMB, q.CPUMillis = 5, 1000, 150 })
	if err := r.store.SaveProduct(context.Background(), catalog.Product{ID: "prod_2", Slug: "guardian", Title: "Guardian", CreatedAt: start}); err != nil {
		t.Fatal(err)
	}
	only2 := r.plan(t, "other", func(q *creatorv1.AdminPackagePlanCreate) { q.Products = []string{"prod_2"} })
	pr := r.buyPackage(t, "user:7", ram, "k1")
	if err := r.bot("user:7", pr.ID, "ramone", "a"); err != nil {
		t.Fatal(err)
	}
	if err := r.bot("user:7", pr.ID, "ramtwo", "b"); r.reason(err) != creatorv1.ReasonPackageRAM {
		t.Fatalf("want ram limit, got %v", err)
	}
	pc := r.buyPackage(t, "user:9", cpu, "k2")
	if err := r.bot("user:9", pc.ID, "cpuone", "a"); err != nil {
		t.Fatal(err)
	}
	if err := r.bot("user:9", pc.ID, "cputwo", "b"); r.reason(err) != creatorv1.ReasonPackageCPU {
		t.Fatalf("want cpu limit, got %v", err)
	}
	// a product the package does not allow
	po := r.buyPackage(t, "user:11", only2, "k3")
	if err := r.bot("user:11", po.ID, "wrongprod", "a"); r.reason(err) != creatorv1.ReasonProductNotAllowed {
		t.Fatalf("want product_not_allowed, got %v", err)
	}
	prods, _ := r.api.PackageCatalog(context.Background(), creatorv1.CatalogRequest{Caller: r.hub})
	if len(prods.ProductQuotas) < 1 || prods.ProductQuotas[0].QuotaMB != 60 {
		t.Fatalf("quotas: %+v", prods.ProductQuotas)
	}
}

func TestTwoTabsCannotExceedTheLimit(t *testing.T) {
	r := pkgSetup(t)
	pid := r.plan(t, "race", func(q *creatorv1.AdminPackagePlanCreate) { q.MaxBots, q.RAMMB, q.CPUMillis = 1, 600, 600 })
	pk := r.buyPackage(t, "user:7", pid, "k1")
	var wg sync.WaitGroup
	errs := make([]error, 6)
	for i := range errs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs[i] = r.bot("user:7", pk.ID, fmt.Sprintf("racebot%d", i), fmt.Sprint("r", i))
		}()
	}
	wg.Wait()
	ok := 0
	for _, e := range errs {
		if e == nil {
			ok++
		}
	}
	if ok != 1 {
		t.Fatalf("%d bots were created in a package of one: %v", ok, errs)
	}
}

func TestRemovingABotFreesTheQuotaAndNeedsItsName(t *testing.T) {
	r := pkgSetup(t)
	ctx := context.Background()
	pid := r.plan(t, "remove", func(q *creatorv1.AdminPackagePlanCreate) { q.MaxBots, q.RAMMB, q.CPUMillis = 1, 600, 600 })
	pk := r.buyPackage(t, "user:7", pid, "k1")
	if err := r.bot("user:7", pk.ID, "mybot", "a"); err != nil {
		t.Fatal(err)
	}
	r.sweep(t)
	r.sweep(t)
	inst, _ := r.api.Instances(ctx, creatorv1.ForUser{Caller: r.hub, User: "user:7"})
	id := inst.Items[0].ID
	rm := creatorv1.PackageBotRemoveRequest{Caller: r.hub, User: "user:7", Instance: id, Username: "wrong"}
	if _, err := r.api.PackageBotRemove(ctx, rm); err == nil {
		t.Fatal("removed without confirming the name")
	}
	r.td.fail = true
	rm.Username = "@MyBot"
	if _, err := r.api.PackageBotRemove(ctx, rm); err == nil {
		t.Fatal("a failed teardown reported success")
	}
	if err := r.bot("user:7", pk.ID, "another", "b"); r.reason(err) != creatorv1.ReasonPackageBots {
		t.Fatalf("a bot that could not be torn down freed its place: %v", err)
	}
	r.td.fail = false
	if res, err := r.api.PackageBotRemove(ctx, rm); err != nil || !res.Removed {
		t.Fatalf("remove: %+v %v", res, err)
	}
	if err := r.bot("user:7", pk.ID, "another", "c"); err != nil {
		t.Fatalf("the place was not freed: %v", err)
	}
	// and the name is free again
	if len(r.td.calls) != 1 {
		t.Fatalf("teardown calls: %v", r.td.calls)
	}
}

func TestPackageRenewsAndCancelsAsAWholeAndBotsCannotRenewAlone(t *testing.T) {
	r := pkgSetup(t)
	ctx := context.Background()
	pid := r.plan(t, "renew", nil)
	pk := r.buyPackage(t, "user:7", pid, "k1")
	if err := r.bot("user:7", pk.ID, "mybot", "a"); err != nil {
		t.Fatal(err)
	}
	r.sweep(t)
	r.sweep(t)
	inst, _ := r.api.Instances(ctx, creatorv1.ForUser{Caller: r.hub, User: "user:7"})
	bot := inst.Items[0]
	if _, err := r.api.Renew(ctx, creatorv1.RenewRequest{Caller: r.hub, User: "user:7", Instance: bot.ID, Key: "rr"}); r.reason(err) != creatorv1.ReasonPackageManaged {
		t.Fatalf("a package bot renewed alone: %v", err)
	}
	if _, err := r.api.RenewalCancel(ctx, creatorv1.RenewalRequest{Caller: r.hub, User: "user:7", Instance: bot.ID}); r.reason(err) != creatorv1.ReasonPackageManaged {
		t.Fatalf("a package bot cancelled alone: %v", err)
	}
	o, err := r.api.PackageRenew(ctx, creatorv1.PackageRef{Caller: r.hub, User: "user:7", Package: pk.ID, Key: "ren1"})
	if err != nil {
		t.Fatal(err)
	}
	r.sweep(t)
	r.sweep(t)
	after, _ := r.api.Packages(ctx, creatorv1.ForUser{Caller: r.hub, User: "user:7"})
	got := after.Items[0]
	if got.Renewals != 1 || !got.ExpiresAt.Equal(pk.ExpiresAt.Add(30*24*time.Hour)) || r.wallet.holds != 2 {
		t.Fatalf("renewed package: %+v order %+v holds %d", got, o, r.wallet.holds)
	}
	inst, _ = r.api.Instances(ctx, creatorv1.ForUser{Caller: r.hub, User: "user:7"})
	if !inst.Items[0].ExpiresAt.Equal(got.ExpiresAt) || inst.Items[0].Renewals != 1 {
		t.Fatalf("the bot did not follow the package: %v", inst.Items[0].ExpiresAt)
	}
	// cancel the package: the bots follow
	c, err := r.api.PackageRenewalCancel(ctx, creatorv1.PackageRef{Caller: r.hub, User: "user:7", Package: pk.ID})
	if err != nil || !c.Cancelled {
		t.Fatalf("cancel: %+v %v", c, err)
	}
	inst, _ = r.api.Instances(ctx, creatorv1.ForUser{Caller: r.hub, User: "user:7"})
	if !inst.Items[0].Cancelled {
		t.Fatal("the bot kept renewing after its package was cancelled")
	}
	if _, err := r.api.PackageRenew(ctx, creatorv1.PackageRef{Caller: r.hub, User: "user:7", Package: pk.ID, Key: "ren2"}); err == nil {
		t.Fatal("a cancelled package renewed")
	}
	if c, err = r.api.PackageRenewalResume(ctx, creatorv1.PackageRef{Caller: r.hub, User: "user:7", Package: pk.ID}); err != nil || c.Cancelled {
		t.Fatalf("resume: %+v %v", c, err)
	}
}

func TestExpiredPackageTakesNoBotsAndFullServersAreADifferentReason(t *testing.T) {
	r := pkgSetup(t)
	ctx := context.Background()
	pid := r.plan(t, "expiry", nil)
	pk := r.buyPackage(t, "user:7", pid, "k1")
	r.now = pk.ExpiresAt.Add(time.Hour) // in grace: bots run, no new ones
	if err := r.bot("user:7", pk.ID, "latebot", "a"); r.reason(err) != creatorv1.ReasonPackageExpired {
		t.Fatalf("want package_expired, got %v", err)
	}
	r.now = pk.StartedAt.Add(time.Hour)
	tagServer(t, r.rig, "srv_1", []string{"elsewhere"}, false)
	if err := r.bot("user:7", pk.ID, "nospace", "b"); r.reason(err) != creatorv1.ReasonServerFull {
		t.Fatalf("want server_full, got %v", err)
	}
	list, _ := r.api.Packages(ctx, creatorv1.ForUser{Caller: r.hub, User: "user:7"})
	if list.Items[0].Used.Bots != 0 {
		t.Fatal("a refused bot reserved quota")
	}
}

func TestFreePackageIsOnePerUserAndNeedsRoomBeforeAnything(t *testing.T) {
	r := pkgSetup(t)
	one := 1
	pid := r.plan(t, "free", func(q *creatorv1.AdminPackagePlanCreate) {
		q.Free, q.PriceMinor, q.MaxBots, q.RAMMB, q.CPUMillis, q.MaxPerUser = true, 0, 1, 60, 100, &one
	})
	pk := r.buyPackage(t, "user:7", pid, "k1")
	if r.wallet.holds != 0 || !pk.Plan.Free {
		t.Fatal("a free package touched the wallet")
	}
	_, err := r.api.PackageBuy(context.Background(), creatorv1.PackageBuyRequest{Caller: r.hub, User: "user:7", Plan: pid, Key: "k2"})
	if r.reason(err) != creatorv1.ReasonLimitPerUser {
		t.Fatalf("want limit_per_user, got %v", err)
	}
	// its bot carries the platform's ad slot, like any free plan
	if err := r.bot("user:7", pk.ID, "freebot", "a"); err != nil {
		t.Fatal(err)
	}
	r.sweep(t)
	r.sweep(t)
	inst, _ := r.api.Instances(context.Background(), creatorv1.ForUser{Caller: r.hub, User: "user:7"})
	if len(inst.Items) != 1 || !inst.Items[0].Free || inst.Items[0].PlatformSlots != 1 {
		t.Fatalf("free package bot: %+v", inst.Items)
	}
	// no room on the free pool: refused before any order exists
	tagServer(t, r.rig, "srv_1", []string{"pro"}, false)
	pid2 := r.plan(t, "free2", func(q *creatorv1.AdminPackagePlanCreate) {
		q.Free, q.PriceMinor, q.MaxBots, q.RAMMB, q.CPUMillis = true, 0, 1, 60, 100
	})
	_, err = r.api.PackageBuy(context.Background(), creatorv1.PackageBuyRequest{Caller: r.hub, User: "user:8", Plan: pid2, Key: "k3"})
	if r.reason(err) != creatorv1.ReasonNoCapacityFree {
		t.Fatalf("want no_capacity_free, got %v", err)
	}
}

func TestAFailedProvisionReleasesThePlaceAndCostsNothing(t *testing.T) {
	r := pkgSetup(t)
	ctx := context.Background()
	pid := r.plan(t, "fails", func(q *creatorv1.AdminPackagePlanCreate) { q.MaxBots, q.RAMMB, q.CPUMillis = 1, 600, 600 })
	pk := r.buyPackage(t, "user:7", pid, "k1")
	r.prov.failed = true
	if err := r.bot("user:7", pk.ID, "brokenbot", "a"); err != nil {
		t.Fatal(err)
	}
	r.sweep(t)
	r.sweep(t)
	list, _ := r.api.Packages(ctx, creatorv1.ForUser{Caller: r.hub, User: "user:7"})
	if list.Items[0].Used.Bots != 0 || len(list.Items[0].Bots) != 0 {
		t.Fatalf("a failed bot still holds its place: %+v", list.Items[0])
	}
	r.prov.failed = false
	if err := r.bot("user:7", pk.ID, "brokenbot", "b"); err != nil {
		t.Fatalf("the place and the name should be free again: %v", err)
	}
}
