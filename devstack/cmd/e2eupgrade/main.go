// e2eupgrade drives the version-upgrade path (agentmanager/UPGRADE.md) on the
// running dev stack: real creatord rollouts over NATS, the real agentd on the
// real Docker engine (through docker-socket-proxy), the real uploaderd migrate
// job. It prints one PASS/FAIL line per scenario and E2E-UPGRADE PASS at the
// end; the exit status is non-zero if any scenario failed.
//
// Scenarios (the renewal path is not tested: renewal no longer changes the
// version, owner decision 2026-11-11):
//
//	a  rollout of one instance to a build with a migration: the job runs once, data survives, -prev is gone
//	b  rollout to three kinds of broken image: rolled back, rollout paused on the first failure, -failed kept stopped
//	c  agentd killed during the health window: the journal finishes it, never two running containers
//	e  manual rollback to the previous release
//	f  a migration that fails: job failed, containers untouched, rollout paused; fix, prepare again, resume
//	g  container rename through docker-socket-proxy
//
// Fixtures: two products ("uptest" for single-instance work, "upfleet" for
// fleet rollouts) sharing the uploader's images, so a fleet rollout never
// touches the instances other tests use. All of it is in creator's database
// and re-runnable; instances are bought once and brought back to 1.0.0 at the
// start of every run.
package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
	moneyv1 "github.com/mrjvadi/platform-contracts/money/v1"
	walletv1 "github.com/mrjvadi/platform-contracts/wallet/v1"
	"github.com/mrjvadi/platform-sdk-go/natsx"
	"github.com/mrjvadi/platform-sdk-go/servicekey"
)

const (
	callerID = "panel"
	oneTON   = int64(1_000_000_000)
	by       = "e2e-upgrade"
	server   = "dev1"
)

func env(k, d string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return d
}

func must(k string) string {
	v := os.Getenv(k)
	if v == "" {
		fmt.Printf("E2E-UPGRADE FAIL: %s is required (run scripts/up.sh and scripts/upgrade-images.sh)\n", k)
		os.Exit(1)
	}
	return v
}

type version struct {
	name, ref string
}

// product is one fixture product: a slug, and the same six releases.
type product struct {
	id, slug, plan string
	ver            map[string]version // by release name
}

type inst struct {
	id, user string
}

type runner struct {
	nc      *natsx.Conn
	pg      *pgx.Conn // creator
	up      *pgx.Conn // uploader, as postgres
	caller  creatorv1.Caller
	wcaller walletv1.Caller
	tcaller walletv1.Caller
	runID   string

	single, fleet *product
	a, c          inst // single-instance scenarios
	p1, p2        inst // fleet scenarios

	oldRef string // the 1.0.0 image id (sha256:...)

	mu         sync.Mutex
	violations []string
}

func idOf(ref string) string { _, id, _ := strings.Cut(ref, "@"); return id }

func main() {
	natsURL := flag.String("nats", env("NATS_URL", "nats://127.0.0.1:54222"), "NATS URL")
	flag.Parse()
	secret := must("SERVICE_HMAC_SECRET")
	r := &runner{
		caller: creatorv1.Caller{ServiceID: callerID, ServiceKey: servicekey.Derive(secret, callerID)},
		runID:  fmt.Sprint(time.Now().Unix()),
	}
	r.wcaller = walletv1.Caller{ServiceID: r.caller.ServiceID, ServiceKey: r.caller.ServiceKey}
	r.tcaller = walletv1.Caller{ServiceID: "creator", ServiceKey: servicekey.Derive(secret, "creator")}
	base := must("ARTIFACT_REF")
	r.oldRef = idOf(base)
	mk := func(id, slug, plan string) *product {
		return &product{id: id, slug: slug, plan: plan, ver: map[string]version{
			"1.0.0": {"1.0.0", base},
			"1.1.0": {"1.1.0", must("NEXT_REF")},
			"1.2.0": {"1.2.0", must("BADMIG_REF")},
			"1.3.0": {"1.3.0", must("PROBE_EXIT78_REF")},
			"1.3.1": {"1.3.1", must("PROBE_NEVER_REF")},
			"1.3.2": {"1.3.2", must("PROBE_DIE_REF")},
		}}
	}
	r.single = mk("prod-uptest", "uptest", "plan-uptest-dev")
	r.fleet = mk("prod-upfleet", "upfleet", "plan-upfleet-dev")

	ctx := context.Background()
	var err error
	if r.pg, err = pgx.Connect(ctx, must("CREATOR_DSN")); err != nil {
		bail("creator database: " + err.Error())
	}
	if r.up, err = pgx.Connect(ctx, must("UPLOADER_DSN")); err != nil {
		bail("uploader database: " + err.Error())
	}
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
	if r.nc, err = natsx.Connect(*natsURL, "devstack-e2e-upgrade", logger, natsx.WithEnvAuth()); err != nil {
		bail("nats: " + err.Error())
	}
	defer r.nc.Close()

	if err := r.setup(ctx); err != nil {
		bail("setup: " + err.Error())
	}

	stop := make(chan struct{})
	done := make(chan struct{})
	go r.watchContainers(stop, done)

	failed := 0
	for _, s := range []struct {
		name string
		fn   func(context.Context) (string, error)
	}{
		{"a rollout with a migration", r.scenarioA},
		{"e manual rollback", r.scenarioE},
		{"b broken images roll back", r.scenarioB},
		{"c agentd killed mid-upgrade", r.scenarioC},
		{"f failing migration", r.scenarioF},
		{"g rename through docker-socket-proxy", r.scenarioG},
	} {
		t0 := time.Now()
		msg, err := s.fn(ctx)
		took := time.Since(t0).Round(time.Second)
		if err != nil {
			failed++
			fmt.Printf("FAIL %s (%s): %v\n", s.name, took, err)
			continue
		}
		fmt.Printf("PASS %s (%s): %s\n", s.name, took, msg)
	}
	close(stop)
	<-done
	r.mu.Lock()
	vs := append([]string(nil), r.violations...)
	r.mu.Unlock()
	if len(vs) > 0 {
		failed++
		fmt.Printf("FAIL no two running containers of one instance (watched all scenarios): %s\n", strings.Join(vs, "; "))
	} else {
		fmt.Println("PASS no two running containers of one instance, at any poll (every 250ms) during the whole run")
	}
	if failed > 0 {
		fmt.Printf("E2E-UPGRADE FAIL: %d failed\n", failed)
		os.Exit(1)
	}
	fmt.Println("E2E-UPGRADE PASS")
}

func bail(msg string) {
	fmt.Println("E2E-UPGRADE FAIL: " + msg)
	os.Exit(1)
}

func say(format string, a ...any) { fmt.Printf("    "+format+"\n", a...) }

// ── docker ─────────────────────────────────────────────────────────────────

func docker(args ...string) (string, error) {
	out, err := exec.Command("docker", args...).CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

type ctr struct {
	ID, Name, ImageID, State string
	ExitCode                 int
}

// containers lists every container (any state) carrying the instance label.
func containers(instance string) ([]ctr, error) {
	ids, err := docker("ps", "-a", "-q", "--no-trunc", "--filter", "label=platform.instance="+instance)
	if err != nil {
		return nil, fmt.Errorf("docker ps: %s", ids)
	}
	if ids == "" {
		return nil, nil
	}
	out, err := docker(append([]string{"inspect", "-f", "{{.Id}}|{{.Name}}|{{.Image}}|{{.State.Status}}|{{.State.ExitCode}}"}, strings.Fields(ids)...)...)
	if err != nil {
		return nil, fmt.Errorf("docker inspect: %s", out)
	}
	var res []ctr
	for _, l := range strings.Split(out, "\n") {
		f := strings.Split(l, "|")
		if len(f) != 5 {
			continue
		}
		c := ctr{ID: f[0], Name: strings.TrimPrefix(f[1], "/"), ImageID: f[2], State: f[3]}
		fmt.Sscan(f[4], &c.ExitCode)
		res = append(res, c)
	}
	sort.Slice(res, func(i, j int) bool { return res[i].Name < res[j].Name })
	return res, nil
}

// roles splits an instance's containers by the name suffix the agent uses.
func roles(cs []ctr) (main *ctr, prev, failed []ctr) {
	for i := range cs {
		switch {
		case strings.HasSuffix(cs[i].Name, "-prev"):
			prev = append(prev, cs[i])
		case strings.HasSuffix(cs[i].Name, "-failed"):
			failed = append(failed, cs[i])
		default:
			main = &cs[i]
		}
	}
	return
}

// watchContainers polls, every 250ms, how many containers of each instance are
// running. The label is on every container the agent makes for an instance
// (main, -prev, -failed), so two running ones is exactly the double-run the
// stop-first order exists to prevent (a bot token cannot be polled twice).
func (r *runner) watchContainers(stop <-chan struct{}, done chan<- struct{}) {
	defer close(done)
	seen := map[string]bool{}
	for {
		select {
		case <-stop:
			return
		case <-time.After(250 * time.Millisecond):
		}
		out, err := docker("ps", "--filter", "label=platform.instance", "--format", `{{.Label "platform.instance"}} {{.Names}}`)
		if err != nil || out == "" {
			continue
		}
		by := map[string][]string{}
		for _, l := range strings.Split(out, "\n") {
			f := strings.Fields(l)
			if len(f) == 2 {
				by[f[0]] = append(by[f[0]], f[1])
			}
		}
		for in, names := range by {
			if len(names) > 1 && !seen[in] {
				seen[in] = true
				r.mu.Lock()
				r.violations = append(r.violations, fmt.Sprintf("%s: %s", in, strings.Join(names, ",")))
				r.mu.Unlock()
			}
		}
	}
}

// ── creator over NATS ──────────────────────────────────────────────────────

func (r *runner) instance(ctx context.Context, i inst) (creatorv1.Instance, error) {
	list, err := natsx.Request[creatorv1.ForUser, creatorv1.InstanceList](ctx, r.nc, creatorv1.SubjInstances, creatorv1.ForUser{Caller: r.caller, User: i.user})
	if err != nil {
		return creatorv1.Instance{}, err
	}
	for _, x := range list.Items {
		if x.ID == i.id {
			return x, nil
		}
	}
	return creatorv1.Instance{}, fmt.Errorf("instance %s not in the list of %s", i.id, i.user)
}

func (r *runner) rollout(ctx context.Context, id string) (creatorv1.RolloutDetail, error) {
	return natsx.Request[creatorv1.RolloutRequest, creatorv1.RolloutDetail](ctx, r.nc, creatorv1.SubjAdminRollout,
		creatorv1.RolloutRequest{Caller: r.caller, Rollout: id, Limit: 100})
}

// waitRollout polls until ok(detail) or the time is up.
func (r *runner) waitRollout(ctx context.Context, id string, d time.Duration, what string, ok func(creatorv1.RolloutDetail) bool) (creatorv1.RolloutDetail, error) {
	end := time.Now().Add(d)
	var last creatorv1.RolloutDetail
	for {
		det, err := r.rollout(ctx, id)
		if err == nil {
			last = det
			if ok(det) {
				return det, nil
			}
		}
		if time.Now().After(end) {
			return last, fmt.Errorf("waiting for %s: rollout %s is %s %+v after %s; items %s", what, id, last.Rollout.State, last.Rollout.Counts, d, itemsText(last))
		}
		time.Sleep(time.Second)
	}
}

func itemsText(d creatorv1.RolloutDetail) string {
	var b []string
	for _, it := range d.Items {
		b = append(b, fmt.Sprintf("%s=%s/%s/%s", it.Instance, it.State, it.Reason, it.Phase))
	}
	return strings.Join(b, " ")
}

func (r *runner) item(d creatorv1.RolloutDetail, instance string) (creatorv1.RolloutItem, bool) {
	for _, it := range d.Items {
		if it.Instance == instance {
			return it, true
		}
	}
	return creatorv1.RolloutItem{}, false
}

func (r *runner) upgrade(ctx context.Context, i inst, to string, downgrade bool) (creatorv1.Rollout, error) {
	return natsx.Request[creatorv1.UpgradeInstance, creatorv1.Rollout](ctx, r.nc, creatorv1.SubjAdminInstanceUpgrade, creatorv1.UpgradeInstance{
		Caller: r.caller, Key: fmt.Sprintf("up-%s-%s-%s-%d", r.runID, i.id, to, time.Now().UnixNano()), Instance: i.id, ToVersion: to, AllowDowngrade: downgrade, By: by})
}

func (r *runner) prepare(ctx context.Context, p *product, v string) error {
	_, err := natsx.Request[creatorv1.PrepareVersion, creatorv1.VersionPrep](ctx, r.nc, creatorv1.SubjAdminVersionPrepare, creatorv1.PrepareVersion{
		Caller: r.caller, Key: fmt.Sprintf("prep-%s-%s-%s-%d", r.runID, p.slug, v, time.Now().UnixNano()), Product: p.slug, Version: v, By: by})
	return err
}

// migrationState reads the server's migration state for a release from creator's own query.
func (r *runner) migrationState(ctx context.Context, p *product, v string) (state, reason string, attempt int, err error) {
	err = r.pg.QueryRow(ctx, `select m.state, coalesce(m.reason, ''), m.attempt from version_migrations m join product_versions pv on pv.id = m.version_id
		where pv.product_id = $1 and pv.version = $2 and m.server_id = $3`, p.id, v, server).Scan(&state, &reason, &attempt)
	if err == pgx.ErrNoRows {
		return "", "", 0, nil
	}
	return
}

func (r *runner) prepareAndWait(ctx context.Context, p *product, v string) error {
	var err error
	for try := 1; try <= 3; try++ {
		if err = r.prepare(ctx, p, v); err != nil {
			return fmt.Errorf("prepare %s %s: %w", p.slug, v, err)
		}
		if err = r.waitMigration(ctx, p, v, "succeeded", 90*time.Second); err == nil {
			return nil
		}
		say("prepare %s %s, try %d: %v", p.slug, v, try, err)
	}
	return err
}

func (r *runner) waitMigration(ctx context.Context, p *product, v, want string, d time.Duration) error {
	end := time.Now().Add(d)
	for {
		st, why, _, err := r.migrationState(ctx, p, v)
		if err == nil && st == want {
			return nil
		}
		if time.Now().After(end) {
			return fmt.Errorf("migration of %s %s on %s is %q (%s), want %q after %s", p.slug, v, server, st, why, want, d)
		}
		time.Sleep(time.Second)
	}
}

// ── setup ──────────────────────────────────────────────────────────────────

func (r *runner) setup(ctx context.Context) error {
	for _, p := range []*product{r.single, r.fleet} {
		if err := r.seedProduct(ctx, p); err != nil {
			return fmt.Errorf("seed %s: %w", p.slug, err)
		}
	}
	buy := func(p *product, n int, name string) (inst, error) {
		user := fmt.Sprintf("user:9000007%02d", n)
		i, err := r.buy(ctx, p, user, n, name)
		if err != nil {
			return i, fmt.Errorf("%s: %w", name, err)
		}
		return i, nil
	}
	var err error
	if r.a, err = buy(r.single, 1, "A"); err != nil {
		return err
	}
	if r.c, err = buy(r.single, 2, "C"); err != nil {
		return err
	}
	if r.p1, err = buy(r.fleet, 3, "P1"); err != nil {
		return err
	}
	if r.p2, err = buy(r.fleet, 4, "P2"); err != nil {
		return err
	}
	// A re-run starts clean: the test migrations are forgotten (so the jobs
	// really run again), and so are creator's records of them.
	for _, q := range []string{
		`drop table if exists e2e_migration_blocker, e2e_upgrade_marker, e2e_after_block`,
		`delete from schema_migrations where version in ('0015_e2e_dev_next', '0016_e2e_blocked')`,
	} {
		if _, err := r.up.Exec(ctx, q); err != nil {
			return err
		}
	}
	// Job containers of an earlier run would answer "duplicate" for the same key.
	for _, prod := range []string{r.single.slug, r.fleet.slug} {
		ids, _ := docker("ps", "-a", "-q", "--filter", "label=platform.job=migrate", "--filter", "label=platform.product="+prod)
		if ids != "" {
			docker(append([]string{"rm", "-f"}, strings.Fields(ids)...)...)
		}
		// A rollout an earlier, interrupted run left open blocks the next fleet rollout.
		for _, st := range []creatorv1.RolloutState{creatorv1.RolloutRunning, creatorv1.RolloutPaused} {
			list, err := natsx.Request[creatorv1.RolloutsRequest, creatorv1.RolloutList](ctx, r.nc, creatorv1.SubjAdminRollouts,
				creatorv1.RolloutsRequest{Caller: r.caller, Product: prod, State: st, Limit: 100})
			if err != nil {
				return err
			}
			for _, ro := range list.Items {
				if _, err := natsx.Request[creatorv1.RolloutAction, creatorv1.Rollout](ctx, r.nc, creatorv1.SubjAdminRolloutAbort,
					creatorv1.RolloutAction{Caller: r.caller, Rollout: ro.ID, By: by, Note: "leftover of an earlier run"}); err != nil {
					return fmt.Errorf("abort leftover rollout %s: %w", ro.ID, err)
				}
				say("aborted leftover %s rollout %s (%s)", ro.Kind, ro.ID, ro.State)
			}
		}
	}
	if _, err := r.pg.Exec(ctx, `delete from version_migrations where version_id in (select id from product_versions where product_id in ($1, $2))`,
		r.single.id, r.fleet.id); err != nil {
		return err
	}

	// From here the products have a schema that changes: a release needs a
	// succeeded migration before it can be released.
	for _, p := range []*product{r.single, r.fleet} {
		if _, err := r.pg.Exec(ctx, `update products set migrates = true where id = $1`, p.id); err != nil {
			return err
		}
		// Prepared releases: 1.1.0 (the real 0015 migration) and the three probe
		// releases. A job the engine could not create in time (a loaded host)
		// is asked for again, as an operator would; that is part of the API.
		for _, v := range []string{"1.1.0", "1.3.0", "1.3.1", "1.3.2"} {
			if err := r.prepareAndWait(ctx, p, v); err != nil {
				return err
			}
			if _, err := r.pg.Exec(ctx, `update product_versions set released = true where product_id = $1 and version = $2`, p.id, v); err != nil {
				return fmt.Errorf("release %s %s: %w", p.slug, v, err)
			}
		}
		// 1.2.0 (the failing-migration build) is released the way an operator
		// could by mistake: with the gate off for one statement. The runner
		// still insists on a succeeded job before it touches an instance.
		for _, q := range []string{
			`update products set migrates = false where id = $1`,
			`update product_versions set released = true where product_id = $1 and version = '1.2.0'`,
			`update products set migrates = true where id = $1`,
		} {
			if _, err := r.pg.Exec(ctx, q, p.id); err != nil {
				return err
			}
		}
	}
	// Every run starts from 1.0.0.
	for _, i := range []inst{r.a, r.c, r.p1, r.p2} {
		if err := r.normalize(ctx, i); err != nil {
			return fmt.Errorf("normalize %s: %w", i.id, err)
		}
	}
	// The data that must survive an upgrade: one code per instance.
	for _, i := range []inst{r.a, r.c, r.p1, r.p2} {
		if _, err := r.up.Exec(ctx, `insert into codes (instance_id, id, slug, title, created_by) values ($1, 'keep', 'keep-'||$2::text, 'survives an upgrade', 1)
			on conflict (instance_id, id) do nothing`, i.id, r.runID); err != nil {
			return fmt.Errorf("insert code: %w", err)
		}
	}
	return nil
}

func (r *runner) seedProduct(ctx context.Context, p *product) error {
	if _, err := r.pg.Exec(ctx, `insert into products (id, slug, title, description) values ($1,$2,$3,'upgrade e2e fixture') on conflict (id) do nothing`,
		p.id, p.slug, "Upgrade test "+p.slug); err != nil {
		return err
	}
	// An earlier run leaves the product with migrates = true; the release gate
	// would then refuse re-pointing a released version at a rebuilt image.
	// setup turns it back on after the versions are seeded.
	if _, err := r.pg.Exec(ctx, `update products set migrates = false where id = $1`, p.id); err != nil {
		return err
	}
	names := make([]string, 0, len(p.ver))
	for n := range p.ver {
		names = append(names, n)
	}
	sort.Strings(names)
	for k, n := range names { // created_at in release order, 1.0.0 oldest
		v := p.ver[n]
		rel := n == "1.0.0"
		if _, err := r.pg.Exec(ctx, `insert into product_versions (id, product_id, version, artifact_ref, released, memory_mb, created_at)
			values ($1,$2,$3,$4,$5,128, timestamptz '2026-01-01' + $6 * interval '1 day')
			on conflict (id) do update set artifact_ref = excluded.artifact_ref`,
			"ver-"+p.slug+"-"+n, p.id, n, v.ref, rel, k); err != nil {
			return fmt.Errorf("version %s: %w", n, err)
		}
	}
	_, err := r.pg.Exec(ctx, `insert into plans (id, product_id, version_id, title, price_minor, price_asset, term_days, renewable, grace_period_days, free)
		values ($1,$2,$3,'upgrade fixture',$4,'TON',3650,true,3,false) on conflict (id) do nothing`, p.plan, p.id, "ver-"+p.slug+"-1.0.0", oneTON)
	return err
}

// buy returns the fixture instance for (product, user), buying it on the first run only.
func (r *runner) buy(ctx context.Context, p *product, user string, n int, name string) (inst, error) {
	party := walletv1.Party{Kind: walletv1.PartyUser, ID: strings.TrimPrefix(user, "user:")}
	_, err := natsx.Request[walletv1.TransferRequest, walletv1.PayReply](ctx, r.nc, walletv1.SubjTransfer, walletv1.TransferRequest{
		Caller: r.tcaller, IdempotencyKey: "e2e-upgrade-topup-" + user,
		From: walletv1.Party{Kind: walletv1.PartySystem, ID: "treasury"}, To: party,
		Amount: moneyv1.MustPositive(moneyv1.AssetTON, 3*oneTON), Reason: "topup"})
	if err != nil {
		return inst{}, fmt.Errorf("topup: %w", err)
	}
	pur, err := natsx.Request[creatorv1.PurchaseRequest, creatorv1.Purchase](ctx, r.nc, creatorv1.SubjPurchase, creatorv1.PurchaseRequest{
		Caller: r.caller, User: user, Plan: p.plan, Title: "upgrade e2e " + name, Username: fmt.Sprintf("upgrade_e2e_%d_bot", n),
		Settings: []byte(fmt.Sprintf(`{"bot_token":"77700%02d:upgrade-e2e-fake"}`, n)), Key: "e2e-upgrade-purchase-" + p.slug + "-" + user})
	if err != nil {
		return inst{}, fmt.Errorf("purchase: %w", err)
	}
	end := time.Now().Add(4 * time.Minute)
	for {
		list, err := natsx.Request[creatorv1.ForUser, creatorv1.PurchaseList](ctx, r.nc, creatorv1.SubjPurchases, creatorv1.ForUser{Caller: r.caller, User: user})
		if err != nil {
			return inst{}, err
		}
		for _, x := range list.Items {
			if x.ID != pur.ID {
				continue
			}
			if x.State == "failed" || x.State == "refused" {
				return inst{}, fmt.Errorf("purchase %s: %s", x.State, x.Failure)
			}
			if x.State == "completed" {
				i := inst{id: x.Instance, user: user}
				return i, r.waitRunning(ctx, i, 3*time.Minute)
			}
		}
		if time.Now().After(end) {
			return inst{}, fmt.Errorf("purchase %s not completed after 4m", pur.ID)
		}
		time.Sleep(2 * time.Second)
	}
}

func (r *runner) waitRunning(ctx context.Context, i inst, d time.Duration) error {
	end := time.Now().Add(d)
	var last creatorv1.Instance
	for {
		x, err := r.instance(ctx, i)
		if err == nil {
			last = x
			if x.Observed == "running" {
				return nil
			}
		}
		if time.Now().After(end) {
			return fmt.Errorf("instance %s is observed=%s health=%s after %s", i.id, last.Observed, last.Health, d)
		}
		time.Sleep(2 * time.Second)
	}
}

// normalize brings an instance back to 1.0.0 (a hot-fix style downgrade).
func (r *runner) normalize(ctx context.Context, i inst) error {
	for attempt := 0; attempt < 3; attempt++ {
		x, err := r.instance(ctx, i)
		if err != nil {
			return err
		}
		if x.Version == "1.0.0" && x.Observed == "running" && (x.Upgrade == nil || x.Upgrade.State != creatorv1.ItemUpgrading) {
			return nil
		}
		if x.Version != "1.0.0" {
			ro, err := r.upgrade(ctx, i, "1.0.0", true)
			if err != nil {
				return err
			}
			if _, err := r.waitRollout(ctx, ro.ID, 4*time.Minute, "normalize", func(d creatorv1.RolloutDetail) bool { return d.Rollout.State.Finished() }); err != nil {
				return err
			}
		}
		if err := r.waitRunning(ctx, i, 2*time.Minute); err != nil {
			return err
		}
	}
	return fmt.Errorf("could not bring %s back to 1.0.0", i.id)
}
