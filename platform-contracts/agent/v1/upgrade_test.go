package agentv1

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func goodUpgrade() UpgradeRequest {
	return UpgradeRequest{
		Caller: ok, Key: "up:item-1:1", Instance: "inst:1",
		ArtifactRef: "registry/uploader@sha256:abc", Version: "1.4.0",
	}
}

func TestUpgradeCommandSubjects(t *testing.T) {
	if got := Subject("srv-1", CmdUpgrade); got != "svc.v1.agent.srv-1.upgrade" {
		t.Fatal(got)
	}
	if got := Subject("srv-1", CmdJob); got != "svc.v1.agent.srv-1.job" {
		t.Fatal(got)
	}
}

func TestUpgradeRequestValidate(t *testing.T) {
	if err := goodUpgrade().Validate(); err != nil {
		t.Fatal(err)
	}
	cases := map[string]func(*UpgradeRequest){
		"no caller":     func(r *UpgradeRequest) { r.Caller = Caller{} },
		"no key":        func(r *UpgradeRequest) { r.Key = "" },
		"no instance":   func(r *UpgradeRequest) { r.Instance = "" },
		"tag not hash":  func(r *UpgradeRequest) { r.ArtifactRef = "registry/uploader:latest" },
		"no artifact":   func(r *UpgradeRequest) { r.ArtifactRef = "" },
		"no version":    func(r *UpgradeRequest) { r.Version = "" },
		"memory":        func(r *UpgradeRequest) { r.MemoryMB = -1 },
		"monitor short": func(r *UpgradeRequest) { r.MonitorSeconds = UpgradeMinMonitorSeconds - 1 },
		"monitor long":  func(r *UpgradeRequest) { r.MonitorSeconds = UpgradeMaxMonitorSeconds + 1 },
		"monitor neg":   func(r *UpgradeRequest) { r.MonitorSeconds = -5 },
	}
	for name, mut := range cases {
		r := goodUpgrade()
		mut(&r)
		if r.Validate() == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	// Zero means "the agent's default"; the bounds themselves are allowed.
	for _, m := range []int{0, UpgradeMinMonitorSeconds, UpgradeDefaultMonitorSeconds, UpgradeMaxMonitorSeconds} {
		r := goodUpgrade()
		r.MonitorSeconds = m
		if err := r.Validate(); err != nil {
			t.Errorf("monitor_seconds %d refused: %v", m, err)
		}
	}
	if UpgradeDefaultMonitorSeconds < UpgradeMinMonitorSeconds || UpgradeDefaultMonitorSeconds > UpgradeMaxMonitorSeconds {
		t.Error("the default monitor window is outside its own bounds")
	}
}

func TestUpgradeStatusValidate(t *testing.T) {
	now := time.Now()
	base := UpgradeStatus{Key: "k", Target: "a@sha256:2", Previous: "a@sha256:1", Version: "2", Phase: UpgradeVerifying, StartedAt: now, At: now}
	if err := base.Validate(); err != nil {
		t.Fatalf("an in-progress status was refused: %v", err)
	}
	if base.Finished() {
		t.Error("verifying reads as finished")
	}
	done := base
	done.Phase, done.Outcome = UpgradeDone, UpgradeSucceeded
	if err := done.Validate(); err != nil || !done.Finished() {
		t.Errorf("a succeeded status: %v finished=%v", err, done.Finished())
	}
	rb := base
	rb.Phase, rb.Outcome, rb.Reason = UpgradeDone, UpgradeRolledBack, UpgradeReasonUnhealthy
	if err := rb.Validate(); err != nil {
		t.Errorf("a rolled-back status was refused: %v", err)
	}

	bad := map[string]func(*UpgradeStatus){
		"no key":              func(u *UpgradeStatus) { u.Key = "" },
		"no target":           func(u *UpgradeStatus) { u.Target = "" },
		"no phase":            func(u *UpgradeStatus) { u.Phase = "" },
		"outcome in progress": func(u *UpgradeStatus) { u.Outcome = UpgradeSucceeded },
		"done without result": func(u *UpgradeStatus) { u.Phase = UpgradeDone },
		"unknown outcome":     func(u *UpgradeStatus) { u.Phase, u.Outcome = UpgradeDone, "maybe" },
		"rolled back no why":  func(u *UpgradeStatus) { u.Phase, u.Outcome = UpgradeDone, UpgradeRolledBack },
		"failed no why":       func(u *UpgradeStatus) { u.Phase, u.Outcome = UpgradeDone, UpgradeFailed },
	}
	for name, mut := range bad {
		u := base
		mut(&u)
		if u.Validate() == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestJobRequestValidate(t *testing.T) {
	good := JobRequest{Caller: ok, Key: "mig:v1:s1", Kind: JobMigrate, Product: "uploader", Version: "1.4.0", ArtifactRef: "u@sha256:abc"}
	if err := good.Validate(); err != nil {
		t.Fatal(err)
	}
	for name, mut := range map[string]func(*JobRequest){
		"no caller":    func(r *JobRequest) { r.Caller = Caller{} },
		"no key":       func(r *JobRequest) { r.Key = "" },
		"unknown kind": func(r *JobRequest) { r.Kind = "shell" },
		"no kind":      func(r *JobRequest) { r.Kind = "" },
		"no product":   func(r *JobRequest) { r.Product = "" },
		"no version":   func(r *JobRequest) { r.Version = "" },
		"tag not hash": func(r *JobRequest) { r.ArtifactRef = "u:latest" },
		"timeout neg":  func(r *JobRequest) { r.TimeoutSeconds = -1 },
		"timeout big":  func(r *JobRequest) { r.TimeoutSeconds = JobMaxTimeoutSeconds + 1 },
	} {
		r := good
		mut(&r)
		if r.Validate() == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

// Wire names are the contract: a renamed field breaks creator and the panel.
func TestUpgradeWireNames(t *testing.T) {
	now := time.Now()
	hb := Heartbeat{
		Server: "s", At: now,
		Instances: []InstanceStatus{{
			Instance: "i", Observed: ObservedProvisioning, ObservedAt: now,
			Upgrade: &UpgradeStatus{Key: "k", Target: "t", Previous: "p", Version: "v", Phase: UpgradeDone, Outcome: UpgradeRolledBack, Reason: UpgradeReasonUnhealthy, StartedAt: now, At: now},
		}},
		Jobs: []JobStatus{{Key: "j", Kind: JobMigrate, Product: "p", Version: "v", ArtifactRef: "a@sha256:1", State: JobFailed, Reason: JobReasonTimeout, StartedAt: now, FinishedAt: now}},
	}
	b, err := json.Marshal(hb)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`"upgrade":{`, `"phase":"done"`, `"outcome":"rolled_back"`, `"reason":"unhealthy"`, `"previous":"p"`,
		`"jobs":[{`, `"kind":"migrate"`, `"state":"failed"`, `"finished_at"`,
	} {
		if !strings.Contains(string(b), want) {
			t.Errorf("heartbeat wire lacks %s: %s", want, b)
		}
	}
	// Additive: a heartbeat from an agent that predates this file carries
	// neither field and must still decode and validate.
	old := `{"server":"s","region":"","capacity":1,"used":0,"memory_free_mb":1,"images":[],"instances":[{"instance":"i","observed":"running","observed_at":"2026-01-01T00:00:00Z"}],"at":"2026-01-01T00:00:00Z"}`
	var h Heartbeat
	if err := json.Unmarshal([]byte(old), &h); err != nil || h.Validate() != nil {
		t.Fatalf("an old heartbeat no longer decodes: %v / %v", err, h.Validate())
	}
	if h.Instances[0].Upgrade != nil || h.Jobs != nil {
		t.Error("absent fields decoded as present")
	}
	// A status without an upgrade omits the field instead of sending null.
	b, _ = json.Marshal(InstanceStatus{Instance: "i", Observed: ObservedRunning, ObservedAt: now})
	if strings.Contains(string(b), "upgrade") {
		t.Errorf("an instance with no upgrade carries the field: %s", b)
	}
}

func TestUpgradeAndJobReasonsAreStableWords(t *testing.T) {
	// These strings are matched by creator and shown by the panel; changing
	// one is a new contract version (PC-01).
	for _, p := range [][2]string{
		{UpgradeReasonUnhealthy, "unhealthy"}, {UpgradeReasonUnstable, "unstable"}, {UpgradeReasonCrashLoop, "crash_loop"},
		{UpgradeReasonConfigInvalid, "config_invalid"}, {UpgradeReasonUnsupported, "unsupported"},
		{UpgradeReasonStartFailed, "start_failed"}, {UpgradeReasonStopFailed, "stop_failed"},
		{UpgradeReasonImageNotPresent, "image_not_present"}, {UpgradeReasonRollbackUnhealthy, "rollback_unhealthy"},
		{UpgradeReasonPreviousLost, "previous_lost"}, {UpgradeReasonInstanceGone, "instance_gone"},
		{JobReasonMigrateFailed, "migrate_failed"}, {JobReasonConfigInvalid, "config_invalid"}, {JobReasonLocked, "locked"},
		{JobReasonTimeout, "timeout"}, {JobReasonKilled, "killed"}, {JobReasonStartFailed, "start_failed"},
		{ReasonUpgradeInProgress, "upgrade_in_progress"}, {ReasonJobInProgress, "job_in_progress"},
		{ReasonReconfigureInProgress, "reconfigure_in_progress"}, {ReasonImageNotAllowed, "image_not_allowed"},
	} {
		got, want := p[0], p[1]
		if got != want {
			t.Errorf("reason %q changed to %q", want, got)
		}
	}
}

func TestUpgradeRequestSettingsMustBeJSON(t *testing.T) {
	r := goodUpgrade()
	r.Settings = json.RawMessage(`{"bot_token":"x"}`)
	if err := r.Validate(); err != nil {
		t.Fatal(err)
	}
	r.Settings = json.RawMessage(`{bot_token`)
	err := r.Validate()
	if err == nil {
		t.Fatal("broken settings accepted")
	}
	if strings.Contains(err.Error(), "bot_token") {
		t.Fatalf("the error echoes the settings: %v", err)
	}
	// Old agents and old callers: a request without settings is unchanged.
	b, _ := json.Marshal(goodUpgrade())
	if strings.Contains(string(b), "settings") {
		t.Fatalf("an empty Settings must not appear on the wire: %s", b)
	}
}
