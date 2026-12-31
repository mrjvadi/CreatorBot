package agent

import (
	"context"
	"testing"
	"time"

	agentv1 "github.com/mrjvadi/platform-contracts/agent/v1"
	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"

	"github.com/mrjvadi/agentmanager/internal/runtime"
)

func TestTickRestartsANonFinalExitedContainer(t *testing.T) {
	r := newRig(t)
	r.mustProvision("a", "k1")
	r.rt.Exit(LocalName("a"), 1)
	hb := r.tick()
	if n := r.rt.Count("start " + LocalName("a")); n != 2 {
		t.Fatalf("starts = %d, want 2 (provision + restart)", n)
	}
	if st, _ := r.rt.Container(LocalName("a")); st.Status != "running" {
		t.Fatalf("status = %s", st.Status)
	}
	// Just restarted: reported from its new state, with the grace period in force.
	if got := hb.Instances[0]; got.Observed == agentv1.ObservedFailed {
		t.Fatalf("instance = %+v", got)
	}
}

func TestTickDoesNotRestartAFinalExit(t *testing.T) {
	for _, code := range []int{78, 69} {
		r := newRig(t)
		r.mustProvision("a", "k1")
		r.rt.Exit(LocalName("a"), code)
		hb := r.tick()
		if n := r.rt.Count("start " + LocalName("a")); n != 1 {
			t.Fatalf("exit %d: starts = %d", code, n)
		}
		if hb.Instances[0].Observed != agentv1.ObservedFailed {
			t.Fatalf("exit %d: %+v", code, hb.Instances[0])
		}
	}
}

func TestTickDoesNotRestartACrashLoop(t *testing.T) {
	r := newRig(t)
	r.mustProvision("a", "k1")
	r.rt.Mutate(LocalName("a"), func(s *runtime.State) { s.Status, s.ExitCode, s.RestartCount = "exited", 1, 5 })
	hb := r.tick()
	if r.rt.Count("start "+LocalName("a")) != 1 || hb.Instances[0].Reason != StatusCrashLoop {
		t.Fatalf("calls %v, instance %+v", r.rt.Calls(), hb.Instances[0])
	}
}

func TestTickBacksOffExponentiallyBetweenRestarts(t *testing.T) {
	r := newRig(t) // base 10s, max 1m
	r.mustProvision("a", "k1")
	starts := func() int { return r.rt.Count("start " + LocalName("a")) }

	r.rt.Exit(LocalName("a"), 1)
	r.tick() // attempt 1 at once; next wait 10s
	if starts() != 2 {
		t.Fatalf("starts = %d", starts())
	}
	r.rt.Exit(LocalName("a"), 1)
	r.tick() // too soon
	if starts() != 2 {
		t.Fatalf("restarted inside the backoff: %d", starts())
	}
	r.clk.Add(10 * time.Second)
	r.tick() // attempt 2; next wait 20s
	if starts() != 3 {
		t.Fatalf("starts = %d", starts())
	}
	r.rt.Exit(LocalName("a"), 1)
	r.clk.Add(10 * time.Second)
	r.tick() // only 10s of the 20s
	if starts() != 3 {
		t.Fatalf("backoff did not double: %d", starts())
	}
	r.clk.Add(10 * time.Second)
	r.tick()
	if starts() != 4 {
		t.Fatalf("starts = %d", starts())
	}
}

func TestTheBackoffIsCapped(t *testing.T) {
	r := newRig(t)
	r.mustProvision("a", "k1")
	for i := 0; i < 8; i++ { // 10,20,40,60,60...
		r.rt.Exit(LocalName("a"), 1)
		r.tick()
		r.clk.Add(time.Minute)
	}
	before := r.rt.Count("start " + LocalName("a"))
	r.rt.Exit(LocalName("a"), 1)
	r.tick()
	if r.rt.Count("start "+LocalName("a")) != before+1 {
		t.Fatal("after the cap, a wait of MaxRestartBackoff must be enough")
	}
}

func TestSeeingTheContainerRunningResetsTheBackoff(t *testing.T) {
	r := newRig(t)
	r.mustProvision("a", "k1")
	r.rt.Exit(LocalName("a"), 1)
	r.tick()
	r.tick() // observed running → state reset
	r.rt.Exit(LocalName("a"), 1)
	r.tick()
	if n := r.rt.Count("start " + LocalName("a")); n != 3 {
		t.Fatalf("starts = %d, want an immediate restart after a healthy spell", n)
	}
}

func TestTickStartsAContainerThatWasCreatedButNeverStarted(t *testing.T) {
	r := newRig(t)
	r.mustProvision("a", "k1")
	r.rt.Mutate(LocalName("a"), func(s *runtime.State) { s.Status = "created" })
	r.tick()
	if st, _ := r.rt.Container(LocalName("a")); st.Status != "running" {
		t.Fatalf("status = %s", st.Status)
	}
}

func TestTickNeverRestartsATombstonedContainer(t *testing.T) {
	r := newRig(t)
	r.mustProvision("a", "k1")
	r.rt.Exit(LocalName("a"), 1)
	writeFile(t, r.tombstone("a"), `{}`)
	r.tick()
	if r.rt.Count("start "+LocalName("a")) != 1 {
		t.Fatalf("calls: %v", r.rt.Calls())
	}
}

func TestTickIgnoresContainersThatAreNotManaged(t *testing.T) {
	r := newRig(t)
	r.rt.AddContainer(runtime.State{Name: "postgres", Status: "exited", ExitCode: 1, Labels: map[string]string{}})
	hb := r.tick()
	if len(r.rt.Calls()) != 0 || len(hb.Instances) != 0 || hb.Used != 0 {
		t.Fatalf("calls %v, hb %+v", r.rt.Calls(), hb)
	}
}

func TestTickWithTheEngineDownIsUnavailable(t *testing.T) {
	r := newRig(t)
	r.rt.SetUnavailable(true)
	_, err := r.a.Tick(t.Context())
	wantErr(t, err, errorsv1.CodeUnavailable, "")
}

// ── heartbeat ─────────────────────────────────────────────────────────────

func TestAnEmptyServersHeartbeatIsValidAndNeverHasNilLists(t *testing.T) {
	r := newRig(t)
	hb := r.tick()
	if err := hb.Validate(); err != nil {
		t.Fatal(err)
	}
	if hb.Images == nil || hb.Instances == nil {
		t.Fatal("nil lists marshal to null, which consumers do not expect")
	}
	if hb.Server != "s1" || hb.Region != "eu" || hb.Capacity != 3 || hb.Used != 0 || hb.At != r.clk.Now() {
		t.Fatalf("hb = %+v", hb)
	}
	if !hb.Holds(imgRef) {
		t.Fatal("heartbeat does not hold the present image")
	}
}

func TestHeartbeatUsedCountsManagedContainersWithoutATombstone(t *testing.T) {
	r := newRig(t)
	r.mustProvision("a", "k1")
	r.mustProvision("b", "k2")
	r.rt.AddContainer(runtime.State{Name: "redis", Status: "running"})
	writeFile(t, r.tombstone("b"), `{}`)
	r.rt.Mutate(LocalName("b"), func(s *runtime.State) { s.Status = "running" })
	// Hold the teardown so b is still listed.
	block := make(chan struct{})
	r.rt.BeforeStop = func(string) { <-block }
	hb, err := r.a.Tick(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if hb.Used != 1 || len(hb.Instances) != 2 {
		t.Fatalf("Used %d, instances %+v", hb.Used, hb.Instances)
	}
	var b agentv1.InstanceStatus
	for _, i := range hb.Instances {
		if i.Instance == "b" {
			b = i
		}
	}
	if b.Observed != agentv1.ObservedStopped {
		t.Fatalf("b = %+v", b)
	}
	close(block)
	r.a.Wait()
}

func TestHeartbeatMemoryIsTheSmallerOfHostAndBudgetRemaining(t *testing.T) {
	r := newRig(t, func(c *Config) { c.MemoryBudgetMB = 1000 })
	r.mem = 5000
	r.mustProvision("a", "k1") // 256
	if hb := r.tick(); hb.MemoryFreeMB != 744 {
		t.Fatalf("MemoryFreeMB = %d, want budget remaining 744", hb.MemoryFreeMB)
	}
	r.mem = 300
	if hb := r.tick(); hb.MemoryFreeMB != 300 {
		t.Fatalf("MemoryFreeMB = %d, want host 300", hb.MemoryFreeMB)
	}
}

func TestHeartbeatMemoryNeverGoesNegative(t *testing.T) {
	r := newRig(t, func(c *Config) { c.MemoryBudgetMB = 100 })
	r.rt.AddContainer(runtime.State{Name: LocalName("x"), Status: "running", MemoryBytes: 512 << 20,
		Labels: map[string]string{LabelManaged: "true", LabelInstance: "x"}})
	hb := r.tick()
	if hb.MemoryFreeMB != 0 || hb.Validate() != nil {
		t.Fatalf("hb = %+v", hb)
	}
}

func TestHeartbeatMemoryIsZeroWhenTheHostReadingFails(t *testing.T) {
	r := newRig(t)
	r.memErr = os_errExample
	hb := r.tick()
	if hb.MemoryFreeMB != 0 {
		t.Fatalf("MemoryFreeMB = %d", hb.MemoryFreeMB)
	}
}

func TestZeroBudgetMeansOnlyTheHostLimits(t *testing.T) {
	r := newRig(t, func(c *Config) { c.MemoryBudgetMB = 100000 })
	r.mem = 777
	if hb := r.tick(); hb.MemoryFreeMB != 777 {
		t.Fatalf("MemoryFreeMB = %d", hb.MemoryFreeMB)
	}
}

func TestHeartbeatImagesAreOnlyAllowedImagesThatArePresent(t *testing.T) {
	missing := "registry.example/missing@sha256:" + "d1d1d1d1d1d1d1d1d1d1d1d1d1d1d1d1d1d1d1d1d1d1d1d1d1d1d1d1d1d1d1d1"[:64]
	r := newRig(t, func(c *Config) { c.AllowedImages = []string{missing, imgRef, imgRef} })
	r.rt.AddImage(runtime.Image{ID: "sha256:" + "9"[:1], RepoDigests: []string{"registry.example/unlisted@sha256:" + missing[len(missing)-64:]}})
	hb := r.tick()
	if len(hb.Images) != 1 || hb.Images[0] != imgRef {
		t.Fatalf("Images = %v", hb.Images)
	}
}

func TestHeartbeatCarriesDrainingAndEveryInstanceSorted(t *testing.T) {
	r := newRig(t, func(c *Config) { c.Draining = true })
	for _, id := range []string{"c", "a", "b"} {
		r.rt.AddContainer(runtime.State{Name: LocalName(id), Status: "created",
			Labels: map[string]string{LabelManaged: "true", LabelInstance: id}})
	}
	hb := r.tick()
	if !hb.Draining || len(hb.Instances) != 3 || hb.Instances[0].Instance != "a" || hb.Instances[2].Instance != "c" {
		t.Fatalf("hb = %+v", hb)
	}
	if err := hb.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestHeartbeatReportsAHealthyInstanceRunningFromTheTickProbe(t *testing.T) {
	r := newRig(t)
	r.mustProvision("a", "k1")
	hb := r.tick()
	if hb.Instances[0].Observed != agentv1.ObservedRunning {
		t.Fatalf("instance = %+v", hb.Instances[0])
	}
	r.probe.set(500, nil)
	r.clk.Add(time.Second)
	hb = r.tick()
	if hb.Instances[0].Observed != agentv1.ObservedProvisioning {
		t.Fatalf("instance = %+v", hb.Instances[0])
	}
}

func TestTickForgetsProbesOfInstancesNoLongerRunning(t *testing.T) {
	r := newRig(t)
	r.mustProvision("a", "k1")
	r.tick()
	r.rt.Exit(LocalName("a"), 78)
	r.tick()
	r.a.smu.Lock()
	n := len(r.a.probes)
	r.a.smu.Unlock()
	if n != 0 {
		t.Fatalf("%d stale probes cached", n)
	}
}

func TestOneInstancesCommandDoesNotBlockAnotherInstancesStatus(t *testing.T) {
	r := newRig(t)
	block := make(chan struct{})
	r.rt.BeforeCreate = func(s runtime.Spec) {
		if s.Name == LocalName("slow") {
			<-block
		}
	}
	done := make(chan struct{})
	go func() { r.provision("slow", "k"); close(done) }()
	time.Sleep(20 * time.Millisecond)
	if st := r.status("fast"); st.Observed != agentv1.ObservedUnknown {
		t.Fatalf("status = %+v", st)
	}
	close(block)
	<-done
}

func TestHeartbeatCarriesHostFacts(t *testing.T) {
	r := newRig(t)
	r.deps.Host = func() HostFacts {
		return HostFacts{MemTotalMB: 8192, MemAvailableMB: 3700, CPUCount: 4, Load1: 0.5, Load5: 0.4}
	}
	a, err := New(r.cfg, r.deps)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	hb, err := a.Tick(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !hb.HostKnown() || hb.MemAvailableMB != 3700 || hb.CPUCount != 4 || hb.Load1 != 0.5 {
		t.Fatalf("heartbeat host facts = %+v", hb)
	}
}
