package agent

import (
	"errors"
	"strings"
	"testing"
	"time"

	agentv1 "github.com/mrjvadi/platform-contracts/agent/v1"
	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"

	"github.com/mrjvadi/agentmanager/internal/runtime"
)

func TestAnInstanceTheAgentNeverHeardOfIsUnknownNotAnError(t *testing.T) {
	r := newRig(t)
	st := r.status("nobody")
	if st.Observed != agentv1.ObservedUnknown || st.ObservedAt != r.clk.Now() {
		t.Fatalf("status = %+v", st)
	}
}

func TestAHealthyRunningInstanceIsRunningWithItsAdminURLAndArtifact(t *testing.T) {
	r := newRig(t)
	r.mustProvision("a", "k1")
	st := r.status("a")
	if st.Observed != agentv1.ObservedRunning || st.AdminURL != "http://"+LocalName("a")+":8081" || st.ArtifactRef != imgRef || st.Reason != "" {
		t.Fatalf("status = %+v", st)
	}
	if st.ObservedAt != r.clk.Now() {
		t.Fatalf("ObservedAt = %v, want the agent's clock", st.ObservedAt)
	}
	if got := r.probe.urls[0]; got != "http://"+LocalName("a")+":8080/healthz" {
		t.Fatalf("probed %q", got)
	}
}

func TestACreatedOrRestartingContainerIsProvisioning(t *testing.T) {
	r := newRig(t)
	for _, s := range []string{"created", "restarting"} {
		r.mustProvision("a", "k1")
		r.rt.Mutate(LocalName("a"), func(c *runtime.State) { c.Status = s })
		if st := r.status("a"); st.Observed != agentv1.ObservedProvisioning {
			t.Fatalf("%s → %+v", s, st)
		}
	}
}

func TestARunningContainerFailingItsProbeWithinGraceIsProvisioning(t *testing.T) {
	r := newRig(t)
	r.mustProvision("a", "k1")
	r.probe.set(503, nil)
	r.clk.Add(time.Minute) // grace is 2m
	st := r.status("a")
	if st.Observed != agentv1.ObservedProvisioning || st.Reason != "" || st.AdminURL != "" {
		t.Fatalf("status = %+v", st)
	}
}

func TestARunningContainerFailingItsProbeAfterGraceIsFailedUnhealthy(t *testing.T) {
	r := newRig(t)
	r.mustProvision("a", "k1")
	r.probe.set(0, errors.New("connection refused"))
	r.clk.Add(3 * time.Minute)
	st := r.status("a")
	if st.Observed != agentv1.ObservedFailed || st.Reason != StatusUnhealthy {
		t.Fatalf("status = %+v", st)
	}
}

func TestAnyStatusButTwoHundredIsUnhealthy(t *testing.T) {
	r := newRig(t)
	r.mustProvision("a", "k1")
	r.clk.Add(time.Hour)
	for _, code := range []int{201, 204, 301, 404, 500} {
		r.probe.set(code, nil)
		r.clk.Add(time.Hour) // outdate the cache
		if st := r.status("a"); st.Observed != agentv1.ObservedFailed {
			t.Errorf("probe %d → %s", code, st.Observed)
		}
	}
}

func TestWithHealthProbingOffRunningIsRunning(t *testing.T) {
	r := newRig(t, func(c *Config) { c.HealthProbe = false })
	r.mustProvision("a", "k1")
	r.probe.set(500, nil)
	if st := r.status("a"); st.Observed != agentv1.ObservedRunning {
		t.Fatalf("status = %+v", st)
	}
	if r.probe.count() != 0 {
		t.Fatal("probed although HealthProbe is off")
	}
}

func TestAFreshProbeFromTickIsReusedAndAStaleOneIsNot(t *testing.T) {
	r := newRig(t)
	r.mustProvision("a", "k1")
	r.tick()
	n := r.probe.count()
	r.clk.Add(10 * time.Second) // under 3 × 5s
	r.status("a")
	if r.probe.count() != n {
		t.Fatal("a fresh cached probe was not reused")
	}
	r.clk.Add(10 * time.Second) // now 20s old
	r.status("a")
	if r.probe.count() != n+1 {
		t.Fatalf("a stale probe was not retaken: %d → %d", n, r.probe.count())
	}
}

func TestExitedStatesFollowTheExitCode(t *testing.T) {
	cases := []struct {
		name    string
		code    int
		restart int
		want    agentv1.Observed
		reason  string
	}{
		{"config invalid is final", 78, 0, agentv1.ObservedFailed, StatusConfigInvalid},
		{"unsupported is final", 69, 0, agentv1.ObservedFailed, StatusUnsupported},
		{"restart budget spent is a crash loop", 1, 5, agentv1.ObservedFailed, StatusCrashLoop},
		{"restart budget remaining will be retried", 1, 2, agentv1.ObservedProvisioning, ""},
		{"a killed container will be restarted", 137, 0, agentv1.ObservedProvisioning, ""},
		{"a clean exit is never a crash loop", 0, 9, agentv1.ObservedProvisioning, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := newRig(t)
			r.mustProvision("a", "k1")
			r.rt.Mutate(LocalName("a"), func(s *runtime.State) { s.Status, s.ExitCode, s.RestartCount = "exited", c.code, c.restart })
			st := r.status("a")
			if st.Observed != c.want || st.Reason != c.reason {
				t.Fatalf("status = %+v", st)
			}
		})
	}
}

func TestADeadContainerIsFailed(t *testing.T) {
	r := newRig(t)
	r.mustProvision("a", "k1")
	r.rt.Mutate(LocalName("a"), func(s *runtime.State) { s.Status = "dead" })
	if st := r.status("a"); st.Observed != agentv1.ObservedFailed || st.Reason != StatusDead {
		t.Fatalf("status = %+v", st)
	}
}

func TestAReasonIsNeverRawOutput(t *testing.T) {
	allowed := map[string]bool{"": true, StatusConfigInvalid: true, StatusUnsupported: true, StatusCrashLoop: true,
		StatusUnhealthy: true, StatusDead: true, StatusPaused: true}
	r := newRig(t)
	r.mustProvision("a", "k1")
	r.probe.set(500, errors.New("secret detail from the product"))
	r.clk.Add(time.Hour)
	st := r.status("a")
	if !allowed[st.Reason] || strings.Contains(st.Reason, "secret") {
		t.Fatalf("reason = %q", st.Reason)
	}
}

func TestStatusOfAContainerThatIsNotManagedIsUnknown(t *testing.T) {
	r := newRig(t)
	r.rt.AddContainer(runtime.State{Name: LocalName("a"), Status: "running", Labels: map[string]string{}})
	if st := r.status("a"); st.Observed != agentv1.ObservedUnknown {
		t.Fatalf("status = %+v", st)
	}
}

func TestStatusWithTheEngineDownIsUnavailable(t *testing.T) {
	r := newRig(t)
	r.rt.SetUnavailable(true)
	_, err := r.a.Status(t.Context(), agentv1.StatusRequest{Caller: creator(), Instance: "a"})
	wantErr(t, err, errorsv1.CodeUnavailable, "")
}

func TestAnInstanceIdThatCouldClimbOutIsRefusedByStatus(t *testing.T) {
	r := newRig(t)
	_, err := r.a.Status(t.Context(), agentv1.StatusRequest{Caller: creator(), Instance: "../x"})
	wantErr(t, err, errorsv1.CodeInvalidArgument, "")
}
