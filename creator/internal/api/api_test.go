package api_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
	moneyv1 "github.com/mrjvadi/platform-contracts/money/v1"

	"github.com/mrjvadi/creator/internal/api"
	"github.com/mrjvadi/creator/internal/auth"
	"github.com/mrjvadi/creator/internal/catalog"
	"github.com/mrjvadi/creator/internal/domains"
	"github.com/mrjvadi/creator/internal/instance"
	"github.com/mrjvadi/creator/internal/placement"
	"github.com/mrjvadi/creator/internal/purchase"
	"github.com/mrjvadi/creator/internal/saga"
	"github.com/mrjvadi/creator/internal/store"
)

// Against the real store and the real saga, with the wallet and the
// provisioner faked: what is tested is what the console will see.

var start = time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)

func ton(minor int64) moneyv1.Positive { return moneyv1.MustPositive(moneyv1.AssetTON, minor) }

func quiet() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

type fakeWallet struct {
	mu        sync.Mutex
	broke     bool
	transfers []string // keys
	holds     int
}

func (w *fakeWallet) PlaceHold(_ context.Context, _, _, _ string, _ moneyv1.Positive) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.broke {
		return purchase.ErrInsufficientFunds
	}
	w.holds++
	return nil
}
func (w *fakeWallet) Capture(context.Context, string, string, string, moneyv1.Positive) error {
	return nil
}
func (w *fakeWallet) Release(context.Context, string, string) error { return nil }
func (w *fakeWallet) Transfer(_ context.Context, key, from, to string, _ moneyv1.Positive, _ string) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if from != "system:treasury" || !strings.HasPrefix(to, "user:") {
		return errors.New("wrong parties")
	}
	w.transfers = append(w.transfers, key)
	return nil
}

type fakeProv struct {
	mu     sync.Mutex
	failed bool // every status answers failed
	seen   map[string]purchase.ProvisionRequest
}

func (p *fakeProv) Provision(_ context.Context, _ string, r purchase.ProvisionRequest) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.seen[r.InstanceID] = r
	return nil
}
func (p *fakeProv) Teardown(context.Context, string, string, string) error { return nil }
func (p *fakeProv) Status(_ context.Context, _, id string) (purchase.Status, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.failed {
		return purchase.Status{Observed: instance.ObservedFailed, Reason: "image missing"}, nil
	}
	if _, ok := p.seen[id]; !ok {
		return purchase.Status{Observed: instance.ObservedUnknown}, nil
	}
	return purchase.Status{Observed: instance.ObservedRunning, AdminURL: "http://10.0.0.2:8081"}, nil
}

type rig struct {
	api    *api.API
	store  *store.Store
	runner *saga.Runner
	wallet *fakeWallet
	prov   *fakeProv
	now    time.Time
	hub    creatorv1.Caller
	ads    creatorv1.Caller
	edge   creatorv1.Caller
	dns    *fakeDNS
	reconf *fakeReconf
}

func setup(t *testing.T) *rig {
	t.Helper()
	dsn := os.Getenv("CREATOR_TEST_DSN")
	if dsn == "" {
		t.Skip("CREATOR_TEST_DSN is not set")
	}
	ctx := context.Background()
	lock, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := lock.Exec(ctx, `select pg_advisory_lock(hashtext('creator-tests'))`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = lock.Close(ctx) })

	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if _, err := pool.Exec(ctx, `truncate version_admin_log, withdrawn_notices, package_orders, packages, package_plans, creatorbot_users, instances, subscriptions, purchases, plans, product_versions, products, servers, topups cascade`); err != nil {
		t.Fatal(err)
	}
	s := store.FromPool(pool)
	if _, err := s.WithSettingsKey(make([]byte, 32)); err != nil {
		t.Fatal(err)
	}
	must := func(err error) {
		if err != nil {
			t.Fatal(err)
		}
	}
	must(s.SaveProduct(ctx, catalog.Product{ID: "prod_1", Slug: "uploader", Title: "Uploader", Description: "files by code", CreatedAt: start}))
	must(s.SaveVersion(ctx, catalog.ProductVersion{ID: "ver_1", Product: "prod_1", Version: "1.0.0", ArtifactRef: "r/u@sha256:1", Released: true, CreatedAt: start}))
	must(s.SavePlan(ctx, catalog.Plan{ID: "plan_free", Product: "prod_1", Version: "ver_1", Title: "Free", Free: true, Term: catalog.Term{Days: 30}, Renewable: true, CreatedAt: start}))
	must(s.SavePlan(ctx, catalog.Plan{ID: "plan_pro", Product: "prod_1", Version: "ver_1", Title: "Pro", Price: ton(2_000_000_000), Term: catalog.Term{Days: 30}, Renewable: true, GracePeriodDays: 3, CreatedAt: start}))
	r := &rig{store: s, wallet: &fakeWallet{}, prov: &fakeProv{seen: map[string]purchase.ProvisionRequest{}}, now: start}
	must(s.SaveServer(ctx, placement.Server{ID: "srv_1", Capacity: 10, MemoryFreeMB: 4096, LastSeen: start, Images: []string{"r/u@sha256:1"}}))

	clock := func() time.Time { return r.now }
	r.runner, err = saga.New(s, r.wallet, r.prov, clock, saga.Config{
		Revenue: "system:revenue", BotsDomain: "examplebots.com", DomainSalt: []byte("salt"), DomainProducts: domains.Products{"uploader"},
	}, quiet())
	must(err)
	az := auth.New("secret", "panel").WithEdge("edge")
	r.api, err = api.New(s, r.runner, r.wallet, az, clock, api.Config{Treasury: "system:treasury"}, quiet())
	must(err)
	r.dns, r.reconf = newFakeDNS(), &fakeReconf{}
	dsvc, err := domains.New(s, &domains.Checker{Resolvers: []domains.Resolver{r.dns}, EdgeTarget: "edge.examplebots.com"},
		r.reconf, clock, domains.Config{BotsDomain: "examplebots.com", PanelDomain: "panel.example.com", Products: domains.Products{"uploader"}}, quiet())
	must(err)
	r.api.WithDomains(dsvc)
	r.edge = creatorv1.Caller{ServiceID: "edge", ServiceKey: auth.ComputeServiceKey("secret", "edge")}
	r.hub = creatorv1.Caller{ServiceID: "panel", ServiceKey: auth.ComputeServiceKey("secret", "panel")}
	r.ads = creatorv1.Caller{ServiceID: "ads", ServiceKey: auth.ComputeServiceKey("secret", "ads")}
	return r
}

func (r *rig) sweep(t *testing.T) {
	t.Helper()
	if _, err := r.runner.Sweep(context.Background(), 100); err != nil {
		t.Fatal(err)
	}
}

func code(err error) (string, string) {
	var f api.Fault
	if errors.As(err, &f) {
		return f.Code, f.Reason
	}
	return "", ""
}

func TestCatalogIsTheShopWindow(t *testing.T) {
	r := setup(t)
	c, err := r.api.Catalog(context.Background(), creatorv1.CatalogRequest{Caller: r.hub})
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Products) != 1 || len(c.Products[0].Plans) != 2 {
		t.Fatalf("catalog: %+v", c)
	}
	free := c.Products[0].Plans[0]
	if !free.Free || free.PlatformSlots != 1 || free.Price.Minor != 0 || free.Version != "1.0.0" {
		t.Fatalf("free plan: %+v", free)
	}
	if _, err := r.api.Catalog(context.Background(), creatorv1.CatalogRequest{Caller: creatorv1.Caller{ServiceID: "panel", ServiceKey: "nope"}}); err == nil {
		t.Fatal("a wrong key read the catalogue")
	}
}

func TestAFreeBotIsBoughtOnceHoweverOftenTheFormIsSubmitted(t *testing.T) {
	r := setup(t)
	ctx := context.Background()
	req := creatorv1.PurchaseRequest{
		Caller: r.hub, User: "user:7", Plan: "plan_free", Key: "form-1",
		Title: "My files", Username: "@myfilesbot", Settings: json.RawMessage(`{"bot_token":"1:a"}`),
	}
	p1, err := r.api.Purchase(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if p1.State != "held" || !p1.Free || p1.Username != "myfilesbot" || p1.ProductTitle != "Uploader" || p1.PlanTitle != "Free" {
		t.Fatalf("first answer: %+v", p1)
	}
	p2, err := r.api.Purchase(ctx, req)
	if err != nil || p2.ID != p1.ID {
		t.Fatalf("second submission: %+v %v", p2, err)
	}
	// A different key for the same plan while the first is in flight is
	// refused with a reason the console can show.
	req.Key = "form-2"
	if _, err := r.api.Purchase(ctx, req); err == nil {
		t.Fatal("a second in-flight purchase was accepted")
	} else if c, reason := code(err); c != api.CodeFailedPrecondition || reason != api.ReasonPurchaseInFlight {
		t.Fatalf("want purchase_in_flight, got %v", err)
	}

	r.sweep(t) // held -> provisioning
	r.sweep(t) // provisioning -> completed (the fake reports running)
	if r.wallet.holds != 0 {
		t.Fatal("a free purchase touched the wallet")
	}
	list, err := r.api.Instances(ctx, creatorv1.ForUser{Caller: r.hub, User: "user:7"})
	if err != nil || len(list.Items) != 1 {
		t.Fatalf("instances: %+v %v", list, err)
	}
	inst := list.Items[0]
	if inst.Title != "My files" || inst.Username != "myfilesbot" || !inst.Free || inst.PlatformSlots != 1 || inst.Health != api.HealthHealthy || inst.AdminURL != "http://10.0.0.2:8081" {
		t.Fatalf("instance: %+v", inst)
	}
	// The customer's name for the bot: a random uuid, distinct from the internal id, the same on every read.
	if len(inst.PublicID) != 36 || inst.PublicID == inst.ID || strings.Contains(inst.PublicID, "inst:") {
		t.Fatalf("public id: %q", inst.PublicID)
	}
	if again, err := r.api.Instance(ctx, creatorv1.InstanceRequest{Caller: r.hub, Instance: inst.ID, User: "user:7"}); err != nil || again.PublicID != inst.PublicID {
		t.Fatalf("public id changed between reads: %v %q", err, again.PublicID)
	}
	if got := r.prov.seen[inst.ID]; string(got.Settings) != `{"bot_token":"1:a"}` || got.PlatformSlots != 1 {
		t.Fatalf("provisioner got: %+v", got)
	}

	// Someone else cannot see it.
	if _, err := r.api.Instance(ctx, creatorv1.InstanceRequest{Caller: r.hub, Instance: inst.ID, User: "user:8"}); err == nil {
		t.Fatal("another user read the instance")
	}
	// An operator can, without naming a user.
	if got, err := r.api.Instance(ctx, creatorv1.InstanceRequest{Caller: r.hub, Instance: inst.ID}); err != nil || got.ID != inst.ID {
		t.Fatal(err)
	}
}

func TestAPaidBotIsRefusedWhenTheBuyerCannotPay(t *testing.T) {
	r := setup(t)
	r.wallet.broke = true
	p, err := r.api.Purchase(context.Background(), creatorv1.PurchaseRequest{
		Caller: r.hub, User: "user:7", Plan: "plan_pro", Key: "k", Settings: json.RawMessage(`{}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	if p.State != "refused" || p.Failure == "" {
		t.Fatalf("want refused with a reason in the same reply, got %+v", p)
	}
}

func TestRenewalAndSlots(t *testing.T) {
	r := setup(t)
	ctx := context.Background()
	p, err := r.api.Purchase(ctx, creatorv1.PurchaseRequest{Caller: r.hub, User: "user:7", Plan: "plan_pro", Key: "k", Settings: json.RawMessage(`{}`)})
	if err != nil || p.State != "held" {
		t.Fatalf("%+v %v", p, err)
	}
	r.sweep(t)
	r.sweep(t)
	list, _ := r.api.Instances(ctx, creatorv1.ForUser{Caller: r.hub, User: "user:7"})
	inst := list.Items[0]
	if inst.PlatformSlots != 0 || inst.Free || !inst.Renewable || inst.Price.Minor != 2_000_000_000 {
		t.Fatalf("paid instance: %+v", inst)
	}

	ren, err := r.api.Renew(ctx, creatorv1.RenewRequest{Caller: r.hub, User: "user:7", Instance: inst.ID, Key: "ren-1"})
	if err != nil {
		t.Fatal(err)
	}
	if ren.Kind != "renewal" || ren.State != "held" {
		t.Fatalf("renewal: %+v", ren)
	}
	r.sweep(t)
	after, _ := r.api.Instance(ctx, creatorv1.InstanceRequest{Caller: r.hub, Instance: inst.ID, User: "user:7"})
	if after.Renewals != 1 || !after.ExpiresAt.After(inst.ExpiresAt) {
		t.Fatalf("after renewal: %+v", after)
	}
	if _, err := r.api.Renew(ctx, creatorv1.RenewRequest{Caller: r.hub, User: "user:9", Instance: inst.ID, Key: "ren-2"}); err == nil {
		t.Fatal("a stranger renewed someone else's bot")
	}

	// On a paid bot the renter decides in the bot's own panel how many
	// buttons the platform may use; an operator is refused, with the reason.
	if _, err := r.api.AdminSlots(ctx, creatorv1.SetSlots{Caller: r.hub, Instance: inst.ID, Slots: 2}); err == nil {
		t.Fatal("an operator set slots on a paid bot")
	} else if _, reason := code(err); reason != api.ReasonRenterDecides {
		t.Fatalf("want renter_decides, got %v", err)
	}
	if _, err := r.api.AdminSlots(ctx, creatorv1.SetSlots{Caller: r.ads, Instance: inst.ID, Slots: 3}); err == nil {
		t.Fatal("a non-operator set slots")
	} else if c, _ := code(err); c != api.CodePermissionDenied {
		t.Fatalf("want permission_denied, got %v", err)
	}
}

func TestAnOperatorMayTakeEveryButtonOffAFreeBot(t *testing.T) {
	r := setup(t)
	ctx := context.Background()
	_, err := r.api.Purchase(ctx, creatorv1.PurchaseRequest{Caller: r.hub, User: "user:7", Plan: "plan_free", Key: "k", Settings: json.RawMessage(`{}`)})
	if err != nil {
		t.Fatal(err)
	}
	r.sweep(t)
	r.sweep(t)
	list, _ := r.api.Instances(ctx, creatorv1.ForUser{Caller: r.hub, User: "user:7"})
	// The platform decides how many buttons it rents on a free bot.
	set, err := r.api.AdminSlots(ctx, creatorv1.SetSlots{Caller: r.hub, Instance: list.Items[0].ID, Slots: 2})
	if err != nil || set.PlatformSlots != 2 {
		t.Fatalf("slots: %+v %v", set, err)
	}
	set, err = r.api.AdminSlots(ctx, creatorv1.SetSlots{Caller: r.hub, Instance: list.Items[0].ID, Slots: 0})
	if err != nil || set.PlatformSlots != 0 {
		t.Fatalf("zero: %+v %v", set, err)
	}
	seen, err := r.api.Instance(ctx, creatorv1.InstanceRequest{Caller: r.hub, Instance: list.Items[0].ID, User: "user:7"})
	if err != nil || seen.PlatformSlots != 0 || !seen.Free {
		t.Fatalf("zero not kept: %+v %v", seen, err)
	}
	for _, bad := range []int{-1, 11} {
		if _, err := r.api.AdminSlots(ctx, creatorv1.SetSlots{Caller: r.hub, Instance: list.Items[0].ID, Slots: bad}); err == nil {
			t.Fatalf("%d accepted", bad)
		} else if c, _ := code(err); c != api.CodeInvalidArgument {
			t.Fatalf("%d: %v", bad, err)
		}
	}
}

func TestTopupsAreApprovedByAnOperatorAndCreditedOnce(t *testing.T) {
	r := setup(t)
	ctx := context.Background()
	tp, err := r.api.Topup(ctx, creatorv1.TopupRequest{Caller: r.hub, User: "user:7", Amount: creatorv1.Money{Asset: "TON", Minor: 5_000_000_000}, Method: "card", Reference: "rcpt-1"})
	if err != nil || tp.State != "pending" {
		t.Fatalf("%+v %v", tp, err)
	}
	mine, _ := r.api.Topups(ctx, creatorv1.ForUser{Caller: r.hub, User: "user:7"})
	if len(mine.Items) != 1 {
		t.Fatal("the buyer does not see their request")
	}
	pending, _ := r.api.AdminTopups(ctx, creatorv1.TopupsRequest{Caller: r.hub, PendingOnly: true})
	if len(pending.Items) != 1 {
		t.Fatal("the operator does not see it")
	}
	if _, err := r.api.AdminTopupDecide(ctx, creatorv1.DecideTopup{Caller: r.ads, ID: tp.ID, Approve: true, By: "user:1"}); err == nil {
		t.Fatal("a non-operator approved money")
	}
	done, err := r.api.AdminTopupDecide(ctx, creatorv1.DecideTopup{Caller: r.hub, ID: tp.ID, Approve: true, By: "user:1", Note: "ok"})
	if err != nil || done.State != "approved" || done.DecidedBy != "user:1" {
		t.Fatalf("%+v %v", done, err)
	}
	if len(r.wallet.transfers) != 1 || r.wallet.transfers[0] != "topup:"+itoa(tp.ID) {
		t.Fatalf("transfers: %v", r.wallet.transfers)
	}
	if _, err := r.api.AdminTopupDecide(ctx, creatorv1.DecideTopup{Caller: r.hub, ID: tp.ID, Approve: true, By: "user:1"}); err == nil {
		t.Fatal("decided twice")
	} else if _, reason := code(err); reason != api.ReasonAlreadyDecided {
		t.Fatalf("want already_decided, got %v", err)
	}
	if len(r.wallet.transfers) != 1 {
		t.Fatal("credited twice")
	}

	stats, err := r.api.AdminStats(ctx, creatorv1.AdminRequest{Caller: r.hub})
	if err != nil || stats.Servers != 1 || stats.PendingTopups != 0 {
		t.Fatalf("stats: %+v %v", stats, err)
	}
}

func itoa(n int64) string {
	b, _ := json.Marshal(n)
	return string(b)
}
