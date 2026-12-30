package fleet_test

import (
	"context"
	"io"
	"log/slog"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	agentv1 "github.com/mrjvadi/platform-contracts/agent/v1"
	moneyv1 "github.com/mrjvadi/platform-contracts/money/v1"

	"github.com/mrjvadi/creator/internal/catalog"
	"github.com/mrjvadi/creator/internal/fleet"
	"github.com/mrjvadi/creator/internal/instance"
	"github.com/mrjvadi/creator/internal/placement"
	"github.com/mrjvadi/creator/internal/purchase"
	"github.com/mrjvadi/creator/internal/rollout"
	"github.com/mrjvadi/creator/internal/saga"
	"github.com/mrjvadi/creator/internal/store"
)

var start = time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)

func quiet() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

type okWallet struct{}

func (okWallet) PlaceHold(context.Context, string, string, string, moneyv1.Positive) error {
	return nil
}
func (okWallet) Capture(context.Context, string, string, string, moneyv1.Positive) error { return nil }
func (okWallet) Release(context.Context, string, string) error                           { return nil }

type prov struct {
	mu        sync.Mutex
	teardowns []string
	fail      bool
}

func (p *prov) Provision(context.Context, string, purchase.ProvisionRequest) error { return nil }
func (p *prov) Teardown(_ context.Context, key, server, id string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.fail {
		return context.DeadlineExceeded
	}
	p.teardowns = append(p.teardowns, key+"@"+server+"/"+id)
	return nil
}
func (p *prov) Status(context.Context, string, string) (purchase.Status, error) {
	return purchase.Status{Observed: instance.ObservedRunning, ObservedAt: time.Date(2026, 9, 19, 12, 0, 0, 0, time.UTC)}, nil
}

type rig struct {
	store *store.Store
	fleet *fleet.Fleet
	prov  *prov
	now   time.Time
	inst  instance.Instance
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
	if _, err := pool.Exec(ctx, `truncate instances, subscriptions, purchases, plans, product_versions, products, servers, topups cascade`); err != nil {
		t.Fatal(err)
	}
	s := store.FromPool(pool)
	must := func(err error) {
		if err != nil {
			t.Fatal(err)
		}
	}
	must(s.SaveProduct(ctx, catalog.Product{ID: "prod_1", Slug: "echo", Title: "Echo", CreatedAt: start}))
	must(s.SaveVersion(ctx, catalog.ProductVersion{ID: "ver_1", Product: "prod_1", Version: "1.0.0", ArtifactRef: "r/e@sha256:1", Released: true, CreatedAt: start}))
	must(s.SavePlan(ctx, catalog.Plan{ID: "plan_free", Product: "prod_1", Version: "ver_1", Title: "Free", Free: true, Term: catalog.Term{Days: 30}, Renewable: true, CreatedAt: start}))
	must(s.SaveServer(ctx, placement.Server{ID: "srv_1", Capacity: 10, MemoryFreeMB: 4096, LastSeen: start, Images: []string{"r/e@sha256:1"}}))

	r := &rig{store: s, prov: &prov{}, now: start}
	clock := func() time.Time { return r.now }
	runner, err := saga.New(s, okWallet{}, r.prov, clock, saga.Config{Revenue: "system:revenue"}, quiet())
	must(err)
	r.fleet, err = fleet.New(s, r.prov, clock, quiet())
	must(err)

	offer, err := s.Offer(ctx, "plan_free")
	must(err)
	p, err := purchase.New("buy_1", "user:1", offer, start)
	must(err)
	must(s.Begin(ctx, p))
	for i := 0; i < 3; i++ {
		if _, err := runner.Sweep(ctx, 10); err != nil {
			t.Fatal(err)
		}
	}
	done, err := s.Purchase(ctx, "buy_1")
	must(err)
	if done.State != purchase.StateCompleted {
		t.Fatalf("purchase did not complete: %+v", done)
	}
	r.inst, err = s.Instance(ctx, instance.ID(done.Instance))
	must(err)
	return r
}

func TestAHeartbeatUpdatesTheServerAndTheInstance(t *testing.T) {
	r := setup(t)
	ctx := context.Background()
	r.now = start.Add(time.Hour)
	agentClock := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC) // deliberately far from creator's
	err := r.fleet.Heartbeat(ctx, agentv1.Heartbeat{
		Server: "srv_1", Region: "eu", Capacity: 20, Used: 1, MemoryFreeMB: 2048, Images: []string{"r/e@sha256:1"}, At: agentClock,
		Instances: []agentv1.InstanceStatus{
			{Instance: string(r.inst.ID), Observed: agentv1.ObservedRunning, AdminURL: "http://10.0.0.9:8081", ObservedAt: agentClock},
			{Instance: "inst:stranger", Observed: agentv1.ObservedRunning, ObservedAt: agentClock},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	servers, _ := r.store.Servers(ctx)
	if len(servers) != 1 || servers[0].Capacity != 20 || servers[0].Region != "eu" || !servers[0].LastSeen.Equal(r.now) {
		t.Fatalf("server: %+v (last seen must be creator's clock)", servers[0])
	}
	i, _ := r.store.Instance(ctx, r.inst.ID)
	if i.Observed != instance.ObservedRunning || !i.ObservedAt.Equal(agentClock) || i.AdminURL != "http://10.0.0.9:8081" {
		t.Fatalf("instance: %+v (observed_at must be the agent's clock)", i)
	}

	// An older report does not overwrite a newer one.
	if err := r.fleet.Heartbeat(ctx, agentv1.Heartbeat{Server: "srv_1", At: agentClock,
		Instances: []agentv1.InstanceStatus{{Instance: string(r.inst.ID), Observed: agentv1.ObservedFailed, ObservedAt: agentClock.Add(-time.Minute)}}}); err != nil {
		t.Fatal(err)
	}
	i, _ = r.store.Instance(ctx, r.inst.ID)
	if i.Observed != instance.ObservedRunning {
		t.Fatalf("a stale report won: %+v", i)
	}
	if r.fleet.Heartbeat(ctx, agentv1.Heartbeat{Server: "a.b", At: agentClock}) == nil {
		t.Fatal("a malformed heartbeat was accepted")
	}
}

func TestALapsedSubscriptionIsTornDownOnce(t *testing.T) {
	r := setup(t)
	ctx := context.Background()

	n, err := r.fleet.Reconcile(ctx, 10)
	if err != nil || n != 0 {
		t.Fatalf("active subscription touched: %d %v", n, err)
	}
	r.now = start.Add(40 * 24 * time.Hour) // past the 30-day term and the (zero) grace

	r.prov.fail = true
	if n, err := r.fleet.Reconcile(ctx, 10); err != nil || n != 0 {
		t.Fatalf("counted a failed teardown: %d %v", n, err)
	}
	if i, _ := r.store.Instance(ctx, r.inst.ID); i.Desired != instance.DesiredRunning {
		t.Fatal("marked removed before the teardown succeeded")
	}

	r.prov.fail = false
	if n, err := r.fleet.Reconcile(ctx, 10); err != nil || n != 1 {
		t.Fatalf("reconcile: %d %v", n, err)
	}
	if len(r.prov.teardowns) != 1 || r.prov.teardowns[0] != "sub:"+string(r.inst.Subscription)+":teardown@srv_1/"+string(r.inst.ID) {
		t.Fatalf("teardowns: %v", r.prov.teardowns)
	}
	if i, _ := r.store.Instance(ctx, r.inst.ID); i.Desired != instance.DesiredRemoved {
		t.Fatalf("not marked removed: %+v", i)
	}
	if n, _ := r.fleet.Reconcile(ctx, 10); n != 0 || len(r.prov.teardowns) != 1 {
		t.Fatal("torn down twice")
	}
}

func TestAHeartbeatsImagesEndUpOnTheServerRow(t *testing.T) {
	r := setup(t)
	ctx := context.Background()
	images := []string{"r/e@sha256:1", "r/e@sha256:2"}
	if err := r.fleet.Heartbeat(ctx, agentv1.Heartbeat{
		Server: "srv_1", Capacity: 10, Images: images, At: start,
	}); err != nil {
		t.Fatal(err)
	}
	servers, err := r.store.Servers(ctx)
	if err != nil || len(servers) != 1 {
		t.Fatalf("servers: %v %v", servers, err)
	}
	if got := servers[0].Images; len(got) != 2 || got[0] != images[0] || got[1] != images[1] {
		t.Fatalf("images on the row: %v", got)
	}
}

func TestAHeartbeatsPublicUpstreamEndsUpOnTheInstanceLikeTheAdminURL(t *testing.T) {
	r := setup(t)
	ctx := context.Background()
	at := time.Date(2026, 9, 20, 0, 0, 0, 0, time.UTC)
	report := func(upstream string, when time.Time) {
		t.Helper()
		if err := r.fleet.Heartbeat(ctx, agentv1.Heartbeat{Server: "srv_1", Capacity: 10, At: when,
			Instances: []agentv1.InstanceStatus{{Instance: string(r.inst.ID), Observed: agentv1.ObservedRunning,
				PublicUpstream: upstream, ObservedAt: when}}}); err != nil {
			t.Fatal(err)
		}
	}
	report("http://inst-abc:8082", at)
	if i, _ := r.store.Instance(ctx, r.inst.ID); i.PublicUpstream != "http://inst-abc:8082" {
		t.Fatalf("upstream: %q", i.PublicUpstream)
	}
	// A report without one leaves the known upstream alone.
	report("", at.Add(time.Minute))
	if i, _ := r.store.Instance(ctx, r.inst.ID); i.PublicUpstream != "http://inst-abc:8082" {
		t.Fatalf("upstream cleared by a silent report: %q", i.PublicUpstream)
	}
	// A stale report (not applied) does not write it.
	report("http://inst-old:8082", at.Add(-time.Hour))
	if i, _ := r.store.Instance(ctx, r.inst.ID); i.PublicUpstream != "http://inst-abc:8082" {
		t.Fatalf("a stale report moved the upstream: %q", i.PublicUpstream)
	}
	// A new one replaces it (the container was recreated).
	report("http://inst-new:8082", at.Add(2*time.Minute))
	if i, _ := r.store.Instance(ctx, r.inst.ID); i.PublicUpstream != "http://inst-new:8082" {
		t.Fatalf("upstream not replaced: %q", i.PublicUpstream)
	}
}

// ── upgrades ───────────────────────────────────────────────────────────────

type noAgent struct{}

func (noAgent) Upgrade(context.Context, string, string, string, string, string, int64) error {
	return nil
}
func (noAgent) Job(context.Context, string, string, string, string, string) error { return nil }
func (noAgent) UpgradeStatus(context.Context, string, string) (*agentv1.UpgradeStatus, error) {
	return nil, nil
}

func (r *rig) release2(t *testing.T) {
	t.Helper()
	if err := r.store.SaveVersion(context.Background(), catalog.ProductVersion{ID: "ver_2", Product: "prod_1", Version: "1.1.0",
		ArtifactRef: "r/e@sha256:2", Released: true, CreatedAt: start.Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.store.Pool().Exec(context.Background(), `update servers set images = '{r/e@sha256:1,r/e@sha256:2}'`); err != nil {
		t.Fatal(err)
	}
}

func TestAHeartbeatCarriesTheUpgradeAndTheJobsButNeverMovesTheRunningRelease(t *testing.T) {
	r := setup(t)
	ctx := context.Background()
	r.release2(t)
	pool := r.store.Pool()
	if _, err := pool.Exec(ctx, `update products set migrates = true`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `insert into version_migrations (version_id, server_id, key, state) values ('ver_2', 'srv_1', 'mig:ver_2:srv_1:1', 'running')`); err != nil {
		t.Fatal(err)
	}
	at := start.Add(time.Hour)
	beat := func(up *agentv1.UpgradeStatus, jobs []agentv1.JobStatus) {
		t.Helper()
		err := r.fleet.Heartbeat(ctx, agentv1.Heartbeat{
			Server: "srv_1", Capacity: 10, MemoryFreeMB: 1024, Images: []string{"r/e@sha256:1", "r/e@sha256:2"}, At: at,
			Instances: []agentv1.InstanceStatus{{Instance: string(r.inst.ID), Observed: agentv1.ObservedProvisioning,
				ArtifactRef: "r/e@sha256:2", Upgrade: up, ObservedAt: at}},
			Jobs: jobs,
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	read := func() (key, phase, outcome string) {
		var k, p, o *string
		if err := pool.QueryRow(ctx, `select upgrade_key, upgrade_phase, upgrade_outcome from instances where id = $1`, string(r.inst.ID)).Scan(&k, &p, &o); err != nil {
			t.Fatal(err)
		}
		deref := func(s *string) string {
			if s == nil {
				return ""
			}
			return *s
		}
		return deref(k), deref(p), deref(o)
	}

	beat(&agentv1.UpgradeStatus{Key: "up:x", Target: "r/e@sha256:2", Version: "1.1.0", Phase: agentv1.UpgradeVerifying, StartedAt: at, At: at}, nil)
	if k, p, o := read(); k != "up:x" || p != "verifying" || o != "" {
		t.Fatalf("report = %s/%s/%s", k, p, o)
	}
	// A late, older word from the agent does not undo a newer one.
	beat(&agentv1.UpgradeStatus{Key: "up:x", Target: "r/e@sha256:2", Version: "1.1.0", Phase: agentv1.UpgradeDone, Outcome: agentv1.UpgradeSucceeded, StartedAt: at, At: at.Add(time.Minute)}, nil)
	beat(&agentv1.UpgradeStatus{Key: "up:x", Target: "r/e@sha256:2", Version: "1.1.0", Phase: agentv1.UpgradeVerifying, StartedAt: at, At: at}, nil)
	if _, p, o := read(); p != "done" || o != "succeeded" {
		t.Fatalf("an older report overwrote a newer one: %s/%s", p, o)
	}
	// An inconsistent status (outcome with no done phase) is ignored, not stored.
	beat(&agentv1.UpgradeStatus{Key: "up:y", Target: "t", Phase: agentv1.UpgradeVerifying, Outcome: agentv1.UpgradeSucceeded, At: at.Add(time.Hour)}, nil)
	if k, _, _ := read(); k != "up:x" {
		t.Fatalf("a malformed status was stored: %s", k)
	}
	// What the agent reports does not change what creator records as running:
	// only a successful rollout item does (the reconciler never "fixes" drift).
	var v string
	if err := pool.QueryRow(ctx, `select version_id from instances where id = $1`, string(r.inst.ID)).Scan(&v); err != nil || v != "ver_1" {
		t.Fatalf("version = %s %v", v, err)
	}

	// Job statuses reach version_migrations.
	beat(nil, []agentv1.JobStatus{{Key: "mig:ver_2:srv_1:1", Kind: agentv1.JobMigrate, State: agentv1.JobSucceeded}})
	var state string
	if err := pool.QueryRow(ctx, `select state from version_migrations where key = 'mig:ver_2:srv_1:1'`).Scan(&state); err != nil || state != "succeeded" {
		t.Fatalf("migration = %s %v", state, err)
	}
}

func TestTheReconcilerDoesNotFightAnUpgradeAndATeardownWins(t *testing.T) {
	r := setup(t)
	ctx := context.Background()
	r.release2(t)
	// Fresh agent news so the runner sees a live server.
	if _, err := r.store.Pool().Exec(ctx, `update servers set last_seen = $1`, r.now); err != nil {
		t.Fatal(err)
	}
	if _, err := r.store.StartInstanceRollout(ctx, false, "u1", string(r.inst.ID), "1.1.0", false, "op", r.now); err != nil {
		t.Fatal(err)
	}
	runner, err := rollout.New(r.store, noAgent{}, func() time.Time { return r.now }, rollout.Config{MaxSilence: time.Hour}, quiet())
	if err != nil {
		t.Fatal(err)
	}
	if err := runner.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	item := func() string {
		var s string
		if err := r.store.Pool().QueryRow(ctx, `select state from rollout_items where instance_id = $1`, string(r.inst.ID)).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	if item() != "upgrading" {
		t.Fatalf("item = %s", item())
	}

	// A healthy subscription mid-upgrade: the reconciler leaves everything be.
	n, err := r.fleet.Reconcile(ctx, 10)
	if err != nil || n != 0 || len(r.prov.teardowns) != 0 {
		t.Fatalf("reconcile fought the upgrade: %d %v %v", n, err, r.prov.teardowns)
	}
	if item() != "upgrading" {
		t.Fatalf("item = %s", item())
	}

	// The subscription lapses mid-upgrade: the teardown wins, the item ends.
	r.now = r.now.Add(60 * 24 * time.Hour)
	n, err = r.fleet.Reconcile(ctx, 10)
	if err != nil || n != 1 || len(r.prov.teardowns) != 1 {
		t.Fatalf("lapsed: %d %v %v", n, err, r.prov.teardowns)
	}
	if err := runner.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	var st, reason string
	if err := r.store.Pool().QueryRow(ctx, `select state, reason from rollout_items where instance_id = $1`, string(r.inst.ID)).Scan(&st, &reason); err != nil {
		t.Fatal(err)
	}
	if st != "skipped" || reason != "instance_removed" {
		t.Fatalf("item = %s/%s", st, reason)
	}
}
