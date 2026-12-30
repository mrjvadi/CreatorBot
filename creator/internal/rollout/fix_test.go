package rollout_test

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	agentv1 "github.com/mrjvadi/platform-contracts/agent/v1"
	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"

	"github.com/mrjvadi/creator/internal/notify"
	"github.com/mrjvadi/creator/internal/rollout"
	"github.com/mrjvadi/creator/internal/store"
)

// Automatic bug fixes (UPGRADE-CHOICE.md R10-R16). The base releases are
// 1.0.0 (ver_1), 1.1.0 (ver_2) and 1.2.0 (ver_3): three lines.

// fixEnv plans on every pass and treats operator as the operator's own user.
func fixEnv(t *testing.T, operators ...string) *env {
	t.Helper()
	e := newEnv(t, false)
	e.runner(operators...)
	return e
}

func (e *env) runner(operators ...string) {
	e.t.Helper()
	r, err := rollout.New(e.s, e.ag, e.clk.Now, rollout.Config{
		MaxSilence: time.Minute, FixEvery: -1, FixBatch: 2, OperatorUsers: operators,
	}, quiet())
	if err != nil {
		e.t.Fatal(err)
	}
	e.r = r
}

func art(id string) string { return "reg/up@sha256:" + id }

// publish adds a release of the given kind, its image on both servers.
func (e *env) publish(id, label string, fix bool, released bool) {
	e.t.Helper()
	at := e.clk.Now()
	e.exec(`insert into product_versions (id, product_id, version, artifact_ref, released, fix, created_at, released_at)
	        values ($1, 'prod_up', $2, $3, $4, $5, $6::timestamptz, case when $4 then $6::timestamptz end)`,
		id, label, art(id), released, fix, at)
	e.exec(`update servers set images = array_append(images, $1)`, art(id))
	e.clk.Add(time.Second)
}

func (e *env) fixRollout(version string) (id, state string) {
	e.t.Helper()
	return e.scalar(`select id from rollouts where key = 'fix:' || $1`, version),
		e.scalar(`select state from rollouts where key = 'fix:' || $1`, version)
}

func (e *env) inFlight() string {
	return e.scalar(`select coalesce(string_agg(instance_id, ',' order by instance_id), '') from rollout_items where state = 'upgrading'`)
}

// done reports success for every upgrade in flight and resolves it.
func (e *env) done() {
	e.t.Helper()
	for _, inst := range e.flying() {
		e.report(inst, e.key(inst), agentv1.UpgradeDone, agentv1.UpgradeSucceeded, "")
	}
	e.tick()
}

func (e *env) flying() []string {
	e.t.Helper()
	rows, err := e.pool.Query(context.Background(), `select instance_id from rollout_items where state = 'upgrading' order by 1`)
	if err != nil {
		e.t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			e.t.Fatal(err)
		}
		out = append(out, s)
	}
	return out
}

func (e *env) fail(inst string) {
	e.t.Helper()
	e.report(inst, e.key(inst), agentv1.UpgradeDone, agentv1.UpgradeRolledBack, "never_healthy")
	e.tick()
}

func TestAFixReachesOnlyOlderBotsOfItsLine(t *testing.T) {
	e := fixEnv(t)
	e.publish("ver_patch", "1.0.2", false, true) // a feature release inside line 1.0
	e.add("inst:old", "ver_1", "srv_a")
	e.add("inst:newer", "ver_patch", "srv_a")
	e.add("inst:other", "ver_2", "srv_a")
	e.publish("ver_dev", "dev-next", false, true)
	e.add("inst:dev", "ver_dev", "srv_a")
	e.publish("ver_fix", "1.0.1", true, true)
	e.tick()
	for range 4 {
		e.done()
	}
	if e.version("inst:old") != "ver_fix" {
		t.Fatalf("old = %s", e.version("inst:old"))
	}
	for inst, want := range map[string]string{"inst:newer": "ver_patch", "inst:other": "ver_2", "inst:dev": "ver_dev"} {
		if e.version(inst) != want {
			t.Errorf("%s moved to %s", inst, e.version(inst))
		}
	}
	if _, st := e.fixRollout("ver_fix"); st != "completed" {
		t.Fatalf("rollout = %s", st)
	}
}

func TestTheOperatorsBotsGoFirstThenOneBotThenBatches(t *testing.T) {
	e := fixEnv(t, "user:1004", "user:1005") // the 4th and 5th bots added
	for i := 1; i <= 7; i++ {
		e.add(fmt.Sprintf("inst:%d", i), "ver_1", "srv_a")
	}
	e.publish("ver_fix", "1.0.1", true, true)
	e.tick()
	for _, want := range []string{"inst:4", "inst:5", "inst:1", "inst:2,inst:3", "inst:6,inst:7"} {
		if got := e.inFlight(); got != want {
			t.Fatalf("in flight %q, want %q", got, want)
		}
		e.done()
	}
	if _, st := e.fixRollout("ver_fix"); st != "completed" {
		t.Fatalf("rollout = %s", st)
	}
}

func TestTheFirstFailurePausesTheFixAndNothingElseStarts(t *testing.T) {
	e := fixEnv(t)
	for i := 1; i <= 4; i++ {
		e.add(fmt.Sprintf("inst:%d", i), "ver_1", "srv_a")
	}
	e.publish("ver_fix", "1.0.1", true, true)
	e.tick()
	e.fail("inst:1")
	id, st := e.fixRollout("ver_fix")
	if st != "paused" || e.scalar(`select paused_by from rollouts where id = $1`, id) != "failure" {
		t.Fatalf("rollout = %s", st)
	}
	e.add("inst:5", "ver_1", "srv_a") // the catch-up must not go round the pause
	e.clk.Add(time.Hour)
	e.tick()
	if got := e.inFlight(); got != "" {
		t.Fatalf("started behind a failure: %s", got)
	}

	// The operator is told, once.
	send := &fakeSender{}
	alerts, err := notify.NewFixAlertSweeper(notify.FixAlertPG{Pool: e.pool}, send, []string{"user:7"}, e.clk.Now, quiet())
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if _, err := alerts.Sweep(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if len(send.texts) != 1 {
		t.Fatalf("alerts: %v", send.texts)
	}

	// Resume goes on with the others; the failed bot is not tried again.
	if _, err := e.s.ActOnRollout(context.Background(), id, store.ActionResume, "op", "", e.clk.Now()); err != nil {
		t.Fatal(err)
	}
	e.tick()
	for range 5 {
		e.done()
	}
	for i := 2; i <= 5; i++ {
		if v := e.version(fmt.Sprintf("inst:%d", i)); v != "ver_fix" {
			t.Fatalf("inst:%d = %s", i, v)
		}
	}
	calls := len(e.ag.calls())
	for range 3 {
		e.clk.Add(time.Hour)
		e.tick()
	}
	if len(e.ag.calls()) != calls || e.version("inst:1") != "ver_1" {
		t.Fatal("a failed bot is retried in a loop")
	}
}

func TestAnAbortedFixStaysAborted(t *testing.T) {
	e := fixEnv(t)
	e.add("inst:1", "ver_1", "srv_a")
	e.add("inst:2", "ver_1", "srv_a")
	e.publish("ver_fix", "1.0.1", true, true)
	e.tick()
	id, _ := e.fixRollout("ver_fix")
	if _, err := e.s.ActOnRollout(context.Background(), id, store.ActionAbort, "op", "", e.clk.Now()); err != nil {
		t.Fatal(err)
	}
	e.done()
	e.clk.Add(time.Hour)
	e.tick()
	if _, st := e.fixRollout("ver_fix"); st != "aborted" || e.version("inst:2") != "ver_1" || e.inFlight() != "" {
		t.Fatalf("state %s, inst:2 %s", st, e.version("inst:2"))
	}
}

func TestOneRolloutPerFixHoweverManyPlanIt(t *testing.T) {
	e := fixEnv(t)
	for i := 1; i <= 3; i++ {
		e.add(fmt.Sprintf("inst:%d", i), "ver_1", "srv_a")
	}
	e.publish("ver_fix", "1.0.1", true, true)
	e.beat()
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			plan := store.FixPlan{MaxSilence: time.Minute, Batch: 2}
			if _, err := e.s.PlanFixes(context.Background(), plan, e.clk.Now()); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if n := e.scalar(`select count(*) from rollouts`); n != "1" {
		t.Fatalf("%s rollouts", n)
	}
	if n := e.scalar(`select count(*) from rollout_items`); n != "3" {
		t.Fatalf("%s items", n)
	}
	// A restarted creatord changes nothing.
	e.runner()
	e.tick()
	if e.scalar(`select count(*) from rollouts`) != "1" || e.scalar(`select count(*) from rollout_items`) != "3" || e.inFlight() != "inst:1" {
		t.Fatalf("after restart: %s", e.inFlight())
	}
}

func TestAFixWaitsForTheRunningOneAndANewerOneReplacesAnUnstartedOne(t *testing.T) {
	e := fixEnv(t)
	e.add("inst:a", "ver_1", "srv_a")
	e.add("inst:b", "ver_2", "srv_a")
	e.publish("ver_f10", "1.0.1", true, true)
	e.tick()
	e.publish("ver_f11", "1.1.1", true, true)
	e.tick()
	if id, _ := e.fixRollout("ver_f11"); id != "" {
		t.Fatal("two open rollouts of one product")
	}
	e.done()
	e.tick()
	if _, st := e.fixRollout("ver_f11"); st != "running" || e.inFlight() != "inst:b" {
		t.Fatalf("the waiting fix did not start: %s %s", st, e.inFlight())
	}
	e.done()

	// Not started (the bot's owner has a change queued): a newer fix of the
	// line takes its place.
	e.add("inst:c", "ver_1", "srv_b")
	e.exec(`update rollouts set state = 'completed' where state = 'running'`)
	e.exec(`update products set auto_fixes = false`)
	e.publish("ver_f102", "1.0.2", true, true)
	e.exec(`update products set auto_fixes = true`)
	if _, err := e.s.PlanFixes(context.Background(), store.FixPlan{MaxSilence: time.Minute, Batch: 2}, e.clk.Now()); err != nil {
		t.Fatal(err)
	}
	old, _ := e.fixRollout("ver_f102")
	e.publish("ver_f103", "1.0.3", true, true)
	e.tick()
	if st := e.scalar(`select state from rollouts where id = $1`, old); st != "aborted" {
		t.Fatalf("the unstarted fix is %s", st)
	}
	e.done()
	e.done()
	if e.version("inst:c") != "ver_f103" || e.version("inst:a") != "ver_f103" {
		t.Fatalf("a=%s c=%s", e.version("inst:a"), e.version("inst:c"))
	}
}

func TestTheCatchUpReachesStoppedUnreadyAndNewBotsButNeverStartsASuspendedOne(t *testing.T) {
	e := fixEnv(t)
	e.add("inst:up", "ver_1", "srv_a")
	e.add("inst:off", "ver_1", "srv_a")
	e.add("inst:far", "ver_1", "srv_b")
	e.exec(`update instances set desired = 'stopped' where id = 'inst:off'`)
	e.publish("ver_fix", "1.0.1", true, true)
	e.exec(`update servers set images = array_remove(images, $1) where id = 'srv_b'`, art("ver_fix"))
	e.tick()
	e.done()
	if _, st := e.fixRollout("ver_fix"); st != "completed" {
		t.Fatalf("waiting for an unready server holds the rollout open: %s", st)
	}
	for range 3 {
		e.tick()
	}
	if len(e.ag.calls()) != 1 {
		t.Fatalf("a suspended or unready bot was sent: %+v", e.ag.calls())
	}

	e.exec(`update servers set images = array_append(images, $1) where id = 'srv_b'`, art("ver_fix"))
	e.exec(`update instances set desired = 'running' where id = 'inst:off'`)
	e.add("inst:new", "ver_1", "srv_a") // created on an older release of the line
	e.tick()
	for range 4 {
		e.done()
	}
	for _, inst := range []string{"inst:off", "inst:far", "inst:new"} {
		if e.version(inst) != "ver_fix" {
			t.Errorf("%s = %s", inst, e.version(inst))
		}
	}
	if e.scalar(`select count(*) from rollouts`) != "1" {
		t.Error("the catch-up made a second rollout")
	}
}

func TestAnOwnerWhoWentBackIsLeftAloneUntilTheNextFix(t *testing.T) {
	e := fixEnv(t)
	e.add("inst:a", "ver_1", "srv_a")
	e.publish("ver_fix", "1.0.1", true, true)
	e.tick()
	e.done()
	if _, err := e.set("inst:a", "ver_1", "back", limit); err != nil {
		t.Fatal(err)
	}
	e.tick()
	e.done()
	calls := len(e.ag.calls())
	for range 3 {
		e.clk.Add(time.Hour)
		e.tick()
	}
	if len(e.ag.calls()) != calls || e.version("inst:a") != "ver_1" {
		t.Fatalf("taken back to the fix: %s", e.version("inst:a"))
	}
	e.publish("ver_fix2", "1.0.2", true, true)
	e.tick()
	e.done()
	if e.version("inst:a") != "ver_fix2" {
		t.Fatalf("the next fix does not apply: %s", e.version("inst:a"))
	}
}

func TestTheSwitchTurnsAutomaticFixesOff(t *testing.T) {
	e := fixEnv(t)
	e.add("inst:1", "ver_1", "srv_a")
	e.add("inst:2", "ver_1", "srv_a")
	set := func(on bool) {
		t.Helper()
		_, err := e.s.SetAutoFixes(context.Background(), creatorv1.SetAutoFixes{
			Key: fmt.Sprintf("%s:%v", t.Name(), e.clk.Now()), Product: "uploader", Enabled: on, By: "op",
		}, e.clk.Now())
		if err != nil {
			t.Fatal(err)
		}
		e.clk.Add(time.Second)
	}
	set(false)
	e.publish("ver_fix", "1.0.1", true, true)
	e.tick()
	if e.scalar(`select count(*) from rollouts`) != "0" {
		t.Fatal("a rollout with the switch off")
	}
	set(true)
	e.tick()
	set(false)
	e.done()
	if e.inFlight() != "" || e.version("inst:2") != "ver_1" {
		t.Fatalf("the switch does not hold a running fix: %s", e.inFlight())
	}
	set(true)
	e.tick()
	if e.inFlight() != "inst:2" {
		t.Fatalf("not resumed: %s", e.inFlight())
	}
}

func TestAFixDoesNotRaiseTheFloorUseTheDailyLimitOrBlockTheOwner(t *testing.T) {
	e := fixEnv(t)
	e.add("inst:a", "ver_1", "srv_a")
	e.publish("ver_fix", "1.0.1", true, true)
	e.tick()
	e.done()
	if f := e.scalar(`select security_floor_version_id from products where id = 'prod_up'`); f != "" {
		t.Fatalf("floor = %s", f)
	}
	v := e.versions("inst:a")
	if v.ChangesUsed != 0 || v.Last == nil || v.Last.Kind != creatorv1.RolloutFix || !v.Current.Fix {
		t.Fatalf("%+v", v)
	}
	if o := option(t, v, "ver_3"); !o.IsLatest {
		t.Fatal("a fix is listed as the newest release")
	}
	if option(t, v, "ver_fix").IsLatest {
		t.Fatal("a fix is marked latest")
	}

	// A pending automatic item does not count as the owner's change in flight.
	e.publish("ver_fix2", "1.0.2", true, true)
	e.beat()
	if _, err := e.s.PlanFixes(context.Background(), store.FixPlan{MaxSilence: time.Minute, Batch: 2}, e.clk.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := e.set("inst:a", "ver_3", "up", limit); err != nil {
		t.Fatalf("the owner is blocked by a queued fix: %v", err)
	}
	e.tick()
	e.done()
	e.tick()
	if e.version("inst:a") != "ver_3" {
		t.Fatalf("the owner's change lost to the fix: %s", e.version("inst:a"))
	}
}

func TestAFixIsNotAdvertisedAndItsOwnerGetsAShortNotice(t *testing.T) {
	e := fixEnv(t)
	e.add("inst:a", "ver_1", "srv_a")
	e.publish("ver_fix", "1.0.1", true, true)
	due, err := notify.VersionPG{Pool: e.pool}.Due(context.Background(), e.clk.Now(), 72*time.Hour, 50, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range due {
		if c.VersionID == "ver_fix" {
			t.Fatal("a fix is announced as a new version")
		}
	}
	e.tick()
	e.done()
	got, err := notify.UpgradePG{Pool: e.pool}.Due(context.Background(), e.clk.Now(), 24*time.Hour, 50, time.Minute)
	if err != nil || len(got) != 1 || got[0].Kind != "fix" {
		t.Fatalf("%+v %v", got, err)
	}
	if ok, err := (notify.UpgradePG{Pool: e.pool}).Claim(context.Background(), got[0], e.clk.Now(), time.Minute); err != nil || !ok {
		t.Fatalf("claim: %v", err)
	}
}

func TestTheKindIsSetBeforeTheReleaseAndLockedAfterIt(t *testing.T) {
	e := fixEnv(t)
	e.publish("ver_new", "1.0.1", false, false)
	e.publish("ver_rc", "1.0.2-rc.1", false, false)
	n := 0
	set := func(id string, kind creatorv1.VersionKind) error {
		n++
		_, err := e.s.SetVersionKind(context.Background(), creatorv1.SetVersionKind{
			Key: fmt.Sprintf("%s:%d:%d", t.Name(), n, time.Now().UnixNano()), VersionID: id, Kind: kind, By: "op",
		})
		return err
	}
	if err := set("ver_rc", creatorv1.KindFix); reasonOf(err) != creatorv1.ReasonFixNeedsSemver {
		t.Fatalf("a pre-release as fix: %v", err)
	}
	for _, k := range []creatorv1.VersionKind{creatorv1.KindFix, creatorv1.KindSecurity, creatorv1.KindFix} {
		if err := set("ver_new", k); err != nil {
			t.Fatal(err)
		}
	}
	list, err := e.s.Versions(context.Background(), "uploader")
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range list[0].Versions {
		if v.ID == "ver_new" && v.Kind != creatorv1.KindFix {
			t.Fatalf("kind = %s", v.Kind)
		}
	}
	e.exec(`update product_versions set released = true where id = 'ver_new'`)
	for _, k := range []creatorv1.VersionKind{creatorv1.KindFeature, creatorv1.KindSecurity, ""} {
		if err := set("ver_new", k); reasonOf(err) != creatorv1.ReasonKindLocked {
			t.Fatalf("%q after release: %v", k, err)
		}
	}
	if _, err := e.pool.Exec(context.Background(), `update product_versions set fix = false where id = 'ver_new'`); err == nil {
		t.Fatal("the database let a released kind change")
	}
}

func TestTheOperatorSeesWhatAFixReachesAndWhichLinesItLeaves(t *testing.T) {
	e := fixEnv(t)
	e.add("inst:a", "ver_1", "srv_a")
	e.add("inst:b", "ver_1", "srv_a")
	e.add("inst:c", "ver_2", "srv_a")
	e.publish("ver_fix", "1.0.1", true, false)
	list, err := e.s.Versions(context.Background(), "uploader")
	if err != nil {
		t.Fatal(err)
	}
	pv := list[0]
	if !pv.AutoFixes {
		t.Fatal("on by default")
	}
	for _, v := range pv.Versions {
		if v.ID == "ver_fix" && v.AutoInstall != 2 {
			t.Fatalf("auto install = %d", v.AutoInstall)
		}
	}
	want := []creatorv1.VersionLine{{Line: "1.1", Running: 1}, {Line: "1.0", Running: 2}}
	if fmt.Sprint(pv.Lines) != fmt.Sprint(want) {
		t.Fatalf("lines = %+v", pv.Lines)
	}
}
