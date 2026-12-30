package rollout_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	agentv1 "github.com/mrjvadi/platform-contracts/agent/v1"
	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
	"github.com/mrjvadi/platform-sdk-go/botkit"
	"github.com/mrjvadi/platform-sdk-go/tg"

	"github.com/mrjvadi/creator/internal/catalog"
	"github.com/mrjvadi/creator/internal/notify"
	"github.com/mrjvadi/creator/internal/rollout"
	"github.com/mrjvadi/creator/internal/store"
)

// These run against a real Postgres (the partial unique indexes, the guarded
// updates and the claim-before-send are what is being tested) with a fake
// agent. The agent's side of an upgrade is played by the test writing the
// instance's upgrade report, exactly what a heartbeat does.
//
//	CREATOR_TEST_DSN='postgres://.../creator_test' go test ./internal/rollout/

var t0 = time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *clock) Add(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

type upCall struct{ Server, Key, Instance, Artifact, Version string }

// fakeAgent records what creator sends, and can misbehave.
type fakeAgent struct {
	mu        sync.Mutex
	ups       []upCall
	jobs      []string
	upErr     error // returned by Upgrade
	jobErr    error
	status    *agentv1.UpgradeStatus
	statusErr error
	// beforeSend runs inside Upgrade, to look at the database at the moment
	// the command leaves.
	beforeSend func(upCall)
}

func (a *fakeAgent) Upgrade(_ context.Context, server, key, inst, artifact, version string, _ int64) error {
	a.mu.Lock()
	c := upCall{server, key, inst, artifact, version}
	hook := a.beforeSend
	err := a.upErr
	a.mu.Unlock()
	if hook != nil {
		hook(c)
	}
	a.mu.Lock()
	a.ups = append(a.ups, c)
	a.mu.Unlock()
	return err
}

func (a *fakeAgent) Job(_ context.Context, server, key, product, version, artifact string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.jobs = append(a.jobs, server+"|"+key)
	return a.jobErr
}

func (a *fakeAgent) UpgradeStatus(context.Context, string, string) (*agentv1.UpgradeStatus, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.status, a.statusErr
}

func (a *fakeAgent) calls() []upCall {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]upCall(nil), a.ups...)
}

type env struct {
	t    *testing.T
	s    *store.Store
	pool *pgxpool.Pool
	clk  *clock
	ag   *fakeAgent
	r    *rollout.Runner
	n    int
	seq  int
}

func quiet() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func newEnv(t *testing.T, migrates bool) *env {
	t.Helper()
	dsn := os.Getenv("CREATOR_TEST_DSN")
	if dsn == "" {
		t.Skip("CREATOR_TEST_DSN is not set")
	}
	ctx := context.Background()
	lock, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect for lock: %v", err)
	}
	if _, err := lock.Exec(ctx, `select pg_advisory_lock(hashtext('creator-tests'))`); err != nil {
		t.Fatalf("lock: %v", err)
	}
	t.Cleanup(func() { _ = lock.Close(ctx) })
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if _, err := pool.Exec(ctx, `truncate instances, subscriptions, purchases, plans, product_versions, products, servers, topups cascade`); err != nil {
		t.Fatalf("reset: %v", err)
	}
	e := &env{t: t, s: store.FromPool(pool), pool: pool, clk: &clock{t: t0}, ag: &fakeAgent{}}
	e.exec(`insert into products (id, slug, title, migrates) values ('prod_up', 'uploader', 'Uploader', $1)`, migrates)
	for i, v := range []string{"1.0.0", "1.1.0", "1.2.0"} {
		e.exec(`insert into product_versions (id, product_id, version, artifact_ref, released, created_at)
		        values ($1, 'prod_up', $2, $3, true, $4)`,
			fmt.Sprintf("ver_%d", i+1), v, fmt.Sprintf("reg/up@sha256:a%d", i+1), t0.Add(time.Duration(i)*time.Hour))
	}
	e.exec(`insert into plans (id, product_id, version_id, title, price_minor, price_asset, term_days, grace_period_days)
	        values ('plan_up', 'prod_up', 'ver_1', 'Monthly', 5000000000, 'TON', 30, 3)`)
	for _, srv := range []string{"srv_a", "srv_b"} {
		e.exec(`insert into servers (id, capacity, memory_free_mb, last_seen, images) values ($1, 100, 8192, $2, $3)`,
			srv, t0, []string{"reg/up@sha256:a1", "reg/up@sha256:a2", "reg/up@sha256:a3"})
	}
	e.r, err = rollout.New(e.s, e.ag, e.clk.Now, rollout.Config{MaxSilence: time.Minute}, quiet())
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func (e *env) exec(sql string, args ...any) {
	e.t.Helper()
	if _, err := e.pool.Exec(context.Background(), sql, args...); err != nil {
		e.t.Fatalf("%s: %v", strings.Fields(sql)[0], err)
	}
}

func (e *env) scalar(sql string, args ...any) string {
	e.t.Helper()
	var v *string
	if err := e.pool.QueryRow(context.Background(), `select (`+sql+`)::text`, args...).Scan(&v); err != nil {
		e.t.Fatalf("%s: %v", sql, err)
	}
	if v == nil {
		return ""
	}
	return *v
}

// add makes an instance (running, healthy) on a server, with its subscription.
func (e *env) add(id, version, server string) string {
	e.t.Helper()
	e.n++
	sub := "sub:" + id
	e.exec(`insert into subscriptions (id, user_id, plan_id, version_id, started_at, expires_at, grace_until)
	        values ($1, $2, 'plan_up', $3, $4, $5, $6)`,
		sub, fmt.Sprintf("user:%d", 1000+e.n), version, t0.Add(-24*time.Hour), t0.Add(20*24*time.Hour), t0.Add(23*24*time.Hour))
	e.exec(`insert into instances (id, subscription_id, product_id, version_id, server_id, desired, observed, observed_at, title, username)
	        values ($1, $2, 'prod_up', $3, $4, 'running', 'running', $5, $6, $7)`,
		id, sub, version, server, t0, "Bot "+id, "bot_"+id)
	return id
}

// beat is a heartbeat's effect on the server row: it is alive now.
func (e *env) beat() {
	e.exec(`update servers set last_seen = $1`, e.clk.Now())
}

func (e *env) tick() {
	e.t.Helper()
	e.beat()
	if err := e.r.Tick(context.Background()); err != nil {
		e.t.Fatalf("tick: %v", err)
	}
}

// tickNoBeat ticks without refreshing the servers' last_seen.
func (e *env) tickNoBeat() {
	e.t.Helper()
	if err := e.r.Tick(context.Background()); err != nil {
		e.t.Fatalf("tick: %v", err)
	}
}

func (e *env) fleet(key, to string, batch int) creatorv1.Rollout {
	e.t.Helper()
	r, err := e.startFleet(key, to, batch)
	if err != nil {
		e.t.Fatalf("start fleet: %v", err)
	}
	return r
}

// security marks a release security, as the operator would, but puts the
// product's security floor back where it was: most tests here are about the
// runner and move bots down as well as up, which a real floor would forbid
// (the floor has its own tests).
func (e *env) security(version string) {
	e.t.Helper()
	e.exec(`update product_versions set security = true where product_id = 'prod_up' and version = $1`, version)
	e.exec(`update products set security_floor_version_id = null where id = 'prod_up'`)
}

func (e *env) startFleet(key, to string, batch int) (creatorv1.Rollout, error) {
	e.security(to)
	return e.s.StartFleetRollout(context.Background(), creatorv1.StartRollout{
		Key: key, Product: "uploader", ToVersion: to, BatchSize: batch, IncludeGrace: true, By: "op1",
	}, e.clk.Now())
}

// report plays the agent: its latest word about an instance's upgrade.
func (e *env) report(inst, key string, phase agentv1.UpgradePhase, outcome agentv1.UpgradeOutcome, reason string) {
	e.t.Helper()
	e.seq++
	err := e.s.ReportUpgrade(context.Background(), inst, agentv1.UpgradeStatus{
		Key: key, Target: "reg/up@sha256:x", Version: "x", Phase: phase, Outcome: outcome, Reason: reason,
		StartedAt: e.clk.Now(), At: e.clk.Now().Add(time.Duration(e.seq) * time.Millisecond),
	})
	if err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) key(inst string) string {
	return e.scalar(`select agent_key from rollout_items where instance_id = $1 and state = 'upgrading'`, inst)
}

func (e *env) version(inst string) string {
	return e.scalar(`select version_id from instances where id = $1`, inst)
}

func (e *env) item(inst, rollout string) (state, reason string) {
	return e.scalar(`select state from rollout_items where instance_id = $1 and rollout_id = $2`, inst, rollout),
		e.scalar(`select coalesce(reason, '') from rollout_items where instance_id = $1 and rollout_id = $2`, inst, rollout)
}

func reasonOf(err error) string {
	var r store.Refusal
	if errors.As(err, &r) {
		return r.Reason
	}
	return "(not a refusal: " + fmt.Sprint(err) + ")"
}

// ── claim before send, re-send with the same key ───────────────────────────

func TestAnItemIsClaimedInTheDatabaseBeforeTheCommandLeaves(t *testing.T) {
	e := newEnv(t, false)
	e.add("inst:a", "ver_1", "srv_a")
	ro := e.fleet("k1", "1.1.0", 1)

	var seen string
	e.ag.beforeSend = func(c upCall) {
		// At the instant the command leaves, the database already says so.
		seen = e.scalar(`select state || '|' || agent_key from rollout_items where instance_id = $1`, c.Instance)
	}
	e.tick()
	calls := e.ag.calls()
	if len(calls) != 1 {
		t.Fatalf("calls = %+v", calls)
	}
	item := ro.ID + ":000001"
	if want := "up:" + item; calls[0].Key != want || seen != "upgrading|"+want {
		t.Fatalf("key = %q, db at send time = %q, want key %q claimed", calls[0].Key, seen, want)
	}
	if calls[0].Artifact != "reg/up@sha256:a2" || calls[0].Version != "1.1.0" || calls[0].Server != "srv_a" {
		t.Fatalf("command = %+v", calls[0])
	}

	// Inside the resend window nothing more is sent...
	e.clk.Add(20 * time.Second)
	e.tick()
	if n := len(e.ag.calls()); n != 1 {
		t.Fatalf("re-sent after 20s: %d calls", n)
	}
	// ...past it the SAME key is sent again.
	e.clk.Add(15 * time.Second)
	e.tick()
	calls = e.ag.calls()
	if len(calls) != 2 || calls[1].Key != calls[0].Key {
		t.Fatalf("calls = %+v", calls)
	}
	if got := e.scalar(`select attempt from rollout_items where id = $1`, item); got != "2" {
		t.Fatalf("attempt = %s", got)
	}

	// While it is only an upgrade in flight, the running release is unchanged.
	e.report("inst:a", calls[0].Key, agentv1.UpgradeVerifying, "", "")
	e.tick()
	if v := e.version("inst:a"); v != "ver_1" {
		t.Fatalf("an upgrade in flight moved the running release to %s", v)
	}
	if ph := e.scalar(`select phase from rollout_items where id = $1`, item); ph != "verifying" {
		t.Fatalf("phase = %q", ph)
	}

	e.report("inst:a", calls[0].Key, agentv1.UpgradeDone, agentv1.UpgradeSucceeded, "")
	e.tick()
	if v := e.version("inst:a"); v != "ver_2" {
		t.Fatalf("version after success = %s", v)
	}
	if p := e.scalar(`select prev_version_id from instances where id = 'inst:a'`); p != "ver_1" {
		t.Fatalf("prev = %s", p)
	}
	if st := e.scalar(`select state from rollouts where id = $1`, ro.ID); st != "completed" {
		t.Fatalf("rollout = %s", st)
	}
	// Nothing more is ever sent for a finished item.
	e.clk.Add(time.Hour)
	e.tick()
	if n := len(e.ag.calls()); n != 2 {
		t.Fatalf("sent after done: %d", n)
	}
}

func TestACrashBetweenClaimAndSendIsRepairedWithTheSameKey(t *testing.T) {
	e := newEnv(t, false)
	e.add("inst:a", "ver_1", "srv_a")
	e.fleet("k1", "1.1.0", 1)

	// creatord claims the item and dies before sending: the claim is all
	// there is.
	e.beat()
	claims, err := e.s.AdvanceRollout(context.Background(), store.RolloutID("fleet:k1"), e.clk.Now(),
		func(c store.Candidate) store.Decision { return e.r.Decide(e.clk.Now(), c) })
	if err != nil || len(claims) != 1 {
		t.Fatalf("claim: %v %v", claims, err)
	}
	if n := len(e.ag.calls()); n != 0 {
		t.Fatalf("sent %d", n)
	}

	// A new creatord (a new runner) picks it up from the database.
	r2, err := rollout.New(e.s, e.ag, e.clk.Now, rollout.Config{MaxSilence: time.Minute}, quiet())
	if err != nil {
		t.Fatal(err)
	}
	e.clk.Add(5 * time.Second)
	e.beat()
	if err := r2.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	if n := len(e.ag.calls()); n != 0 {
		t.Fatalf("sent inside the resend window: %d", n)
	}
	e.clk.Add(30 * time.Second)
	e.beat()
	if err := r2.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	calls := e.ag.calls()
	if len(calls) != 1 || calls[0].Key != claims[0].AgentKey {
		t.Fatalf("the new runner should send the claimed key %q, sent %+v", claims[0].AgentKey, calls)
	}
}

func TestACommandThatCouldNotBeDeliveredIsSentAgain(t *testing.T) {
	e := newEnv(t, false)
	e.add("inst:a", "ver_1", "srv_a")
	e.fleet("k1", "1.1.0", 1)
	e.ag.upErr = errorsv1.New(errorsv1.CodeUnavailable, "nobody is serving")
	e.tick()
	if n := len(e.ag.calls()); n != 1 {
		t.Fatalf("calls = %d", n)
	}
	if st := e.scalar(`select state from rollout_items where instance_id = 'inst:a'`); st != "upgrading" {
		t.Fatalf("a transport failure ended the item: %s", st)
	}
	e.ag.upErr = nil
	e.clk.Add(31 * time.Second)
	e.tick()
	calls := e.ag.calls()
	if len(calls) != 2 || calls[0].Key != calls[1].Key {
		t.Fatalf("calls = %+v", calls)
	}
}

func TestAnAgentRefusalFailsTheItemAndPausesTheRollout(t *testing.T) {
	e := newEnv(t, false)
	e.add("inst:a", "ver_1", "srv_a")
	e.add("inst:b", "ver_1", "srv_a")
	ro := e.fleet("k1", "1.1.0", 1)
	e.ag.upErr = errorsv1.New(errorsv1.CodeFailedPrecondition, "no").WithReason(agentv1.ReasonImageNotAllowed)
	e.tick()
	st, reason := e.item("inst:a", ro.ID)
	if st != "failed" || reason != creatorv1.ItemReasonRefused {
		t.Fatalf("item = %s/%s", st, reason)
	}
	got, _ := e.s.Rollout(context.Background(), ro.ID)
	if got.State != creatorv1.RolloutPaused || got.PausedBy != creatorv1.PausedByFailure || !strings.Contains(got.PauseNote, "image_not_allowed") {
		t.Fatalf("rollout = %+v", got)
	}
}

// ── failure policy, resume, abort ──────────────────────────────────────────

func TestTheFirstFailurePausesTheRolloutAndResumeContinues(t *testing.T) {
	e := newEnv(t, false)
	for _, id := range []string{"inst:a", "inst:b", "inst:c"} {
		e.add(id, "ver_1", "srv_a")
	}
	ro := e.fleet("k1", "1.1.0", 1)
	ctx := context.Background()

	e.tick()
	if n := len(e.ag.calls()); n != 1 {
		t.Fatalf("batch of 1 started %d", n)
	}
	first := e.ag.calls()[0]
	e.report(first.Instance, first.Key, agentv1.UpgradeDone, agentv1.UpgradeRolledBack, agentv1.UpgradeReasonUnhealthy)
	e.tick()

	got, _ := e.s.Rollout(ctx, ro.ID)
	if got.State != creatorv1.RolloutPaused || got.PausedBy != creatorv1.PausedByFailure {
		t.Fatalf("rollout after the first failure = %+v", got)
	}
	if !strings.Contains(got.PauseNote, first.Instance) || !strings.Contains(got.PauseNote, "unhealthy") {
		t.Fatalf("pause note = %q", got.PauseNote)
	}
	if st, reason := e.item(first.Instance, ro.ID); st != "rolled_back" || reason != "unhealthy" {
		t.Fatalf("item = %s/%s", st, reason)
	}
	if v := e.version(first.Instance); v != "ver_1" {
		t.Fatalf("a rolled-back instance must keep its release: %s", v)
	}
	// Paused: nothing else starts, however many passes.
	e.tick()
	e.tick()
	if n := len(e.ag.calls()); n != 1 {
		t.Fatalf("a paused rollout started more: %d", n)
	}

	// The operator has looked: resume.
	if _, err := e.s.ActOnRollout(ctx, ro.ID, store.ActionResume, "op1", "", e.clk.Now()); err != nil {
		t.Fatal(err)
	}
	e.tick()
	if n := len(e.ag.calls()); n != 2 {
		t.Fatalf("after resume %d commands", n)
	}
	second := e.ag.calls()[1]
	if second.Instance == first.Instance {
		t.Fatal("the failed instance was tried again by the same rollout")
	}

	// Pause by hand, then idempotence and the refusals.
	if r, err := e.s.ActOnRollout(ctx, ro.ID, store.ActionPause, "op1", "lunch", e.clk.Now()); err != nil || r.PausedBy != creatorv1.PausedByOperator {
		t.Fatalf("pause: %+v %v", r, err)
	}
	if r, err := e.s.ActOnRollout(ctx, ro.ID, store.ActionPause, "op1", "", e.clk.Now()); err != nil || r.State != creatorv1.RolloutPaused {
		t.Fatalf("pausing a paused rollout: %+v %v", r, err)
	}
	// The item in flight still finishes under a pause; nothing new starts.
	e.report(second.Instance, second.Key, agentv1.UpgradeDone, agentv1.UpgradeSucceeded, "")
	e.tick()
	if v := e.version(second.Instance); v != "ver_2" {
		t.Fatalf("version = %s", v)
	}
	if n := len(e.ag.calls()); n != 2 {
		t.Fatalf("a paused rollout started more: %d", n)
	}
	if _, err := e.s.ActOnRollout(ctx, ro.ID, store.ActionResume, "op1", "", e.clk.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.ActOnRollout(ctx, ro.ID, store.ActionResume, "op1", "", e.clk.Now()); reasonOf(err) != creatorv1.ReasonRolloutNotPaused {
		t.Fatalf("resume of a running rollout: %v", err)
	}
	e.tick()
	third := e.ag.calls()[2]
	e.report(third.Instance, third.Key, agentv1.UpgradeDone, agentv1.UpgradeSucceeded, "")
	e.tick()
	// All items final, one rolled back: the rollout stops, not completes.
	got, _ = e.s.Rollout(ctx, ro.ID)
	if got.State != creatorv1.RolloutStopped || got.FinishedAt.IsZero() || got.Counts.RolledBack != 1 || got.Counts.Done != 2 {
		t.Fatalf("final = %+v", got)
	}
	if _, err := e.s.ActOnRollout(ctx, ro.ID, store.ActionPause, "op1", "", e.clk.Now()); reasonOf(err) != creatorv1.ReasonRolloutFinished {
		t.Fatalf("pause of a finished rollout: %v", err)
	}
}

func TestAbortSkipsThePendingAndLetsTheUpgradingFinish(t *testing.T) {
	e := newEnv(t, false)
	for _, id := range []string{"inst:a", "inst:b", "inst:c"} {
		e.add(id, "ver_1", "srv_a")
	}
	ro := e.fleet("k1", "1.1.0", 1)
	ctx := context.Background()
	e.tick()
	first := e.ag.calls()[0]

	got, err := e.s.ActOnRollout(ctx, ro.ID, store.ActionAbort, "op1", "wrong build", e.clk.Now())
	if err != nil || got.State != creatorv1.RolloutAborted || got.Counts.Skipped != 2 || got.Counts.Upgrading != 1 {
		t.Fatalf("abort: %+v %v", got, err)
	}
	if again, err := e.s.ActOnRollout(ctx, ro.ID, store.ActionAbort, "op1", "", e.clk.Now()); err != nil || again.State != creatorv1.RolloutAborted {
		t.Fatalf("abort twice: %+v %v", again, err)
	}
	if _, err := e.s.ActOnRollout(ctx, ro.ID, store.ActionResume, "op1", "", e.clk.Now()); reasonOf(err) != creatorv1.ReasonRolloutFinished {
		t.Fatalf("resume of an aborted rollout: %v", err)
	}
	// The upgrade in flight is not cut short: it ends as the agent says.
	e.report(first.Instance, first.Key, agentv1.UpgradeDone, agentv1.UpgradeSucceeded, "")
	e.tick()
	if v := e.version(first.Instance); v != "ver_2" {
		t.Fatalf("version = %s", v)
	}
	if n := len(e.ag.calls()); n != 1 {
		t.Fatalf("an aborted rollout started more: %d", n)
	}
	got, _ = e.s.Rollout(ctx, ro.ID)
	if got.State != creatorv1.RolloutAborted || got.Counts.Done != 1 || got.Counts.Pending != 0 {
		t.Fatalf("final = %+v", got)
	}
	if reason := func() string { _, r := e.item("inst:c", ro.ID); return r }(); reason != creatorv1.ItemReasonAborted {
		t.Fatalf("reason = %s", reason)
	}
}

// ── a single upgrade during a fleet rollout ────────────────────────────────

func TestASingleUpgradeRunsAlongsideAFleetRollout(t *testing.T) {
	e := newEnv(t, false)
	for _, id := range []string{"inst:a", "inst:b", "inst:c"} {
		e.add(id, "ver_1", "srv_a")
	}
	fleetRO := e.fleet("k1", "1.1.0", 1)
	ctx := context.Background()
	e.tick() // the fleet starts inst:a

	if _, err := e.startFleet("k2", "1.2.0", 1); reasonOf(err) != creatorv1.ReasonRolloutActive {
		t.Fatalf("a second fleet rollout of the product: %v", err)
	}
	// inst:a is upgrading: a single upgrade of it is refused...
	_, err := e.s.StartInstanceRollout(ctx, false, "s1", "inst:a", "1.2.0", false, "op1", e.clk.Now())
	if reasonOf(err) != creatorv1.ReasonInstanceUpgrading {
		t.Fatalf("single upgrade of an instance in flight: %v", err)
	}
	// ...inst:c is free, and the single rollout is allowed beside the fleet.
	single, err := e.s.StartInstanceRollout(ctx, false, "s2", "inst:c", "1.1.0", false, "op1", e.clk.Now())
	if err != nil || single.Kind != creatorv1.RolloutSingle {
		t.Fatalf("single: %+v %v", single, err)
	}
	// The same key again is the same rollout.
	if again, err := e.s.StartInstanceRollout(ctx, false, "s2", "inst:c", "1.1.0", false, "op1", e.clk.Now()); err != nil || again.ID != single.ID {
		t.Fatalf("repeat: %+v %v", again, err)
	}
	e.tick()
	if n := len(e.ag.calls()); n != 2 {
		t.Fatalf("expected the fleet's and the single's command: %+v", e.ag.calls())
	}
	if e.key("inst:a") == "" || e.key("inst:c") == "" {
		t.Fatal("both should be upgrading at once")
	}
	for _, c := range e.ag.calls() {
		e.report(c.Instance, c.Key, agentv1.UpgradeDone, agentv1.UpgradeSucceeded, "")
	}
	e.tick()
	// The fleet moves on to inst:b; its item for inst:c (already moved by the
	// single upgrade) becomes already_current instead of upgrading twice.
	e.tick()
	calls := e.ag.calls()
	if len(calls) != 3 || calls[2].Instance != "inst:b" {
		t.Fatalf("calls = %+v", calls)
	}
	e.report("inst:b", calls[2].Key, agentv1.UpgradeDone, agentv1.UpgradeSucceeded, "")
	e.tick()
	e.tick()
	if st, reason := e.item("inst:c", fleetRO.ID); st != "skipped" || reason != creatorv1.ItemReasonAlreadyCurrent {
		t.Fatalf("the fleet's item for inst:c = %s/%s", st, reason)
	}
	got, _ := e.s.Rollout(ctx, fleetRO.ID)
	if got.State != creatorv1.RolloutCompleted {
		t.Fatalf("fleet = %+v", got)
	}
}

// ── manual rollback ────────────────────────────────────────────────────────

func TestManualRollbackReturnsToThePreviousReleaseAndTellsNobody(t *testing.T) {
	e := newEnv(t, false)
	e.add("inst:a", "ver_1", "srv_a")
	ctx := context.Background()

	if _, err := e.s.StartInstanceRollout(ctx, true, "r0", "inst:a", "", false, "op1", e.clk.Now()); reasonOf(err) != creatorv1.ReasonNoPreviousVersion {
		t.Fatalf("rollback of an instance never upgraded: %v", err)
	}
	if _, err := e.s.StartInstanceRollout(ctx, false, "u1", "inst:a", "1.1.0", false, "op1", e.clk.Now()); err != nil {
		t.Fatal(err)
	}
	e.tick()
	c := e.ag.calls()[0]
	if _, err := e.s.StartInstanceRollout(ctx, true, "r1", "inst:a", "", false, "op1", e.clk.Now()); reasonOf(err) != creatorv1.ReasonInstanceUpgrading {
		t.Fatalf("rollback during an upgrade: %v", err)
	}
	e.report("inst:a", c.Key, agentv1.UpgradeDone, agentv1.UpgradeSucceeded, "")
	e.tick()

	ro, err := e.s.StartInstanceRollout(ctx, true, "r1", "inst:a", "", false, "op1", e.clk.Now())
	if err != nil || ro.Kind != creatorv1.RolloutRollback || ro.ToVersion != "1.0.0" {
		t.Fatalf("rollback: %+v %v", ro, err)
	}
	e.tick()
	calls := e.ag.calls()
	if len(calls) != 2 || calls[1].Artifact != "reg/up@sha256:a1" {
		t.Fatalf("calls = %+v", calls)
	}
	e.report("inst:a", calls[1].Key, agentv1.UpgradeDone, agentv1.UpgradeSucceeded, "")
	e.tick()
	if v := e.version("inst:a"); v != "ver_1" {
		t.Fatalf("version = %s", v)
	}
	if p := e.scalar(`select prev_version_id from instances where id = 'inst:a'`); p != "ver_2" {
		t.Fatalf("prev = %s (a rollback can be rolled back)", p)
	}
	if st := e.scalar(`select state from rollouts where id = $1`, ro.ID); st != "completed" {
		t.Fatalf("rollout = %s", st)
	}

	// Only the real upgrade is announced to the customer.
	send := &fakeSender{}
	sw, err := notify.NewUpgradeSweeper(notify.UpgradePG{Pool: e.pool}, send, e.clk.Now, notify.UpgradeConfig{Pace: time.Millisecond}, quiet())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sw.Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	if len(send.texts) != 1 || !strings.Contains(send.texts[0], "1.1.0") {
		t.Fatalf("notices = %v", send.texts)
	}
}

// ── the rollback floor ─────────────────────────────────────────────────────

func TestRollbackFloorClosesTheWayBackOnceTheMigrationRan(t *testing.T) {
	e := newEnv(t, true)
	e.add("inst:a", "ver_3", "srv_a")
	ctx := context.Background()
	// 1.2.0 dropped a column that 1.0.0 needs: its floor is 1.1.0.
	e.exec(`update product_versions set rollback_floor_version_id = 'ver_2' where id = 'ver_3'`)

	// Before its migration has run anywhere, the way back is open.
	if _, err := e.s.StartInstanceRollout(ctx, false, "d0", "inst:a", "1.0.0", true, "op1", e.clk.Now()); err != nil {
		t.Fatalf("floor applies only after the migration ran: %v", err)
	}
	e.exec(`delete from rollout_items; delete from rollouts`)

	e.exec(`insert into version_migrations (version_id, server_id, key, state, finished_at)
	        values ('ver_3', 'srv_a', 'mig:ver_3:srv_a:1', 'succeeded', $1)`, t0)
	_, err := e.s.StartInstanceRollout(ctx, false, "d1", "inst:a", "1.0.0", true, "op1", e.clk.Now())
	if reasonOf(err) != creatorv1.ReasonRollbackFloor {
		t.Fatalf("below the floor: %v", err)
	}
	if _, err := e.startFleet("f1", "1.0.0", 1); err == nil {
		// a fleet rollout only moves instances up; the only instance runs 1.2.0.
		t.Fatal("expected a refusal")
	}
	_, err = e.s.StartFleetRollout(ctx, creatorv1.StartRollout{Key: "f2", Product: "uploader", ToVersion: "1.0.0", AllowDowngrade: true, By: "op1"}, e.clk.Now())
	if reasonOf(err) != creatorv1.ReasonDowngradeRefused {
		t.Fatalf("a fleet rollout must never move down, whatever the flag: %v", err)
	}
	// The floor itself is reachable.
	if _, err := e.s.StartInstanceRollout(ctx, false, "d2", "inst:a", "1.1.0", true, "op1", e.clk.Now()); err != nil {
		t.Fatalf("to the floor: %v", err)
	}
}

func TestUpgradeRefusals(t *testing.T) {
	e := newEnv(t, false)
	e.add("inst:a", "ver_2", "srv_a")
	e.exec(`insert into product_versions (id, product_id, version, artifact_ref, released, created_at)
	        values ('ver_draft', 'prod_up', '9.0.0', 'reg/up@sha256:d', false, $1)`, t0.Add(10*time.Hour))
	e.exec(`insert into products (id, slug, title) values ('prod_x', 'other', 'Other')`)
	e.exec(`insert into product_versions (id, product_id, version, artifact_ref, released) values ('ver_x', 'prod_x', '7.7.7', 'reg/x@sha256:x', true)`)
	e.add("inst:off", "ver_2", "srv_a")
	e.exec(`update instances set desired = 'stopped' where id = 'inst:off'`)
	ctx := context.Background()
	cases := []struct {
		name, inst, to, want string
		allow                bool
	}{
		{"draft", "inst:a", "9.0.0", creatorv1.ReasonVersionNotReleased, false},
		{"older", "inst:a", "1.0.0", creatorv1.ReasonDowngradeRefused, false},
		{"same", "inst:a", "1.1.0", creatorv1.ReasonNothingToUpgrade, false},
		{"another product's release", "inst:a", "7.7.7", creatorv1.ReasonWrongProduct, false},
		{"suspended", "inst:off", "1.2.0", creatorv1.ReasonInstanceNotRunning, false},
	}
	for _, c := range cases {
		_, err := e.s.StartInstanceRollout(ctx, false, "k-"+c.name, c.inst, c.to, c.allow, "op1", e.clk.Now())
		if got := reasonOf(err); got != c.want {
			t.Errorf("%s: reason %q, want %q (%v)", c.name, got, c.want, err)
		}
	}
	if _, err := e.startFleet("fx", "9.0.0", 1); reasonOf(err) != creatorv1.ReasonVersionNotReleased {
		t.Errorf("fleet to a draft: %v", err)
	}
	if _, err := e.startFleet("fy", "1.1.0", 1); reasonOf(err) != creatorv1.ReasonNothingToUpgrade {
		// inst:a is already on 1.1.0; inst:off is suspended
		t.Errorf("nothing to upgrade: %v", err)
	}
	if _, err := e.startFleet("fz", "1.0.0", 1); reasonOf(err) != creatorv1.ReasonDowngradeRefused {
		t.Errorf("fleet downgrade: %v", err)
	}
}

// ── eligibility ────────────────────────────────────────────────────────────

func TestEligibility(t *testing.T) {
	e := newEnv(t, false)
	for _, id := range []string{"inst:ok", "inst:susp", "inst:grace"} {
		e.add(id, "ver_1", "srv_a")
	}
	e.add("inst:far", "ver_1", "srv_b")
	// srv_a has fresh news but not the new image yet; srv_b has gone quiet.
	e.exec(`update servers set images = array['reg/up@sha256:a1'] where id = 'srv_a'`)
	e.exec(`update servers set images = '{}', last_seen = $1 where id = 'srv_b'`, t0.Add(-time.Hour))
	e.security("1.1.0")
	ro, err := e.s.StartFleetRollout(context.Background(), creatorv1.StartRollout{
		Key: "k1", Product: "uploader", ToVersion: "1.1.0", BatchSize: 50, IncludeGrace: false, By: "op1",
	}, e.clk.Now())
	if err != nil {
		t.Fatal(err)
	}
	// Suspended AFTER the snapshot (a suspended bot is never snapshotted):
	// skipped in its turn. In grace: the term ended, the grace period runs.
	e.exec(`update instances set desired = 'stopped' where id = 'inst:susp'`)
	e.exec(`update subscriptions set expires_at = $1, grace_until = $2 where id = 'sub:inst:grace'`, t0.Add(-time.Hour), t0.Add(48*time.Hour))
	e.tickNoBeat()

	if st, reason := e.item("inst:susp", ro.ID); st != "skipped" || reason != creatorv1.ItemReasonNotRunning {
		t.Errorf("suspended = %s/%s", st, reason)
	}
	if st, reason := e.item("inst:grace", ro.ID); st != "skipped" || reason != creatorv1.ItemReasonNotRunning {
		t.Errorf("grace (excluded by this rollout) = %s/%s", st, reason)
	}
	if st, reason := e.item("inst:ok", ro.ID); st != "pending" || reason != creatorv1.ItemReasonWaitingImage {
		t.Errorf("ok without the image = %s/%s", st, reason)
	}
	if st, reason := e.item("inst:far", ro.ID); st != "pending" || reason != creatorv1.ItemReasonWaitingServer {
		t.Errorf("a silent server = %s/%s", st, reason)
	}
	if n := len(e.ag.calls()); n != 0 {
		t.Fatalf("started %d without the image", n)
	}

	// The image arrives on srv_a; srv_b reports again, with it.
	e.exec(`update servers set images = array['reg/up@sha256:a1','reg/up@sha256:a2'] where id = 'srv_a'`)
	e.tickNoBeat()
	if st, _ := e.item("inst:ok", ro.ID); st != "upgrading" {
		t.Fatalf("inst:ok = %s", st)
	}
	if st, _ := e.item("inst:far", ro.ID); st != "pending" {
		t.Fatalf("inst:far = %s", st)
	}
	e.exec(`update servers set images = array['reg/up@sha256:a1','reg/up@sha256:a2'], last_seen = $1 where id = 'srv_b'`, e.clk.Now())
	e.tickNoBeat()
	if st, _ := e.item("inst:far", ro.ID); st != "upgrading" {
		t.Fatalf("inst:far = %s", st)
	}
	got := map[string]bool{}
	for _, c := range e.ag.calls() {
		got[c.Instance] = true
	}
	if len(got) != 2 || !got["inst:ok"] || !got["inst:far"] {
		t.Fatalf("commands went to %v", got)
	}

	// A rollout that includes grace takes the grace instance too.
	e.exec(`update rollouts set state = 'aborted', finished_at = $1 where id = $2`, e.clk.Now(), ro.ID)
	e.exec(`update rollout_items set state = 'skipped', reason = 'aborted', finished_at = $1 where state in ('pending', 'upgrading')`, e.clk.Now())
	e.exec(`update instances set version_id = 'ver_1' where id in ('inst:ok', 'inst:far')`)
	e.exec(`delete from rollout_items where state = 'skipped' and reason = 'aborted'`)
	ro2 := e.fleet("k2", "1.1.0", 50)
	e.tickNoBeat()
	if st, _ := e.item("inst:grace", ro2.ID); st != "upgrading" {
		t.Fatalf("grace with include_grace = %s", st)
	}
}

func TestAnInstanceTornDownMidUpgradeEndsTheItemAsRemoved(t *testing.T) {
	e := newEnv(t, false)
	e.add("inst:a", "ver_1", "srv_a")
	ro := e.fleet("k1", "1.1.0", 1)
	e.tick()
	e.exec(`update instances set desired = 'removed' where id = 'inst:a'`)
	e.tick()
	if st, reason := e.item("inst:a", ro.ID); st != "skipped" || reason != creatorv1.ItemReasonRemoved {
		t.Fatalf("item = %s/%s", st, reason)
	}
	if v := e.version("inst:a"); v != "ver_1" {
		t.Fatalf("version = %s", v)
	}
}

func TestASilentAgentFailsTheItemAfterTheDeadline(t *testing.T) {
	e := newEnv(t, false)
	e.add("inst:a", "ver_1", "srv_a")
	e.add("inst:b", "ver_1", "srv_a")
	ro := e.fleet("k1", "1.1.0", 1)
	e.tick()
	e.ag.statusErr = errorsv1.New(errorsv1.CodeUnavailable, "nobody is serving")
	e.clk.Add(11 * time.Minute)
	e.tick()
	st, reason := e.item("inst:a", ro.ID)
	if st != "failed" || reason != creatorv1.ItemReasonServerUnreachable {
		t.Fatalf("item = %s/%s", st, reason)
	}
	if got, _ := e.s.Rollout(context.Background(), ro.ID); got.State != creatorv1.RolloutPaused {
		t.Fatalf("rollout = %+v", got)
	}

	// An agent that answers and knows the key settles it from its own word.
	if _, err := e.s.ActOnRollout(context.Background(), ro.ID, store.ActionResume, "op1", "", e.clk.Now()); err != nil {
		t.Fatal(err)
	}
	e.ag.statusErr = nil
	e.tick()
	key := e.key("inst:b")
	e.ag.status = &agentv1.UpgradeStatus{Key: key, Target: "t", Phase: agentv1.UpgradeDone, Outcome: agentv1.UpgradeSucceeded}
	e.clk.Add(11 * time.Minute)
	e.tick()
	if st, _ := e.item("inst:b", ro.ID); st != "done" {
		t.Fatalf("inst:b = %s", st)
	}
}

// ── migrations ─────────────────────────────────────────────────────────────

func TestAnItemWaitsForTheMigrationAndAFailedOneFailsTheItem(t *testing.T) {
	e := newEnv(t, true)
	e.add("inst:a", "ver_1", "srv_a")
	ro := e.fleet("k1", "1.1.0", 1)
	ctx := context.Background()
	e.tick()
	if st, reason := e.item("inst:a", ro.ID); st != "pending" || reason != creatorv1.ItemReasonWaitingMigration {
		t.Fatalf("item = %s/%s", st, reason)
	}
	e.tick() // the asked-for job is sent by the next pass
	if len(e.ag.jobs) != 1 || e.ag.jobs[0] != "srv_a|mig:ver_2:srv_a:1" {
		t.Fatalf("jobs = %v", e.ag.jobs)
	}
	if n := len(e.ag.calls()); n != 0 {
		t.Fatalf("upgraded before the migration ran: %d", n)
	}
	// The same job is sent again only after the resend window.
	e.tick()
	if len(e.ag.jobs) != 1 {
		t.Fatalf("jobs = %v", e.ag.jobs)
	}
	e.clk.Add(31 * time.Second)
	e.tick()
	if len(e.ag.jobs) != 2 || e.ag.jobs[1] != e.ag.jobs[0] {
		t.Fatalf("jobs = %v", e.ag.jobs)
	}

	// The heartbeat reports the job succeeded: the item goes.
	if err := e.s.ReportJobs(ctx, "srv_a", []agentv1.JobStatus{{Key: "mig:ver_2:srv_a:1", State: agentv1.JobSucceeded}}, e.clk.Now()); err != nil {
		t.Fatal(err)
	}
	e.tick()
	if len(e.ag.calls()) != 1 {
		t.Fatalf("calls = %+v", e.ag.calls())
	}

	// A failing migration for another release fails its item and pauses.
	e.report("inst:a", e.key("inst:a"), agentv1.UpgradeDone, agentv1.UpgradeSucceeded, "")
	e.tick()
	e.add("inst:b", "ver_1", "srv_a") // joins later; the older release goes first
	ro2 := e.fleet("k2", "1.2.0", 1)
	e.tick()
	e.tick()
	if err := e.s.ReportJobs(ctx, "srv_a", []agentv1.JobStatus{{Key: "mig:ver_3:srv_a:1", State: agentv1.JobFailed, Reason: agentv1.JobReasonMigrateFailed}}, e.clk.Now()); err != nil {
		t.Fatal(err)
	}
	e.tick()
	st, reason := e.item("inst:b", ro2.ID)
	if st != "failed" || reason != creatorv1.ItemReasonMigrationFailed {
		t.Fatalf("item = %s/%s", st, reason)
	}
	if got, _ := e.s.Rollout(ctx, ro2.ID); got.State != creatorv1.RolloutPaused || got.PausedBy != creatorv1.PausedByFailure {
		t.Fatalf("rollout = %+v", got)
	}
	// Preparing again retries the failed job under a new key.
	prep, err := e.s.PrepareVersion(ctx, creatorv1.PrepareVersion{Key: "p1", Product: "uploader", Version: "1.2.0", By: "op1"}, e.clk.Now())
	if err != nil || len(prep.Servers) == 0 {
		t.Fatalf("prepare: %+v %v", prep, err)
	}
	if k := e.scalar(`select key || '|' || state from version_migrations where version_id = 'ver_3' and server_id = 'srv_a'`); k != "mig:ver_3:srv_a:2|pending" {
		t.Fatalf("retry = %s", k)
	}
}

func TestAReleaseCannotBeSoldBeforeItsMigrationRan(t *testing.T) {
	e := newEnv(t, true)
	e.add("inst:a", "ver_1", "srv_a")
	ctx := context.Background()
	e.exec(`insert into product_versions (id, product_id, version, artifact_ref, released, created_at)
	        values ('ver_4', 'prod_up', '1.3.0', 'reg/up@sha256:a4', false, $1)`, t0.Add(5*time.Hour))

	// Neither door is open: releasing, nor pointing the plan at it.
	_, err := e.pool.Exec(ctx, `update product_versions set released = true where id = 'ver_4'`)
	var pg *pgconn.PgError
	if !errors.As(err, &pg) || pg.ConstraintName != "migration_not_prepared" {
		t.Fatalf("release: %v", err)
	}
	e.exec(`update product_versions set released = true where id = 'ver_3'`) // already released: no-op
	e.exec(`insert into version_migrations (version_id, server_id, key, state, finished_at) values ('ver_3', 'srv_a', 'mig:ver_3:srv_a:1', 'succeeded', $1)`, t0)
	e.exec(`update plans set version_id = 'ver_3' where id = 'plan_up'`) // prepared on the one server that hosts it

	e.exec(`insert into product_versions (id, product_id, version, artifact_ref, released, created_at)
	        values ('ver_5', 'prod_up', '1.4.0', 'reg/up@sha256:a5', false, $1)`, t0.Add(6*time.Hour))
	if _, err := e.pool.Exec(ctx, `update plans set version_id = 'ver_5' where id = 'plan_up'`); err == nil {
		t.Fatal("a plan was pointed at a release whose migration has not run")
	}
	// Through the store: a typed refusal.
	err = e.release("ver_5")
	if !errors.Is(err, store.ErrNotPrepared) {
		t.Fatalf("SaveVersion: %v", err)
	}
	// Prepared on every hosting server: it can be released.
	e.exec(`insert into version_migrations (version_id, server_id, key, state, finished_at) values ('ver_5', 'srv_a', 'mig:ver_5:srv_a:1', 'succeeded', $1)`, t0)
	if err := e.release("ver_5"); err != nil {
		t.Fatalf("after preparation: %v", err)
	}
	// A second server that hosts the product has to be prepared too.
	e.exec(`insert into product_versions (id, product_id, version, artifact_ref, released, created_at)
	        values ('ver_6', 'prod_up', '1.5.0', 'reg/up@sha256:a6', false, $1)`, t0.Add(7*time.Hour))
	e.exec(`insert into version_migrations (version_id, server_id, key, state, finished_at) values ('ver_6', 'srv_a', 'mig:ver_6:srv_a:1', 'succeeded', $1)`, t0)
	e.add("inst:b", "ver_1", "srv_b")
	if err := e.release("ver_6"); !errors.Is(err, store.ErrNotPrepared) {
		t.Fatalf("a second server: %v", err)
	}
	e.exec(`insert into version_migrations (version_id, server_id, key, state, finished_at) values ('ver_6', 'srv_b', 'mig:ver_6:srv_b:1', 'succeeded', $1)`, t0)
	if err := e.release("ver_6"); err != nil {
		t.Fatalf("both servers prepared: %v", err)
	}
}

func (e *env) release(id string) error {
	ctx := context.Background()
	v, err := e.s.Version(ctx, catalog.VersionID(id))
	if err != nil {
		e.t.Fatal(err)
	}
	v.Released = true
	return e.s.SaveVersion(ctx, v)
}

// ── the notice ─────────────────────────────────────────────────────────────

type fakeSender struct {
	texts []string
	err   error
}

func (f *fakeSender) Send(_ context.Context, _ int64, sc botkit.Screen, _ *tg.InlineKeyboardMarkup) error {
	text := sc.HTML()
	if f.err != nil {
		return f.err
	}
	f.texts = append(f.texts, text)
	return nil
}

func TestTheCustomerIsToldOnceAndOnlyOfASuccess(t *testing.T) {
	e := newEnv(t, false)
	for _, id := range []string{"inst:a", "inst:b", "inst:c"} {
		e.add(id, "ver_1", "srv_a")
	}
	ctx := context.Background()
	ro := e.fleet("k1", "1.1.0", 3)
	e.tick()
	calls := e.ag.calls()
	if len(calls) != 3 {
		t.Fatalf("calls = %+v", calls)
	}
	// a succeeds, b rolls back, c is still going.
	for _, c := range calls {
		switch c.Instance {
		case "inst:a":
			e.report(c.Instance, c.Key, agentv1.UpgradeDone, agentv1.UpgradeSucceeded, "")
		case "inst:b":
			e.report(c.Instance, c.Key, agentv1.UpgradeDone, agentv1.UpgradeRolledBack, agentv1.UpgradeReasonCrashLoop)
		}
	}
	e.tick()
	_ = ro

	send := &fakeSender{}
	sw, err := notify.NewUpgradeSweeper(notify.UpgradePG{Pool: e.pool}, send, e.clk.Now, notify.UpgradeConfig{Pace: time.Millisecond}, quiet())
	if err != nil {
		t.Fatal(err)
	}
	res, err := sw.Sweep(ctx)
	if err != nil || res.Sent != 1 || len(send.texts) != 1 {
		t.Fatalf("first sweep: %+v %v %v", res, err, send.texts)
	}
	if !strings.Contains(send.texts[0], "Bot inst:a") || !strings.Contains(send.texts[0], "1.1.0") {
		t.Fatalf("text = %q", send.texts[0])
	}
	if res, _ = sw.Sweep(ctx); res.Sent != 0 || len(send.texts) != 1 {
		t.Fatalf("a second sweep told them again: %+v", res)
	}
	// c finishes later and is told on its own.
	for _, c := range calls {
		if c.Instance == "inst:c" {
			e.report(c.Instance, c.Key, agentv1.UpgradeDone, agentv1.UpgradeSucceeded, "")
		}
	}
	e.tick()
	if res, _ = sw.Sweep(ctx); res.Sent != 1 || len(send.texts) != 2 {
		t.Fatalf("third sweep: %+v", res)
	}

	// A transient failure keeps the claim from sticking; a blocked bot gives up.
	e.add("inst:d", "ver_1", "srv_a")
	e.add("inst:e", "ver_1", "srv_a")
	e.exec(`update instances set desired = 'stopped' where id = 'inst:b'`)
	e.fleet("k2", "1.1.0", 2)
	e.tick()
	for _, c := range e.ag.calls()[3:] {
		e.report(c.Instance, c.Key, agentv1.UpgradeDone, agentv1.UpgradeSucceeded, "")
	}
	e.tick()
	send.err = errors.New("network down")
	if res, _ = sw.Sweep(ctx); res.Retry != 2 || res.Sent != 0 {
		t.Fatalf("transient: %+v", res)
	}
	send.err = &tg.APIError{Method: "sendMessage", Code: 403, Description: "Forbidden: bot was blocked by the user"}
	if res, _ = sw.Sweep(ctx); res.GaveUp != 2 {
		t.Fatalf("blocked: %+v", res)
	}
	send.err = nil
	if res, _ = sw.Sweep(ctx); res.Sent != 0 {
		t.Fatalf("a blocked customer was retried: %+v", res)
	}
}
