package agent

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	agentv1 "github.com/mrjvadi/platform-contracts/agent/v1"
	productv1 "github.com/mrjvadi/platform-contracts/product/v1"

	"github.com/mrjvadi/agentmanager/internal/runtime"
)

const (
	newDigest = "sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	newRef    = "registry.example/uploader@" + newDigest
	newID     = "sha256:3333333333333333333333333333333333333333333333333333333333333333"
	badDigest = "sha256:cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"
	badRef    = "registry.example/uploader@" + badDigest
	badID     = "sha256:4444444444444444444444444444444444444444444444444444444444444444"
)

// urig is a rig with one provisioned, healthy instance on imgRef, two more
// images on the machine (newRef answers health, badRef by default does not),
// invariant checks on every engine call, and a prober that answers by what is
// actually running under the container's name.
type urig struct {
	*rig
	inst string

	mu         sync.Mutex
	violations []string

	// sched answers /healthz by local image id as a function of the time
	// since the container started. Absent means always 200.
	sched map[string]func(elapsed time.Duration) int

	// badSettings, when set, makes a container whose PRODUCT_SETTINGS contain
	// it answer 503: the new token that Telegram refuses.
	badSettings string
}

func newUp(t *testing.T, mutate ...func(*Config)) *urig {
	t.Helper()
	m := func(c *Config) {
		c.AllowedImages = []string{imgRef, newRef, badRef}
		c.UpgradeMonitor, c.UpgradeStable, c.UpgradeProbeEvery, c.UpgradeRollbackWait = 120*time.Second, 15*time.Second, time.Second, 60*time.Second
	}
	r := newRig(t, append([]func(*Config){m}, mutate...)...)
	r.rt.AddImage(runtime.Image{ID: newID, RepoDigests: []string{newRef}})
	r.rt.AddImage(runtime.Image{ID: badID, RepoDigests: []string{badRef}})
	u := &urig{rig: r, inst: "inst:a", sched: map[string]func(time.Duration) int{
		badID: func(time.Duration) int { return 503 },
	}}
	r.probe.fn = u.probeFn
	r.rt.BeforeStart = u.beforeStart
	r.rt.AfterOp = u.afterOp
	r.rt.BeforeRemove = u.beforeRemove
	r.mustProvision(u.inst, "prov-1")
	r.rt.Revive() // forget the provisioning's engine calls
	r.rt.ResetCalls()
	return u
}

func (u *urig) violate(format string, args ...any) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.violations = append(u.violations, fmt.Sprintf(format, args...))
}

func (u *urig) noViolations() {
	u.t.Helper()
	u.mu.Lock()
	defer u.mu.Unlock()
	for _, v := range u.violations {
		u.t.Errorf("invariant: %s", v)
	}
}

func (u *urig) probeFn(url string) (int, error) {
	host := strings.TrimPrefix(url, "http://")
	if i := strings.Index(host, ":"); i >= 0 {
		host = host[:i]
	}
	c, ok := u.rt.Container(host)
	if !ok || c.Status != "running" {
		return 0, errors.New("connection refused")
	}
	if u.badSettings != "" && strings.Contains(envMap(c.Env)[productv1.EnvSettings], u.badSettings) {
		return 503, nil
	}
	if f := u.sched[c.Image]; f != nil {
		return f(u.clk.Now().Sub(c.StartedAt)), nil
	}
	return 200, nil
}

// mine returns the containers that belong to the instance, by name.
func (u *urig) mine() []runtime.State {
	var out []runtime.State
	for _, c := range u.rt.Containers() {
		if c.Labels[LabelInstance] == u.inst {
			out = append(out, c)
		}
	}
	return out
}

func runningState(c runtime.State) bool { return c.Status == "running" || c.Status == "restarting" }

// beforeStart: nothing else of the instance may be running when a container
// of it starts (never two on one token).
func (u *urig) beforeStart(name string) {
	for _, c := range u.mine() {
		if c.Name != name && runningState(c) {
			u.violate("start %s while %s runs", u.alias(name), u.alias(c.Name))
		}
	}
}

func (u *urig) afterOp(call string) {
	n := 0
	for _, c := range u.mine() {
		if runningState(c) {
			n++
		}
	}
	if n > 1 {
		u.violate("%d containers running after %q", n, u.aliasCall(call))
	}
}

// beforeRemove: the previous container is the way back; it may go only when
// the gate has passed.
func (u *urig) beforeRemove(name string) {
	if name != prevName(u.inst) || u.a.tombstoned(u.inst) {
		return
	}
	if j, ok := u.a.readJournal(u.inst); ok && (j.Phase == agentv1.UpgradeVerifying || j.Phase == agentv1.UpgradeRollingBack) {
		u.violate("-prev removed in phase %s", j.Phase)
	}
}

func (u *urig) alias(name string) string {
	switch name {
	case LocalName(u.inst):
		return "cur"
	case prevName(u.inst):
		return "prev"
	case failedName(u.inst):
		return "failed"
	}
	return name
}

func (u *urig) aliasCall(call string) string {
	f := strings.Fields(call)
	for i := 1; i < len(f); i++ {
		f[i] = u.alias(f[i])
	}
	return strings.Join(f, " ")
}

// calls returns the engine's mutating calls with the instance's three names
// shortened to cur, prev and failed.
func (u *urig) calls() []string {
	var out []string
	for _, c := range u.rt.Calls() {
		out = append(out, u.aliasCall(c))
	}
	return out
}

func (u *urig) req(key, ref string) agentv1.UpgradeRequest {
	return agentv1.UpgradeRequest{Caller: creator(), Key: key, Instance: u.inst, ArtifactRef: ref, Version: "2.0.0"}
}

func (u *urig) upgrade(key, ref string) (agentv1.UpgradeReply, error) {
	return u.a.Upgrade(context.Background(), u.req(key, ref))
}

func (u *urig) mustUpgrade(key, ref string) agentv1.UpgradeReply {
	u.t.Helper()
	rep, err := u.upgrade(key, ref)
	if err != nil {
		u.t.Fatalf("Upgrade = %v", err)
	}
	return rep
}

func (u *urig) journal() upgradeJournal {
	u.t.Helper()
	j, ok := u.a.readJournal(u.inst)
	if !ok {
		u.t.Fatal("no journal")
	}
	return j
}

// finished waits for the background work and returns the journal, which must
// have ended.
func (u *urig) finished() upgradeJournal {
	u.t.Helper()
	u.a.Wait()
	j := u.journal()
	if j.open() {
		u.t.Fatalf("upgrade still open in phase %s", j.Phase)
	}
	return j
}

// converge ticks, as a restarted agent does, until the journal has ended.
func (u *urig) converge() upgradeJournal {
	u.t.Helper()
	for i := 0; i < 30; i++ {
		u.a.Wait()
		if j, ok := u.a.readJournal(u.inst); ok && !j.open() {
			return j
		}
		u.clk.Add(5 * time.Second)
		if _, err := u.a.Tick(context.Background()); err != nil {
			u.t.Fatalf("Tick = %v", err)
		}
	}
	u.a.Wait()
	u.t.Fatalf("upgrade did not end: %+v", u.journal().UpgradeStatus)
	return upgradeJournal{}
}

// restartAgent is the agent process dying and a new one starting on the same
// disk and engine.
func (u *urig) restartAgent() {
	u.t.Helper()
	u.a.Close()
	u.rt.Revive()
	u.rt.SetUnavailable(false)
	a, err := New(u.cfg, u.deps)
	if err != nil {
		u.t.Fatal(err)
	}
	u.a = a
	u.t.Cleanup(a.Close)
}

// wantRunning asserts exactly one container of the instance runs, under its
// own name, from image id.
func (u *urig) wantRunning(id string) {
	u.t.Helper()
	var run []runtime.State
	for _, c := range u.mine() {
		if runningState(c) {
			run = append(run, c)
		}
	}
	if len(run) != 1 {
		u.t.Fatalf("%d containers running, want 1: %+v", len(run), u.mine())
	}
	if run[0].Name != LocalName(u.inst) || run[0].Image != id {
		u.t.Fatalf("running %s from %s, want %s from %s", u.alias(run[0].Name), run[0].Image, "cur", id)
	}
}

func (u *urig) has(name string) bool {
	_, ok := u.rt.Container(name)
	return ok
}

func (u *urig) wantOutcome(j upgradeJournal, outcome agentv1.UpgradeOutcome, reason string) {
	u.t.Helper()
	if j.Phase != agentv1.UpgradeDone || j.Outcome != outcome || j.Reason != reason {
		u.t.Fatalf("upgrade = %s/%s/%q, want done/%s/%q", j.Phase, j.Outcome, j.Reason, outcome, reason)
	}
	if err := j.UpgradeStatus.Validate(); err != nil {
		u.t.Fatalf("report invalid: %v", err)
	}
}
