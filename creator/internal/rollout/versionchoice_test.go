package rollout_test

import (
	"context"
	"strings"
	"testing"
	"time"

	agentv1 "github.com/mrjvadi/platform-contracts/agent/v1"
	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"

	"github.com/mrjvadi/creator/internal/notify"
	"github.com/mrjvadi/creator/internal/store"
)

// Customer-chosen versions (agentmanager/UPGRADE-CHOICE.md R1–R8): the owner
// moves their own bot up or down; the platform only forces security releases.

const limit = 5

func (e *env) owner(inst string) string {
	e.t.Helper()
	return e.scalar(`select s.user_id from subscriptions s join instances i on i.subscription_id = s.id where i.id = $1`, inst)
}

func (e *env) versions(inst string) creatorv1.InstanceVersions {
	e.t.Helper()
	v, err := e.s.InstanceVersions(context.Background(), e.owner(inst), inst, e.clk.Now(), limit)
	if err != nil {
		e.t.Fatalf("versions: %v", err)
	}
	return v
}

func (e *env) set(inst, version, key string, max int) (creatorv1.InstanceVersions, error) {
	return e.s.SetInstanceVersion(context.Background(), e.owner(inst), inst, version, key, e.clk.Now(), max)
}

func option(t *testing.T, v creatorv1.InstanceVersions, id string) creatorv1.VersionOption {
	t.Helper()
	for _, o := range v.Versions {
		if o.ID == id {
			return o
		}
	}
	t.Fatalf("version %s is not listed: %+v", id, v.Versions)
	return creatorv1.VersionOption{}
}

// finish plays one whole change: the runner sends it, the agent reports done.
func (e *env) finish(inst string, outcome agentv1.UpgradeOutcome, reason string) {
	e.t.Helper()
	e.tick()
	key := e.key(inst)
	if key == "" {
		e.t.Fatalf("%s has no change in flight", inst)
	}
	e.report(inst, key, agentv1.UpgradeDone, outcome, reason)
	e.tick()
}

func TestTheOwnerSeesEveryReleasedVersionWithWhatCanBeInstalled(t *testing.T) {
	e := newEnv(t, false)
	e.add("inst:a", "ver_2", "srv_a")
	e.exec(`insert into product_versions (id, product_id, version, artifact_ref, released, created_at)
	        values ('ver_draft', 'prod_up', '9.0.0', 'reg/up@sha256:d', false, $1)`, t0.Add(10*time.Hour))
	v := e.versions("inst:a")
	if v.Current.ID != "ver_2" || v.Product != "uploader" || v.ChangesLimit != limit || v.ChangesUsed != 0 || v.InFlight != nil || v.Last != nil {
		t.Fatalf("header: %+v", v)
	}
	if len(v.Versions) != 3 || v.Versions[0].ID != "ver_3" || v.Versions[2].ID != "ver_1" {
		t.Fatalf("a draft must not be listed and the newest comes first: %+v", v.Versions)
	}
	up, cur, down := option(t, v, "ver_3"), option(t, v, "ver_2"), option(t, v, "ver_1")
	if !up.Installable || up.Downgrade || !up.IsLatest || up.IsCurrent {
		t.Errorf("upgrade: %+v", up)
	}
	if cur.Installable || cur.Reason != creatorv1.ReasonSameVersion || !cur.IsCurrent {
		t.Errorf("current: %+v", cur)
	}
	if !down.Installable || !down.Downgrade {
		t.Errorf("downgrade: %+v", down)
	}
}

func TestOwnerUpgradeRunsThroughTheRunnerAndMovesTheVersion(t *testing.T) {
	e := newEnv(t, false)
	e.add("inst:a", "ver_1", "srv_a")
	v, err := e.set("inst:a", "ver_3", "k1", limit)
	if err != nil {
		t.Fatal(err)
	}
	if v.InFlight == nil || v.InFlight.Kind != creatorv1.RolloutCustomer || v.InFlight.To.ID != "ver_3" || v.InFlight.Downgrade || v.ChangesUsed != 1 {
		t.Fatalf("after set: %+v", v)
	}
	if e.version("inst:a") != "ver_1" {
		t.Fatal("recording the change moved the version")
	}
	if e.scalar(`select created_by from rollouts where kind = 'customer'`) != e.owner("inst:a") {
		t.Fatal("the rollout is not the owner's")
	}
	e.finish("inst:a", agentv1.UpgradeSucceeded, "")
	if e.version("inst:a") != "ver_3" {
		t.Fatalf("version = %s", e.version("inst:a"))
	}
	v = e.versions("inst:a")
	if v.InFlight != nil || v.Last == nil || v.Last.State != creatorv1.ItemDone || v.Current.ID != "ver_3" {
		t.Fatalf("after done: %+v", v)
	}
}

func TestOwnerDowngradeIsAllowedAndRuns(t *testing.T) {
	e := newEnv(t, false)
	e.add("inst:a", "ver_3", "srv_a")
	v, err := e.set("inst:a", "ver_1", "k1", limit)
	if err != nil {
		t.Fatal(err)
	}
	if !v.InFlight.Downgrade {
		t.Fatalf("not marked a downgrade: %+v", v.InFlight)
	}
	if e.scalar(`select allow_downgrade from rollouts where kind = 'customer'`) != "true" {
		t.Fatal("a downgrade must say so")
	}
	e.finish("inst:a", agentv1.UpgradeSucceeded, "")
	if e.version("inst:a") != "ver_1" {
		t.Fatalf("a downgrade did not run: %s", e.version("inst:a"))
	}
	if c := e.ag.calls(); len(c) != 1 || c[0].Version != "1.0.0" {
		t.Fatalf("calls: %+v", c)
	}
}

func TestEveryRefusalHasItsReasonAndTheListingAgrees(t *testing.T) {
	ctx := context.Background()

	t.Run("security floor blocks a downgrade", func(t *testing.T) {
		e := newEnv(t, false)
		e.add("inst:a", "ver_3", "srv_a")
		// Releasing a security version raises the floor to it (trigger, 0018).
		e.exec(`update product_versions set security = true where id = 'ver_2'`)
		if e.scalar(`select security_floor_version_id from products where id = 'prod_up'`) != "ver_2" {
			t.Fatal("the floor did not move")
		}
		v := e.versions("inst:a")
		if v.SecurityFloor != "1.1.0" {
			t.Fatalf("floor: %q", v.SecurityFloor)
		}
		if o := option(t, v, "ver_1"); o.Installable || o.Reason != creatorv1.ReasonBelowSecurityFloor {
			t.Fatalf("below the floor: %+v", o)
		}
		if o := option(t, v, "ver_2"); !o.Installable {
			t.Fatalf("the floor itself must be installable: %+v", o)
		}
		_, err := e.set("inst:a", "ver_1", "k", limit)
		if reasonOf(err) != creatorv1.ReasonBelowSecurityFloor {
			t.Fatalf("set below the floor: %v", err)
		}
		// Not even the operator.
		_, err = e.s.StartInstanceRollout(ctx, false, "op", "inst:a", "1.0.0", true, "op1", e.clk.Now())
		if reasonOf(err) != creatorv1.ReasonBelowSecurityFloor {
			t.Fatalf("operator below the floor: %v", err)
		}
		if n := e.scalar(`select count(*) from rollouts`); n != "0" {
			t.Fatalf("a refusal left %s rollouts", n)
		}
	})

	t.Run("schema floor, per server", func(t *testing.T) {
		e := newEnv(t, true)
		e.add("inst:a", "ver_3", "srv_a")
		e.add("inst:b", "ver_3", "srv_b")
		e.exec(`update product_versions set rollback_floor_version_id = 'ver_2' where id = 'ver_3'`)
		// ver_3's migration ran on srv_a only (and ver_1/ver_2 are prepared by
		// the instances... no: nothing runs them), so prepare them there.
		for _, id := range []string{"ver_1", "ver_2", "ver_3"} {
			e.exec(`insert into version_migrations (version_id, server_id, key, state, finished_at)
			        values ($1, 'srv_a', 'mig:'||$1||':a:1', 'succeeded', $2)`, id, t0)
		}
		va := e.versions("inst:a")
		if o := option(t, va, "ver_1"); o.Installable || o.Reason != creatorv1.ReasonBelowSchemaFloor {
			t.Fatalf("srv_a, below the schema floor: %+v", o)
		}
		if o := option(t, va, "ver_2"); !o.Installable {
			t.Fatalf("srv_a, the floor itself: %+v", o)
		}
		_, err := e.set("inst:a", "ver_1", "k", limit)
		if reasonOf(err) != creatorv1.ReasonBelowSchemaFloor {
			t.Fatalf("set below the schema floor: %v", err)
		}
		// srv_b never ran ver_3's migration: its database is untouched, so the
		// floor does not bind there; but ver_1/ver_2 are not prepared there.
		vb := e.versions("inst:b")
		if o := option(t, vb, "ver_1"); o.Reason != creatorv1.ReasonNotPreparedOnServer {
			t.Fatalf("srv_b: %+v", o)
		}
		e.exec(`insert into version_migrations (version_id, server_id, key, state, finished_at)
		        values ('ver_1', 'srv_b', 'mig:ver_1:b:1', 'succeeded', $1)`, t0)
		if o := option(t, e.versions("inst:b"), "ver_1"); !o.Installable {
			t.Fatalf("srv_b, prepared and no floor there: %+v", o)
		}
	})

	t.Run("not prepared", func(t *testing.T) {
		e := newEnv(t, false)
		e.add("inst:a", "ver_1", "srv_a")
		e.exec(`update servers set images = array['reg/up@sha256:a1'] where id = 'srv_a'`)
		o := option(t, e.versions("inst:a"), "ver_3")
		if o.Installable || o.Reason != creatorv1.ReasonNotPreparedOnServer {
			t.Fatalf("image missing: %+v", o)
		}
		_, err := e.set("inst:a", "ver_3", "k", limit)
		if reasonOf(err) != creatorv1.ReasonNotPreparedOnServer {
			t.Fatalf("set: %v", err)
		}
	})

	t.Run("a migrating product needs its migration on the server", func(t *testing.T) {
		// A customer request never starts one.
		e2 := newEnv(t, true)
		e2.add("inst:a", "ver_1", "srv_a")
		if o := option(t, e2.versions("inst:a"), "ver_2"); o.Reason != creatorv1.ReasonNotPreparedOnServer {
			t.Fatalf("migration missing: %+v", o)
		}
		if _, err := e2.set("inst:a", "ver_2", "k", limit); reasonOf(err) != creatorv1.ReasonNotPreparedOnServer {
			t.Fatalf("set: %v", err)
		}
		if n := e2.scalar(`select count(*) from version_migrations`); n != "0" {
			t.Fatalf("a customer request started %s migrations", n)
		}
	})

	t.Run("instance not running", func(t *testing.T) {
		e := newEnv(t, false)
		e.add("inst:a", "ver_1", "srv_a")
		e.exec(`update instances set desired = 'stopped' where id = 'inst:a'`)
		v := e.versions("inst:a")
		if o := option(t, v, "ver_2"); o.Installable || o.Reason != creatorv1.ReasonInstanceNotRunning {
			t.Fatalf("stopped: %+v", o)
		}
		if _, err := e.set("inst:a", "ver_2", "k", limit); reasonOf(err) != creatorv1.ReasonInstanceNotRunning {
			t.Fatalf("set: %v", err)
		}
	})

	t.Run("change in progress, then same version", func(t *testing.T) {
		e := newEnv(t, false)
		e.add("inst:a", "ver_1", "srv_a")
		if _, err := e.set("inst:a", "ver_2", "k1", limit); err != nil {
			t.Fatal(err)
		}
		if _, err := e.set("inst:a", "ver_3", "k2", limit); reasonOf(err) != creatorv1.ReasonChangeInProgress {
			t.Fatalf("second change: %v", err)
		}
		if o := option(t, e.versions("inst:a"), "ver_3"); o.Installable || o.Reason != creatorv1.ReasonChangeInProgress {
			t.Fatalf("listing: %+v", o)
		}
		if _, err := e.set("inst:a", "ver_1", "k3", limit); reasonOf(err) != creatorv1.ReasonSameVersion {
			t.Fatalf("the version it runs: %v", err)
		}
	})

	t.Run("owner and version", func(t *testing.T) {
		e := newEnv(t, false)
		e.add("inst:a", "ver_1", "srv_a")
		e.add("inst:b", "ver_1", "srv_a")
		// Someone else's bot, and a bot that does not exist, are one answer.
		_, err := e.s.SetInstanceVersion(ctx, e.owner("inst:b"), "inst:a", "ver_2", "k", e.clk.Now(), limit)
		if reasonOf(err) != creatorv1.ReasonNotOwner {
			t.Fatalf("someone else's: %v", err)
		}
		_, err = e.s.SetInstanceVersion(ctx, e.owner("inst:a"), "inst:nope", "ver_2", "k", e.clk.Now(), limit)
		if reasonOf(err) != creatorv1.ReasonNotOwner {
			t.Fatalf("missing: %v", err)
		}
		if _, err := e.s.InstanceVersions(ctx, e.owner("inst:b"), "inst:a", e.clk.Now(), limit); reasonOf(err) != creatorv1.ReasonNotOwner {
			t.Fatalf("listing someone else's: %v", err)
		}
		e.exec(`insert into product_versions (id, product_id, version, artifact_ref, released, created_at)
		        values ('ver_draft', 'prod_up', '9.0.0', 'reg/up@sha256:d', false, $1)`, t0.Add(10*time.Hour))
		e.exec(`insert into products (id, slug, title) values ('prod_x', 'other', 'Other')`)
		e.exec(`insert into product_versions (id, product_id, version, artifact_ref, released) values ('ver_x', 'prod_x', '1.0.0', 'reg/x@sha256:1', true)`)
		for _, id := range []string{"ver_draft", "ver_x", "ver_nope"} {
			if _, err := e.set("inst:a", id, "k-"+id, limit); reasonOf(err) != creatorv1.ReasonUnknownVersion {
				t.Fatalf("%s: %v", id, err)
			}
		}
		if n := e.scalar(`select count(*) from rollouts`); n != "0" {
			t.Fatalf("refusals left %s rollouts", n)
		}
	})
}

func TestTheDailyLimitCountsCustomerChangesAndResetsAfterADay(t *testing.T) {
	e := newEnv(t, false)
	e.add("inst:a", "ver_1", "srv_a")
	// Two changes a day allowed here.
	if _, err := e.set("inst:a", "ver_2", "k1", 2); err != nil {
		t.Fatal(err)
	}
	e.finish("inst:a", agentv1.UpgradeSucceeded, "")
	if _, err := e.set("inst:a", "ver_3", "k2", 2); err != nil {
		t.Fatal(err)
	}
	e.finish("inst:a", agentv1.UpgradeSucceeded, "")
	if e.version("inst:a") != "ver_3" {
		t.Fatalf("version = %s", e.version("inst:a"))
	}
	_, err := e.set("inst:a", "ver_1", "k3", 2)
	if reasonOf(err) != creatorv1.ReasonDailyLimit {
		t.Fatalf("third change: %v", err)
	}
	// An operator's or the platform's changes do not count against the owner.
	e.exec(`insert into rollouts (id, key, kind, product_id, from_version_id, to_version_id, created_by, state, finished_at)
	        values ('ro_op', 'single:x', 'single', 'prod_up', 'ver_1', 'ver_2', 'op1', 'aborted', now())`)
	if v := e.versions("inst:a"); v.ChangesUsed != 2 {
		t.Fatalf("used = %d", v.ChangesUsed)
	}
	// A day later the window has moved on. (The rollouts' created_at is the
	// test clock's, t0, so the clock passing 24 h is what frees it.)
	e.clk.Add(25 * time.Hour)
	if v := e.versions("inst:a"); v.ChangesUsed != 0 {
		t.Fatalf("used after a day = %d", v.ChangesUsed)
	}
	if _, err := e.set("inst:a", "ver_1", "k3", 2); err != nil {
		t.Fatalf("after a day: %v", err)
	}
}

func TestTheSameKeyIsOneChange(t *testing.T) {
	e := newEnv(t, false)
	e.add("inst:a", "ver_1", "srv_a")
	first, err := e.set("inst:a", "ver_2", "same", limit)
	if err != nil {
		t.Fatal(err)
	}
	again, err := e.set("inst:a", "ver_2", "same", limit)
	if err != nil {
		t.Fatalf("a repeat must answer, not refuse: %v", err)
	}
	if first.InFlight.Rollout != again.InFlight.Rollout || again.ChangesUsed != 1 {
		t.Fatalf("a repeat made another change: %+v vs %+v", first.InFlight, again.InFlight)
	}
	if n := e.scalar(`select count(*) from rollouts`); n != "1" {
		t.Fatalf("rollouts = %s", n)
	}
	// Even after it finished, the key stays spent.
	e.finish("inst:a", agentv1.UpgradeSucceeded, "")
	if _, err := e.set("inst:a", "ver_2", "same", limit); err != nil {
		t.Fatalf("repeat after done: %v", err)
	}
	if n := e.scalar(`select count(*) from rollouts`); n != "1" {
		t.Fatalf("a repeat after done made another: %s", n)
	}
}

func TestACustomerChangeThatFailsDoesNotPauseAnythingFleetWide(t *testing.T) {
	e := newEnv(t, false)
	e.add("inst:a", "ver_1", "srv_a")
	e.add("inst:b", "ver_1", "srv_a")
	e.add("inst:c", "ver_1", "srv_a")
	fl := e.fleet("f1", "1.1.0", 1)
	if _, err := e.set("inst:c", "ver_3", "k1", limit); err != nil {
		t.Fatal(err)
	}
	e.tick()
	// The customer's change on c rolls back by the agent.
	e.report("inst:c", e.key("inst:c"), agentv1.UpgradeDone, agentv1.UpgradeRolledBack, agentv1.UpgradeReasonCrashLoop)
	e.tick()
	if st := e.scalar(`select state from rollout_items where instance_id = 'inst:c' and rollout_id in (select id from rollouts where kind = 'customer')`); st != "rolled_back" {
		t.Fatalf("customer item = %s", st)
	}
	if st := e.scalar(`select state from rollouts where id = $1`, fl.ID); st != "running" {
		t.Fatalf("the fleet rollout is %s after a customer's change failed", st)
	}
	if e.version("inst:c") != "ver_1" {
		t.Fatal("a rolled-back change moved the version")
	}
	// And the owner can try again (R7 counted it, but there is room).
	if v := e.versions("inst:c"); v.Last == nil || v.Last.State != creatorv1.ItemRolledBack || v.InFlight != nil {
		t.Fatalf("listing: %+v", v)
	}
}

func TestFleetRolloutIsOnlyForSecurityReleasesAndOnlyMovesInstancesUp(t *testing.T) {
	e := newEnv(t, false)
	ctx := context.Background()
	e.add("inst:old", "ver_1", "srv_a")
	e.add("inst:mid", "ver_2", "srv_a")
	e.add("inst:new", "ver_3", "srv_a")

	_, err := e.s.StartFleetRollout(ctx, creatorv1.StartRollout{Key: "k0", Product: "uploader", ToVersion: "1.1.0", By: "op1"}, e.clk.Now())
	if reasonOf(err) != creatorv1.ReasonNotSecurity {
		t.Fatalf("an ordinary release: %v", err)
	}
	if n := e.scalar(`select count(*) from rollouts`); n != "0" {
		t.Fatalf("a refusal left %s rollouts", n)
	}
	// The DB says the same even if the store is bypassed.
	if _, err := e.pool.Exec(ctx, `insert into rollouts (id, key, kind, product_id, to_version_id, created_by) values ('ro_x', 'fleet:x', 'fleet', 'prod_up', 'ver_2', 'op1')`); err == nil {
		t.Fatal("the database accepted a fleet rollout of an ordinary release")
	}

	e.exec(`update product_versions set security = true where id = 'ver_2'`) // releasing it as a security fix
	ro, err := e.s.StartFleetRollout(ctx, creatorv1.StartRollout{Key: "k1", Product: "uploader", ToVersion: "1.1.0", By: "op1"}, e.clk.Now())
	if err != nil {
		t.Fatal(err)
	}
	if ro.Counts.Total != 1 {
		t.Fatalf("only the instance BELOW the security release is taken: %+v", ro.Counts)
	}
	if st, _ := e.item("inst:old", ro.ID); st != "pending" {
		t.Fatalf("inst:old = %s", st)
	}
	for _, id := range []string{"inst:mid", "inst:new"} {
		if st, _ := e.item(id, ro.ID); st != "" {
			t.Fatalf("%s was taken (%s)", id, st)
		}
	}
	// A downgrade flag does not turn it into one.
	_, err = e.s.StartFleetRollout(ctx, creatorv1.StartRollout{Key: "k2", Product: "uploader", ToVersion: "1.1.0", AllowDowngrade: true, By: "op1"}, e.clk.Now())
	if reasonOf(err) != creatorv1.ReasonDowngradeRefused {
		t.Fatalf("allow_downgrade: %v", err)
	}
}

// ── notices ────────────────────────────────────────────────────────────────

func TestTheOwnerIsToldWhatHappenedToTheirOwnChange(t *testing.T) {
	e := newEnv(t, false)
	e.add("inst:a", "ver_1", "srv_a")
	e.add("inst:b", "ver_1", "srv_a")
	e.add("inst:c", "ver_3", "srv_a")
	ctx := context.Background()
	send := &fakeSender{}
	sw, err := notify.NewUpgradeSweeper(notify.UpgradePG{Pool: e.pool}, send, e.clk.Now, notify.UpgradeConfig{Pace: time.Millisecond}, quiet())
	if err != nil {
		t.Fatal(err)
	}
	// a: succeeds (up). b: rolled back by the agent. c: goes DOWN and succeeds.
	for inst, to := range map[string]string{"inst:a": "ver_2", "inst:b": "ver_2", "inst:c": "ver_1"} {
		if _, err := e.set(inst, to, "k-"+inst, limit); err != nil {
			t.Fatal(err)
		}
	}
	e.tick()
	e.report("inst:a", e.key("inst:a"), agentv1.UpgradeDone, agentv1.UpgradeSucceeded, "")
	e.report("inst:b", e.key("inst:b"), agentv1.UpgradeDone, agentv1.UpgradeRolledBack, agentv1.UpgradeReasonCrashLoop)
	e.report("inst:c", e.key("inst:c"), agentv1.UpgradeDone, agentv1.UpgradeSucceeded, "")
	e.tick()
	res, err := sw.Sweep(ctx)
	if err != nil || res.Sent != 3 || len(send.texts) != 3 {
		t.Fatalf("sweep: %+v %v %v", res, err, send.texts)
	}
	byBot := map[string]string{}
	for _, tx := range send.texts {
		for _, id := range []string{"inst:a", "inst:b", "inst:c"} {
			if strings.Contains(tx, "Bot "+id) {
				byBot[id] = tx
			}
		}
	}
	if !strings.Contains(byBot["inst:a"], "نسخهٔ ربات عوض شد") || !strings.Contains(byBot["inst:a"], "1.1.0") {
		t.Errorf("customer up: %q", byBot["inst:a"])
	}
	if !strings.Contains(byBot["inst:c"], "نسخهٔ ربات عوض شد") || !strings.Contains(byBot["inst:c"], "1.0.0") {
		t.Errorf("customer down: %q", byBot["inst:c"])
	}
	if !strings.Contains(byBot["inst:b"], "به نسخهٔ قبلی برگشت") || !strings.Contains(byBot["inst:b"], "1.1.0") {
		t.Errorf("rolled back: %q", byBot["inst:b"])
	}
	for _, tx := range byBot {
		if strings.ContainsAny(tx, "abcdefghijklmnopqrstuvwxyz") && !strings.Contains(tx, "Bot ") {
			t.Errorf("an English word in a Persian notice: %q", tx)
		}
	}
	if res, _ = sw.Sweep(ctx); res.Sent != 0 {
		t.Fatalf("told again: %+v", res)
	}
	if n := e.scalar(`select count(*) from upgrade_notices where kind = 'customer'`); n != "2" {
		t.Fatalf("customer notices = %s", n)
	}
	if n := e.scalar(`select count(*) from upgrade_notices where kind = 'not_applied'`); n != "1" {
		t.Fatalf("not_applied notices = %s", n)
	}
}

func TestASecurityUpdateIsToldAsSuch(t *testing.T) {
	e := newEnv(t, false)
	e.add("inst:a", "ver_1", "srv_a")
	ro := e.fleet("f1", "1.1.0", 1)
	e.tick()
	e.report("inst:a", e.key("inst:a"), agentv1.UpgradeDone, agentv1.UpgradeSucceeded, "")
	e.tick()
	send := &fakeSender{}
	sw, _ := notify.NewUpgradeSweeper(notify.UpgradePG{Pool: e.pool}, send, e.clk.Now, notify.UpgradeConfig{Pace: time.Millisecond}, quiet())
	if res, err := sw.Sweep(context.Background()); err != nil || res.Sent != 1 {
		t.Fatalf("sweep: %+v %v", res, err)
	}
	if !strings.Contains(send.texts[0], "امنیتی") || !strings.Contains(send.texts[0], "1.1.0") {
		t.Fatalf("text = %q", send.texts[0])
	}
	if k := e.scalar(`select kind from upgrade_notices`); k != "security" {
		t.Fatalf("kind = %s (rollout %s)", k, ro.ID)
	}
}

func TestANewVersionIsAnnouncedOncePerOwnerAndOnlyToOlderBots(t *testing.T) {
	e := newEnv(t, false)
	ctx := context.Background()
	e.add("inst:old", "ver_1", "srv_a")
	e.add("inst:old2", "ver_1", "srv_a") // same owner? no: a second owner
	e.add("inst:latest", "ver_3", "srv_a")
	e.add("inst:stopped", "ver_1", "srv_a")
	e.exec(`update instances set desired = 'stopped' where id = 'inst:stopped'`)
	// The same person owns a second old bot.
	e.exec(`update subscriptions set user_id = (select user_id from subscriptions where id = 'sub:inst:old') where id = 'sub:inst:old2'`)

	// ver_3 is the newest: released a minute ago, with a note that must be escaped.
	e.exec(`update product_versions set notes = $1, released_at = $2 where id = 'ver_3'`, "رفع <b>باگ</b> & سرعت بیشتر", t0.Add(-time.Minute))
	// A security release is not announced this way.
	e.exec(`insert into product_versions (id, product_id, version, artifact_ref, released, security, created_at)
	        values ('ver_sec', 'prod_up', '1.2.1', 'reg/up@sha256:s', true, true, $1)`, t0.Add(5*time.Hour))
	e.exec(`update product_versions set released_at = $1 where id = 'ver_sec'`, t0.Add(-time.Minute))
	// Releases from long ago are not news.
	e.exec(`update product_versions set released_at = $1 where id in ('ver_1', 'ver_2')`, t0.Add(-30*24*time.Hour))

	send := &fakeSender{}
	sw, err := notify.NewVersionSweeper(notify.VersionPG{Pool: e.pool}, send, e.clk.Now, notify.VersionConfig{Pace: time.Millisecond}, quiet())
	if err != nil {
		t.Fatal(err)
	}
	res, err := sw.Sweep(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// inst:old/old2 share an owner: one message for ver_3. inst:stopped's owner
	// has nothing running. inst:latest is up to date.
	if res.Sent != 1 || len(send.texts) != 1 {
		t.Fatalf("sent %+v: %v", res, send.texts)
	}
	tx := send.texts[0]
	if !strings.Contains(tx, "1.2.0") || !strings.Contains(tx, "ربات آپلودر") || strings.Contains(tx, "Uploader") || !strings.Contains(tx, "&lt;b&gt;باگ&lt;/b&gt; &amp; سرعت") {
		t.Fatalf("text = %q", tx)
	}
	if strings.Contains(tx, "1.2.1") {
		t.Fatalf("a security release was announced as a new version: %q", tx)
	}
	if res, _ = sw.Sweep(ctx); res.Sent != 0 || len(send.texts) != 1 {
		t.Fatalf("told twice: %+v", res)
	}
	// Another ordinary release later: the same owner hears about it once more.
	e.exec(`insert into product_versions (id, product_id, version, artifact_ref, released, created_at)
	        values ('ver_4', 'prod_up', '1.3.0', 'reg/up@sha256:a4', true, $1)`, t0.Add(6*time.Hour))
	e.exec(`update product_versions set released_at = $1 where id = 'ver_4'`, t0)
	// ...and now inst:latest (1.2.0) is older than it too.
	res, _ = sw.Sweep(ctx)
	if res.Sent != 2 || len(send.texts) != 3 {
		t.Fatalf("second release: %+v %d", res, len(send.texts))
	}
	if res, _ = sw.Sweep(ctx); res.Sent != 0 {
		t.Fatalf("told twice again: %+v", res)
	}
	if n := e.scalar(`select count(*) from version_notices where sent_at is not null`); n != "3" {
		t.Fatalf("notices recorded = %s", n)
	}
}

var _ = store.DefaultVersionChangesPerDay
