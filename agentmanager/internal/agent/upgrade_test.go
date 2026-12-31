package agent

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	agentv1 "github.com/mrjvadi/platform-contracts/agent/v1"
	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
	productv1 "github.com/mrjvadi/platform-contracts/product/v1"

	"github.com/mrjvadi/agentmanager/internal/runtime"
)

func TestUpgradeSucceeds(t *testing.T) {
	u := newUp(t)
	writeFile(t, filepath.Join(u.envDir, "base.env"), "NATS_URL=nats://x\nPRODUCT_VERSION=evil\nPRODUCT_MIGRATE_DSN=postgres://owner\n")
	writeFile(t, filepath.Join(u.envDir, "uploader.env"), "NEW_INFRA_VAR=1\n")
	writeFile(t, filepath.Join(u.envDir, "uploader.migrate.env"), "PRODUCT_MIGRATE_DSN=postgres://owner:pw@db/x\n")
	old, _ := u.rt.Container(LocalName(u.inst))

	rep := u.mustUpgrade("up-1", newRef)
	if rep.Phase != agentv1.UpgradeStopping || rep.Duplicate || rep.AlreadyCurrent {
		t.Fatalf("reply = %+v", rep)
	}
	j := u.finished()
	u.wantOutcome(j, agentv1.UpgradeSucceeded, "")
	u.noViolations()

	want := []string{"stop cur", "rename cur prev", "create cur", "start cur", "remove prev"}
	if got := u.calls(); !reflect.DeepEqual(got, want) {
		t.Errorf("engine calls = %v, want %v", got, want)
	}
	u.wantRunning(newID)
	if u.has(prevName(u.inst)) || u.has(failedName(u.inst)) {
		t.Error("a -prev or -failed container is left after a successful upgrade")
	}

	cur, _ := u.rt.Container(LocalName(u.inst))
	for k, v := range map[string]string{
		LabelArtifactRef: newRef, LabelVersion: "2.0.0", LabelUpgradeKey: "up-1", LabelPrevArtifactRef: imgRef,
		LabelProvisionKey: "prov-1", LabelManaged: "true", LabelInstance: u.inst, LabelOwner: "tg:42", LabelSubscription: "sub-1",
	} {
		if cur.Labels[k] != v {
			t.Errorf("label %s = %q, want %q", k, cur.Labels[k], v)
		}
	}
	if cur.ID == old.ID {
		t.Error("the container was not recreated")
	}

	env := envMap(cur.Env)
	for k, v := range map[string]string{
		productv1.EnvVersion: "2.0.0", productv1.EnvInstanceID: u.inst, productv1.EnvProduct: "uploader",
		productv1.EnvOwner: "tg:42", productv1.EnvSubscription: "sub-1", productv1.EnvPlatformSlots: "2",
		productv1.EnvDataDir: "/data", "NATS_URL": "nats://x", "NEW_INFRA_VAR": "1",
	} {
		if env[k] != v {
			t.Errorf("env %s = %q, want %q", k, env[k], v)
		}
	}
	if _, ok := env[productv1.EnvMigrateDSN]; ok {
		t.Error("an instance got the owner database credential")
	}

	spec := u.rt.Specs()[len(u.rt.Specs())-1]
	if spec.Image != newID || spec.Name != LocalName(u.inst) || spec.MemoryBytes != 256*mib ||
		spec.DataHostPath != u.a.dataDir(u.inst) || spec.User != "65532:65532" || spec.OneShot || spec.NoData || len(spec.Cmd) != 0 {
		t.Errorf("spec = %+v", spec)
	}

	// A provision retried after the upgrade is still the same request.
	if dup, err := u.provision(u.inst, "prov-1"); err != nil || !dup.Duplicate {
		t.Errorf("provision again after an upgrade = %+v, %v", dup, err)
	}

	// The report is level: it is in the status and in every heartbeat after.
	st := u.status(u.inst)
	if st.Upgrade == nil || st.Upgrade.Key != "up-1" || st.Upgrade.Outcome != agentv1.UpgradeSucceeded ||
		st.Upgrade.Target != newRef || st.Upgrade.Previous != imgRef || st.Upgrade.Version != "2.0.0" ||
		st.ArtifactRef != newRef || st.Observed != agentv1.ObservedRunning {
		t.Errorf("status = %+v", st)
	}
	hb := u.tick()
	if len(hb.Instances) != 1 || hb.Instances[0].Upgrade == nil || hb.Instances[0].Upgrade.Outcome != agentv1.UpgradeSucceeded {
		t.Errorf("heartbeat = %+v", hb.Instances)
	}
	if hb.Used != 1 {
		t.Errorf("Used = %d, want 1", hb.Used)
	}
	if err := hb.Validate(); err != nil {
		t.Error(err)
	}
	if _, err := os.Stat(u.a.journalPath(u.inst)); err != nil {
		t.Errorf("journal gone after the upgrade: %v", err)
	}
	if fi, _ := os.Stat(u.a.journalPath(u.inst)); fi != nil && fi.Mode().Perm() != 0o600 {
		t.Errorf("journal mode = %v", fi.Mode().Perm())
	}
}

func TestUpgradeRefusals(t *testing.T) {
	ctx := context.Background()
	t.Run("not pinned", func(t *testing.T) {
		u := newUp(t)
		_, err := u.upgrade("k", "registry.example/uploader:latest")
		wantErr(t, err, errorsv1.CodeInvalidArgument, "")
	})
	t.Run("bad caller", func(t *testing.T) {
		u := newUp(t)
		req := u.req("k", newRef)
		req.Caller.ServiceID = "wallet"
		_, err := u.a.Upgrade(ctx, req)
		wantErr(t, err, errorsv1.CodePermissionDenied, "")
	})
	t.Run("image not allowed", func(t *testing.T) {
		u := newUp(t)
		other := "registry.example/other@sha256:" + strings.Repeat("d", 64)
		u.rt.AddImage(runtime.Image{ID: "sha256:" + strings.Repeat("d", 64), RepoDigests: []string{other}})
		_, err := u.upgrade("k", other)
		wantErr(t, err, errorsv1.CodeFailedPrecondition, ReasonImageNotAllowed)
	})
	t.Run("image not present", func(t *testing.T) {
		u := newUp(t)
		u.rt.RemoveImage(newID)
		_, err := u.upgrade("k", newRef)
		wantErr(t, err, errorsv1.CodeFailedPrecondition, ReasonImageNotPresent)
	})
	t.Run("unknown instance", func(t *testing.T) {
		u := newUp(t)
		req := u.req("k", newRef)
		req.Instance = "inst:nope"
		_, err := u.a.Upgrade(ctx, req)
		wantErr(t, err, errorsv1.CodeFailedPrecondition, ReasonNotFound)
	})
	t.Run("torn down", func(t *testing.T) {
		u := newUp(t)
		if _, err := u.teardown(u.inst, "td"); err != nil {
			t.Fatal(err)
		}
		u.a.Wait()
		_, err := u.upgrade("k", newRef)
		wantErr(t, err, errorsv1.CodeFailedPrecondition, ReasonInstanceGone)
	})
	t.Run("a refusal changes nothing", func(t *testing.T) {
		u := newUp(t)
		u.rt.RemoveImage(newID)
		_, _ = u.upgrade("k", newRef)
		if len(u.rt.Calls()) != 0 {
			t.Errorf("engine calls after a refusal: %v", u.calls())
		}
		if _, err := os.Stat(u.a.journalPath(u.inst)); !os.IsNotExist(err) {
			t.Errorf("journal written for a refused upgrade: %v", err)
		}
	})
	t.Run("memory", func(t *testing.T) {
		u := newUp(t)
		u.mem = 100 // host has 100 MB free; the instance holds 256 MB itself
		req := u.req("k", newRef)
		req.MemoryMB = 512
		_, err := u.a.Upgrade(ctx, req)
		wantErr(t, err, errorsv1.CodeResourceExhausted, ReasonNoMemory)

		// A raise that fits in free memory plus the container's own.
		u.mem = 300
		req.MemoryMB = 512
		if _, err := u.a.Upgrade(ctx, req); err != nil {
			t.Fatalf("raise within free+current: %v", err)
		}
		u.a.Wait()
		cur, _ := u.rt.Container(LocalName(u.inst))
		if cur.MemoryBytes != 512*mib {
			t.Errorf("memory = %d, want 512 MiB", cur.MemoryBytes)
		}
	})
	t.Run("memory lowered or kept needs no admission", func(t *testing.T) {
		u := newUp(t)
		u.mem = 0
		req := u.req("k", newRef)
		req.MemoryMB = 128
		if _, err := u.a.Upgrade(ctx, req); err != nil {
			t.Fatalf("lowering memory: %v", err)
		}
		u.a.Wait()
		if cur, _ := u.rt.Container(LocalName(u.inst)); cur.MemoryBytes != 128*mib {
			t.Errorf("memory = %d", cur.MemoryBytes)
		}
	})
	t.Run("draining does not block", func(t *testing.T) {
		u := newUp(t)
		u.a.cfg.Draining = true
		if _, err := u.upgrade("k", newRef); err != nil {
			t.Fatalf("draining: %v", err)
		}
		u.a.Wait()
		u.wantOutcome(u.journal(), agentv1.UpgradeSucceeded, "")
	})
}

// A second upgrade, or a reconfigure, while one runs; the same key again.
func TestUpgradeInFlight(t *testing.T) {
	u := newUp(t)
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	u.rt.BeforeStop = func(string) {
		once.Do(func() {
			close(entered)
			<-release
		})
	}
	u.mustUpgrade("up-1", newRef)
	<-entered

	_, err := u.upgrade("up-2", newRef)
	wantErr(t, err, errorsv1.CodeFailedPrecondition, ReasonUpgradeInProgress)
	_, err = u.a.Reconfigure(context.Background(), agentv1.ReconfigureRequest{
		Caller: creator(), Key: "rc", Instance: u.inst, PublicURL: "https://x.example",
	})
	wantErr(t, err, errorsv1.CodeFailedPrecondition, ReasonUpgradeInProgress)

	dup := u.mustUpgrade("up-1", newRef)
	if !dup.Duplicate || dup.Phase != agentv1.UpgradePhase(agentv1.UpgradeStopping) {
		t.Errorf("duplicate = %+v", dup)
	}
	// The status says "on its way", not "stopped" or "failed".
	st := u.status(u.inst)
	if st.Observed != agentv1.ObservedProvisioning || st.Upgrade == nil || st.Upgrade.Phase != agentv1.UpgradeStopping {
		t.Errorf("status during upgrade = %+v", st)
	}
	close(release)
	u.a.Wait()
	u.wantOutcome(u.journal(), agentv1.UpgradeSucceeded, "")
	u.noViolations()

	dup = u.mustUpgrade("up-1", newRef)
	if !dup.Duplicate || dup.Phase != agentv1.UpgradeDone || dup.Outcome != agentv1.UpgradeSucceeded {
		t.Errorf("duplicate after the end = %+v", dup)
	}
}

func TestReconfigureBlocksUpgrade(t *testing.T) {
	u := newUp(t)
	u.a.smu.Lock()
	u.a.reconfiguring[u.inst] = "rc-1"
	u.a.smu.Unlock()
	_, err := u.upgrade("up-1", newRef)
	wantErr(t, err, errorsv1.CodeFailedPrecondition, ReasonReconfiguring)
	u.a.smu.Lock()
	delete(u.a.reconfiguring, u.inst)
	u.a.smu.Unlock()
	writeFile(t, u.a.pendingPath(u.inst), `{"instance":"inst:a","key":"rc-0"}`)
	_, err = u.upgrade("up-1", newRef)
	wantErr(t, err, errorsv1.CodeFailedPrecondition, ReasonReconfiguring)
}

// §2.8: idempotency per (instance, target image).
func TestUpgradeIdempotency(t *testing.T) {
	u := newUp(t)
	u.mustUpgrade("up-1", newRef)
	u.a.Wait()
	before := len(u.rt.Calls())

	rep := u.mustUpgrade("up-2", newRef) // another key, the image that already runs
	if !rep.AlreadyCurrent || rep.Outcome != agentv1.UpgradeSucceeded || rep.Phase != agentv1.UpgradePhase(agentv1.UpgradeDone) {
		t.Errorf("already current = %+v", rep)
	}
	if got := len(u.rt.Calls()); got != before {
		t.Errorf("a no-op upgrade touched the engine: %v", u.calls()[before:])
	}
	if u.journal().Key != "up-1" {
		t.Error("a no-op upgrade rewrote the journal")
	}
	dup := u.mustUpgrade("up-1", newRef)
	if !dup.Duplicate {
		t.Errorf("same key: %+v", dup)
	}

	// After a rollback, a new key for the same target is a new attempt.
	u2 := newUp(t)
	u2.mustUpgrade("a-1", badRef)
	u2.a.Wait()
	u2.wantOutcome(u2.journal(), agentv1.UpgradeRolledBack, agentv1.UpgradeReasonUnhealthy)
	u2.sched[badID] = nil // fixed in the meantime
	u2.mustUpgrade("a-2", badRef)
	u2.a.Wait()
	u2.wantOutcome(u2.journal(), agentv1.UpgradeSucceeded, "")
	u2.wantRunning(badID)
	u2.noViolations()
}

type gateCase struct {
	name    string
	sched   func(time.Duration) int
	hook    func(u *urig, n int) // runs at the n-th pause of the gate
	monitor int
	outcome agentv1.UpgradeOutcome
	reason  string
	within  time.Duration // the end must come no later than this after the start (0 = no bound)
	atLeast time.Duration // and no earlier than this
}

func TestHealthGate(t *testing.T) {
	always := func(code int) func(time.Duration) int { return func(time.Duration) int { return code } }
	exit := func(code int) func(*urig, int) {
		return func(u *urig, n int) {
			if n == 3 {
				u.rt.Exit(LocalName(u.inst), code)
			}
		}
	}
	cases := []gateCase{
		{name: "healthy from the start", sched: always(200), outcome: agentv1.UpgradeSucceeded, within: 20 * time.Second, atLeast: 15 * time.Second},
		{name: "healthy after a slow start", sched: func(el time.Duration) int {
			if el < 40*time.Second {
				return 503
			}
			return 200
		}, outcome: agentv1.UpgradeSucceeded, atLeast: 55 * time.Second},
		{name: "14 seconds of 200 is not enough", sched: func(el time.Duration) int {
			if el < 15*time.Second {
				return 200
			}
			return 503
		}, outcome: agentv1.UpgradeRolledBack, reason: agentv1.UpgradeReasonUnstable, atLeast: 120 * time.Second},
		{name: "15 seconds of 200 is enough", sched: func(el time.Duration) int {
			if el <= 15*time.Second {
				return 200
			}
			return 503
		}, outcome: agentv1.UpgradeSucceeded},
		{name: "a 503 resets the count", sched: func(el time.Duration) int {
			if el >= 10*time.Second && el < 12*time.Second {
				return 503
			}
			return 200
		}, outcome: agentv1.UpgradeSucceeded, atLeast: 12*time.Second + 15*time.Second},
		{name: "never healthy", sched: always(503), outcome: agentv1.UpgradeRolledBack, reason: agentv1.UpgradeReasonUnhealthy, atLeast: 120 * time.Second},
		{name: "healthy too late to be stable", sched: func(el time.Duration) int {
			if el < 110*time.Second {
				return 503
			}
			return 200
		}, outcome: agentv1.UpgradeRolledBack, reason: agentv1.UpgradeReasonUnstable},
		{name: "went healthy then failed", sched: func(el time.Duration) int {
			if el < 3*time.Second {
				return 200
			}
			return 500
		}, outcome: agentv1.UpgradeRolledBack, reason: agentv1.UpgradeReasonUnstable},
		{name: "request shortens the window", sched: always(503), monitor: 30, outcome: agentv1.UpgradeRolledBack,
			reason: agentv1.UpgradeReasonUnhealthy, within: 35 * time.Second},
		{name: "exits 1: crash loop at once", sched: always(200), hook: exit(1), outcome: agentv1.UpgradeRolledBack,
			reason: agentv1.UpgradeReasonCrashLoop, within: 10 * time.Second},
		{name: "exits 78: config invalid at once", sched: always(200), hook: exit(78), outcome: agentv1.UpgradeRolledBack,
			reason: agentv1.UpgradeReasonConfigInvalid, within: 10 * time.Second},
		{name: "exits 69: unsupported at once", sched: always(200), hook: exit(69), outcome: agentv1.UpgradeRolledBack,
			reason: agentv1.UpgradeReasonUnsupported, within: 10 * time.Second},
		{name: "engine restarted it", sched: always(200), hook: func(u *urig, n int) {
			if n == 3 {
				u.rt.Mutate(LocalName(u.inst), func(c *runtime.State) { c.RestartCount++ })
			}
		}, outcome: agentv1.UpgradeRolledBack, reason: agentv1.UpgradeReasonCrashLoop, within: 10 * time.Second},
		{name: "oom killed", sched: always(200), hook: func(u *urig, n int) {
			if n == 3 {
				u.rt.Mutate(LocalName(u.inst), func(c *runtime.State) { c.OOMKilled = true })
			}
		}, outcome: agentv1.UpgradeRolledBack, reason: agentv1.UpgradeReasonCrashLoop, within: 10 * time.Second},
		{name: "removed behind our back", sched: always(200), hook: func(u *urig, n int) {
			if n == 3 {
				_ = u.rt.Remove(context.Background(), LocalName(u.inst))
			}
		}, outcome: agentv1.UpgradeRolledBack, reason: agentv1.UpgradeReasonCrashLoop, within: 10 * time.Second},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			u := newUp(t)
			u.sched[newID] = tc.sched
			u.sched[badID] = tc.sched
			n := 0
			u.onSleep = func() {
				n++
				if tc.hook != nil {
					tc.hook(u, n)
				}
			}
			start := u.clk.Now()
			req := u.req("up-1", newRef)
			req.MonitorSeconds = tc.monitor
			if _, err := u.a.Upgrade(context.Background(), req); err != nil {
				t.Fatal(err)
			}
			j := u.finished()
			took := u.clk.Now().Sub(start)
			u.wantOutcome(j, tc.outcome, tc.reason)
			if tc.within > 0 && took > tc.within {
				t.Errorf("took %v, want at most %v", took, tc.within)
			}
			if took < tc.atLeast {
				t.Errorf("took %v, want at least %v", took, tc.atLeast)
			}
			if tc.outcome == agentv1.UpgradeSucceeded {
				u.wantRunning(newID)
			} else {
				u.wantRunning(imgID)
			}
			u.noViolations()
		})
	}
}

// With the health probe off (a dev run) the gate counts "running and not
// restarted" for the stable period.
func TestGateWithoutHealthProbe(t *testing.T) {
	u := newUp(t, func(c *Config) { c.HealthProbe = false })
	u.sched[newID] = func(time.Duration) int { return 503 } // would fail a probe
	u.mustUpgrade("up-1", newRef)
	u.a.Wait()
	u.wantOutcome(u.journal(), agentv1.UpgradeSucceeded, "")

	u = newUp(t, func(c *Config) { c.HealthProbe = false })
	n := 0
	u.onSleep = func() {
		if n++; n == 3 {
			u.rt.Exit(LocalName(u.inst), 1)
		}
	}
	u.mustUpgrade("up-1", newRef)
	u.a.Wait()
	u.wantOutcome(u.journal(), agentv1.UpgradeRolledBack, agentv1.UpgradeReasonCrashLoop)
}

func TestRollbackKeepsFailedContainer(t *testing.T) {
	u := newUp(t)
	u.mustUpgrade("up-1", badRef)
	j := u.finished()
	u.wantOutcome(j, agentv1.UpgradeRolledBack, agentv1.UpgradeReasonUnhealthy)
	u.noViolations()

	want := []string{"stop cur", "rename cur prev", "create cur", "start cur", "stop cur", "rename cur failed", "rename prev cur", "start cur"}
	if got := u.calls(); !reflect.DeepEqual(got, want) {
		t.Errorf("engine calls = %v, want %v", got, want)
	}
	u.wantRunning(imgID)
	failed, ok := u.rt.Container(failedName(u.inst))
	if !ok || failed.Status == "running" || failed.Image != badID || failed.Labels[LabelArtifactRef] != badRef {
		t.Errorf("-failed = %+v (%v)", failed, ok)
	}
	if u.has(prevName(u.inst)) {
		t.Error("-prev left after a rollback")
	}
	cur, _ := u.rt.Container(LocalName(u.inst))
	if cur.Labels[LabelArtifactRef] != imgRef || cur.Labels[LabelUpgradeKey] != "" {
		t.Errorf("the restored container has the new one's labels: %v", cur.Labels)
	}
	if got := envMap(cur.Env)[productv1.EnvVersion]; got != "1.2.3" {
		t.Errorf("restored PRODUCT_VERSION = %q", got)
	}

	// Reported as before, healthy, with the failure in the report.
	hb := u.tick()
	if len(hb.Instances) != 1 || hb.Used != 1 || hb.Instances[0].Observed != agentv1.ObservedRunning ||
		hb.Instances[0].ArtifactRef != imgRef || hb.Instances[0].Upgrade.Outcome != agentv1.UpgradeRolledBack ||
		hb.Instances[0].Upgrade.Reason != agentv1.UpgradeReasonUnhealthy {
		t.Errorf("heartbeat = %+v", hb)
	}
	// Tick did not restart the stopped -failed container.
	if c, _ := u.rt.Container(failedName(u.inst)); c.Status == "running" {
		t.Error("Tick started the -failed container")
	}

	// The next upgrade removes the leftover -failed.
	u.sched[newID] = nil
	u.mustUpgrade("up-2", newRef)
	u.a.Wait()
	u.wantOutcome(u.journal(), agentv1.UpgradeSucceeded, "")
	if u.has(failedName(u.inst)) {
		t.Error("-failed survived the next upgrade")
	}
	u.noViolations()
}

func TestRollbackWhenTheOldOneWillNotComeBack(t *testing.T) {
	u := newUp(t)
	n := 0
	u.onSleep = func() {
		// From the first pause of the gate on, the old image is sick too.
		if n++; n == 1 {
			u.sched[imgID] = func(time.Duration) int { return 503 }
		}
	}
	u.mustUpgrade("up-1", badRef)
	j := u.finished()
	u.wantOutcome(j, agentv1.UpgradeFailed, agentv1.UpgradeReasonRollbackUnhealthy)
	st := u.status(u.inst)
	if st.Observed != agentv1.ObservedFailed || st.Reason != agentv1.UpgradeReasonRollbackUnhealthy {
		t.Errorf("status = %+v, want failed/rollback_unhealthy", st)
	}
	u.noViolations()
}

func TestRollbackOfAnInstanceThatWasNotHealthy(t *testing.T) {
	u := newUp(t)
	u.sched[imgID] = func(time.Duration) int { return 503 } // crash-looping before the upgrade
	u.mustUpgrade("up-1", badRef)
	j := u.finished()
	// An upgrade of a sick bot is its repair attempt; coming back as it was is
	// not a new failure, and the health wait is skipped.
	u.wantOutcome(j, agentv1.UpgradeRolledBack, agentv1.UpgradeReasonUnhealthy)
	u.wantRunning(imgID)
	u.noViolations()
}

func TestRepairingUpgradeOfASickInstance(t *testing.T) {
	u := newUp(t)
	u.sched[imgID] = func(time.Duration) int { return 503 }
	u.mustUpgrade("up-1", newRef)
	u.a.Wait()
	u.wantOutcome(u.journal(), agentv1.UpgradeSucceeded, "")
	u.wantRunning(newID)
}

func TestPreviousLost(t *testing.T) {
	u := newUp(t)
	n := 0
	u.onSleep = func() {
		if n++; n == 2 {
			// Somebody deletes the old container while the new one is judged.
			if err := u.rt.Remove(context.Background(), prevName(u.inst)); err != nil {
				t.Error(err)
			}
		}
	}
	u.mustUpgrade("up-1", badRef)
	j := u.finished()
	u.wantOutcome(j, agentv1.UpgradeFailed, agentv1.UpgradeReasonPreviousLost)
	st := u.status(u.inst)
	if st.Observed != agentv1.ObservedFailed || st.Reason != agentv1.UpgradeReasonPreviousLost {
		t.Errorf("status = %+v", st)
	}
	if len(u.mine()) != 1 || !u.has(failedName(u.inst)) {
		t.Errorf("containers = %+v (the failed one stays for its logs)", u.mine())
	}
	hb := u.tick()
	if len(hb.Instances) != 1 || hb.Instances[0].Observed != agentv1.ObservedFailed || hb.Instances[0].Upgrade == nil {
		t.Errorf("heartbeat = %+v", hb.Instances)
	}
}

func TestUpgradeStartupFailures(t *testing.T) {
	t.Run("stop fails: nothing changed", func(t *testing.T) {
		u := newUp(t)
		u.rt.StopErr = errors.New("daemon error")
		u.mustUpgrade("up-1", newRef)
		j := u.finished()
		u.wantOutcome(j, agentv1.UpgradeRolledBack, agentv1.UpgradeReasonStopFailed)
		u.wantRunning(imgID)
		if got := u.calls(); len(got) != 0 {
			t.Errorf("calls after a failed stop = %v", got)
		}
		if got := u.rt.Specs(); len(got) != 1 {
			t.Errorf("a container was created: %d specs", len(got))
		}
	})
	t.Run("create fails", func(t *testing.T) {
		u := newUp(t)
		u.rt.CreateErr = errors.New("no such network")
		u.mustUpgrade("up-1", newRef)
		u.wantOutcome(u.finished(), agentv1.UpgradeRolledBack, agentv1.UpgradeReasonStartFailed)
		u.wantRunning(imgID)
		if u.has(failedName(u.inst)) || u.has(prevName(u.inst)) {
			t.Errorf("containers = %+v", u.mine())
		}
		u.noViolations()
	})
	t.Run("start fails", func(t *testing.T) {
		u := newUp(t)
		u.rt.StartErr = errors.New("oci runtime error")
		u.mustUpgrade("up-1", newRef)
		u.wantOutcome(u.finished(), agentv1.UpgradeRolledBack, agentv1.UpgradeReasonStartFailed)
		u.wantRunning(imgID)
		if f, ok := u.rt.Container(failedName(u.inst)); !ok || f.Status == "running" {
			t.Errorf("-failed = %+v (%v)", f, ok)
		}
		u.noViolations()
	})
	t.Run("rename fails", func(t *testing.T) {
		u := newUp(t)
		u.rt.RenameErr = errors.New("conflict")
		u.mustUpgrade("up-1", newRef)
		u.wantOutcome(u.finished(), agentv1.UpgradeRolledBack, agentv1.UpgradeReasonStartFailed)
		u.wantRunning(imgID)
		if len(u.mine()) != 1 {
			t.Errorf("containers = %+v", u.mine())
		}
		u.noViolations()
	})
}

// A restart of agentd (not of the host) before the work began.
func TestImageGoneAfterAcceptance(t *testing.T) {
	u := newUp(t)
	u.rt.CrashBefore(1) // the agent dies before it stops anything
	u.mustUpgrade("up-1", newRef)
	u.a.Wait()
	u.rt.RemoveImage(newID)
	u.restartAgent()
	j := u.converge()
	u.wantOutcome(j, agentv1.UpgradeRolledBack, agentv1.UpgradeReasonImageNotPresent)
	u.wantRunning(imgID) // untouched
	if got := u.calls(); len(got) != 0 {
		t.Errorf("calls = %v", got)
	}
}

// §2.2: -prev and -failed are not capacity or memory, and Tick leaves them.
func TestRoleContainersAreNotCounted(t *testing.T) {
	u := newUp(t, func(c *Config) { c.Capacity = 2; c.MemoryBudgetMB = 512 })
	u.mustUpgrade("up-1", badRef)
	u.a.Wait()
	if !u.has(failedName(u.inst)) {
		t.Fatal("no -failed container")
	}
	hb := u.tick()
	if hb.Used != 1 {
		t.Errorf("Used = %d, want 1", hb.Used)
	}
	// 512 budget - 256 for the running instance = room for another 256.
	if _, err := u.provision("inst:b", "prov-b"); err != nil {
		t.Fatalf("second instance with a -failed container beside the first: %v", err)
	}
}

func TestTickLeavesAnOpenUpgradeAlone(t *testing.T) {
	u := newUp(t)
	u.rt.CrashAfter(1) // old stopped; the agent died
	u.mustUpgrade("up-1", newRef)
	u.a.Wait()
	u.restartAgent()
	// Not the recovery pass itself: restart supervision must not touch it.
	var exited runtime.State
	u.rt.Mutate(LocalName(u.inst), func(c *runtime.State) { exited = *c })
	if exited.Status != "exited" {
		t.Fatalf("status = %s", exited.Status)
	}
	u.a.smu.Lock()
	u.a.upgrading[u.inst] = true // pretend a goroutine drives it
	u.a.smu.Unlock()
	for i := 0; i < 3; i++ {
		u.clk.Add(time.Minute)
		u.tick()
	}
	if got := u.rt.Count("start " + LocalName(u.inst)); got != 0 {
		t.Errorf("Tick started the old container %d times during an open upgrade", got)
	}
	u.noViolations()
}

// A teardown wins in any phase: every container of the instance goes, the
// journal with them, and no result is recorded.
func TestTeardownDuringUpgrade(t *testing.T) {
	for _, mode := range []string{"before", "after"} {
		for n := 1; n <= 8; n++ {
			for _, bad := range []bool{false, true} {
				name := mode + "/" + string(rune('0'+n))
				if bad {
					name += "/bad"
				}
				t.Run(name, func(t *testing.T) {
					u := newUp(t)
					target := newRef
					if bad {
						target = badRef
					}
					if mode == "before" {
						u.rt.CrashBefore(n)
					} else {
						u.rt.CrashAfter(n)
					}
					u.mustUpgrade("up-1", target)
					u.a.Wait()
					u.restartAgent()
					if _, err := u.teardown(u.inst, "td-1"); err != nil {
						t.Fatal(err)
					}
					for i := 0; i < 5; i++ {
						u.a.Wait()
						u.tick()
					}
					if got := u.mine(); len(got) != 0 {
						t.Errorf("containers left: %+v", got)
					}
					if _, err := os.Stat(u.a.journalPath(u.inst)); !os.IsNotExist(err) {
						t.Errorf("journal left: %v", err)
					}
					if _, err := os.Stat(u.a.dataDir(u.inst)); !os.IsNotExist(err) {
						t.Errorf("data dir left: %v", err)
					}
					if st := u.status(u.inst); st.Observed != agentv1.ObservedGone || st.Upgrade != nil {
						t.Errorf("status = %+v", st)
					}
					u.noViolations()
				})
			}
		}
	}
}

// A teardown while the background run is mid-way (not crashed): it stops.
func TestTeardownWinsOverALiveUpgrade(t *testing.T) {
	u := newUp(t)
	u.sched[newID] = func(time.Duration) int { return 503 }
	var once sync.Once
	u.onSleep = func() {
		once.Do(func() {
			if _, err := u.teardown(u.inst, "td-1"); err != nil {
				t.Error(err)
			}
		})
	}
	u.mustUpgrade("up-1", newRef)
	for i := 0; i < 3; i++ {
		u.a.Wait()
		u.tick()
	}
	if got := u.mine(); len(got) != 0 {
		t.Errorf("containers left: %+v", got)
	}
	if _, err := os.Stat(u.a.journalPath(u.inst)); !os.IsNotExist(err) {
		t.Errorf("journal left: %v", err)
	}
	u.noViolations()
}

func TestStatusBetweenRenameAndCreate(t *testing.T) {
	u := newUp(t)
	u.rt.CrashAfter(2) // old renamed to -prev; nothing at the instance's name
	u.mustUpgrade("up-1", newRef)
	u.a.Wait()
	u.restartAgent()
	if u.has(LocalName(u.inst)) {
		t.Fatal("setup: a container has the instance's name")
	}
	st := u.status(u.inst)
	if st.Observed != agentv1.ObservedProvisioning || st.Upgrade == nil || st.Upgrade.Phase == agentv1.UpgradeDone {
		t.Errorf("status = %+v", st)
	}
	// The heartbeat still holds the instance.
	hb, err := u.a.Tick(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	u.a.Wait()
	if len(hb.Instances) != 1 || hb.Instances[0].Instance != u.inst || hb.Used != 1 {
		t.Errorf("heartbeat = %+v used=%d", hb.Instances, hb.Used)
	}
}

func TestUpgradeReportIsDurable(t *testing.T) {
	u := newUp(t)
	u.mustUpgrade("up-1", badRef)
	u.a.Wait()
	u.restartAgent()
	hb := u.tick()
	if got := hb.Instances[0].Upgrade; got == nil || got.Key != "up-1" || got.Outcome != agentv1.UpgradeRolledBack {
		t.Errorf("after a restart the report = %+v", got)
	}
}

func TestSetAllowedImages(t *testing.T) {
	u := newUp(t, func(c *Config) { c.AllowedImages = []string{imgRef} })
	_, err := u.upgrade("up-1", newRef)
	wantErr(t, err, errorsv1.CodeFailedPrecondition, ReasonImageNotAllowed)
	if hb := u.tick(); len(hb.Images) != 1 || hb.Images[0] != imgRef {
		t.Errorf("images = %v", hb.Images)
	}

	if err := u.a.SetAllowedImages([]string{imgRef, newRef}); err != nil {
		t.Fatal(err)
	}
	if hb := u.tick(); len(hb.Images) != 2 {
		t.Errorf("images after reload = %v", hb.Images)
	}
	if _, err := u.upgrade("up-1", newRef); err != nil {
		t.Fatalf("after reload: %v", err)
	}
	u.a.Wait()
	u.wantOutcome(u.journal(), agentv1.UpgradeSucceeded, "")

	// A bad list changes nothing.
	if err := u.a.SetAllowedImages([]string{"nginx:latest"}); err == nil {
		t.Error("an unpinned entry was accepted")
	}
	if !u.a.allowedImage(newRef) || !u.a.allowedImage(imgRef) {
		t.Error("a refused reload changed the list")
	}
	// Removing an entry stops new commands for it; the running one stays.
	if err := u.a.SetAllowedImages([]string{newRef}); err != nil {
		t.Fatal(err)
	}
	_, err = u.upgrade("up-2", imgRef)
	wantErr(t, err, errorsv1.CodeFailedPrecondition, ReasonImageNotAllowed)
	u.wantRunning(newID)
}
