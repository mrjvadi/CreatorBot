package agent

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	agentv1 "github.com/mrjvadi/platform-contracts/agent/v1"
	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
	productv1 "github.com/mrjvadi/platform-contracts/product/v1"

	"github.com/mrjvadi/agentmanager/internal/runtime"
)

func jobReq(key string) agentv1.JobRequest {
	return agentv1.JobRequest{
		Caller: creator(), Key: key, Kind: agentv1.JobMigrate, Product: "uploader",
		Version: "2.0.0", ArtifactRef: newRef,
	}
}

func (u *urig) job(req agentv1.JobRequest) (agentv1.JobReply, error) {
	return u.a.Job(context.Background(), req)
}

func (u *urig) mustJob(key string) agentv1.JobReply {
	u.t.Helper()
	rep, err := u.job(jobReq(key))
	if err != nil {
		u.t.Fatalf("Job = %v", err)
	}
	return rep
}

func (u *urig) jobs() []agentv1.JobStatus {
	u.t.Helper()
	return u.tick().Jobs
}

func TestJobRuns(t *testing.T) {
	u := newUp(t, func(c *Config) { c.Capacity = 1 })
	writeFile(t, filepath.Join(u.envDir, "base.env"), "NATS_URL=nats://x\nPRODUCT_MIGRATE_DSN=postgres://planted\nPRODUCT_JOB=planted\n")
	writeFile(t, filepath.Join(u.envDir, "uploader.migrate.env"),
		"PRODUCT_MIGRATE_DSN=postgres://owner:pw@db/x\nPRODUCT_MIGRATE_LOCK_TIMEOUT=30s\nPRODUCT_VERSION=planted\nPRODUCT_DATA_DIR=/planted\nEXTRA=1\n")

	rep := u.mustJob("job-1")
	if rep.State != agentv1.JobRunning || rep.Duplicate || rep.Key != "job-1" {
		t.Fatalf("reply = %+v", rep)
	}
	spec := u.rt.Specs()[len(u.rt.Specs())-1]
	if spec.Name != jobName("job-1") || !strings.HasPrefix(spec.Name, "job-") || len(spec.Name) != len("job-")+24 {
		t.Errorf("name = %q", spec.Name)
	}
	if len(spec.Cmd) != 1 || spec.Cmd[0] != productv1.MigrateArg || !spec.OneShot || !spec.NoData || spec.Image != newID ||
		spec.MemoryBytes != 256*mib || spec.User != "65532:65532" || spec.Network != "pn" {
		t.Errorf("spec = %+v", spec)
	}
	for k, v := range map[string]string{
		LabelManaged: "true", LabelJob: "migrate", LabelJobKey: "job-1", LabelJobTimeout: "600",
		LabelProduct: "uploader", LabelVersion: "2.0.0", LabelArtifactRef: newRef,
	} {
		if spec.Labels[k] != v {
			t.Errorf("label %s = %q, want %q", k, spec.Labels[k], v)
		}
	}
	if _, ok := spec.Labels[LabelInstance]; ok {
		t.Error("a job carries an instance label")
	}

	env := envMap(spec.Env)
	for k, v := range map[string]string{
		productv1.EnvMigrateDSN: "postgres://owner:pw@db/x", productv1.EnvMigrateLockTimeout: "30s",
		productv1.EnvJob: "migrate", productv1.EnvProduct: "uploader", productv1.EnvVersion: "2.0.0",
		"NATS_URL": "nats://x", "EXTRA": "1",
	} {
		if env[k] != v {
			t.Errorf("env %s = %q, want %q", k, env[k], v)
		}
	}
	for _, k := range []string{productv1.EnvInstanceID, productv1.EnvDataDir, productv1.EnvOwner, productv1.EnvSettings, productv1.EnvHealthAddr} {
		if _, ok := env[k]; ok {
			t.Errorf("a job got the instance variable %s", k)
		}
	}

	// It is not an instance: no capacity (1 of 1 is taken), no instance entry.
	hb := u.tick()
	if hb.Used != 1 || len(hb.Instances) != 1 {
		t.Errorf("Used = %d, instances = %d; a job must not count", hb.Used, len(hb.Instances))
	}
	if len(hb.Jobs) != 1 || hb.Jobs[0].Key != "job-1" || hb.Jobs[0].State != agentv1.JobRunning || hb.Jobs[0].Kind != agentv1.JobMigrate ||
		hb.Jobs[0].Product != "uploader" || hb.Jobs[0].Version != "2.0.0" || hb.Jobs[0].ArtifactRef != newRef || hb.Jobs[0].StartedAt.IsZero() {
		t.Errorf("jobs = %+v", hb.Jobs)
	}
	if err := hb.Validate(); err != nil {
		t.Error(err)
	}
}

func TestJobCredentialNeverReachesAnInstance(t *testing.T) {
	u := newUp(t)
	writeFile(t, filepath.Join(u.envDir, "uploader.migrate.env"), "PRODUCT_MIGRATE_DSN=postgres://owner:pw@db/x\n")
	writeFile(t, filepath.Join(u.envDir, "base.env"), "PRODUCT_MIGRATE_DSN=postgres://planted\nPRODUCT_JOB=planted\n")
	if _, err := u.provision("inst:b", "prov-b"); err != nil {
		t.Fatal(err)
	}
	u.a.Wait()
	b, _ := u.rt.Container(LocalName("inst:b"))
	for _, kv := range b.Env {
		if strings.HasPrefix(kv, productv1.EnvMigrateDSN) || strings.HasPrefix(kv, productv1.EnvJob) {
			t.Errorf("provisioned instance env holds %q", strings.SplitN(kv, "=", 2)[0])
		}
	}
	u.mustUpgrade("up-1", newRef)
	u.a.Wait()
	cur, _ := u.rt.Container(LocalName(u.inst))
	for _, kv := range cur.Env {
		if strings.HasPrefix(kv, productv1.EnvMigrateDSN) || strings.HasPrefix(kv, productv1.EnvJob) {
			t.Errorf("upgraded instance env holds %q", strings.SplitN(kv, "=", 2)[0])
		}
	}
}

func TestJobExitCodes(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(*runtime.State)
		state  agentv1.JobState
		reason string
	}{
		{"0", func(c *runtime.State) { c.ExitCode = 0 }, agentv1.JobSucceeded, ""},
		{"1", func(c *runtime.State) { c.ExitCode = 1 }, agentv1.JobFailed, agentv1.JobReasonMigrateFailed},
		{"2", func(c *runtime.State) { c.ExitCode = 2 }, agentv1.JobFailed, agentv1.JobReasonMigrateFailed},
		{"78", func(c *runtime.State) { c.ExitCode = 78 }, agentv1.JobFailed, agentv1.JobReasonConfigInvalid},
		{"75", func(c *runtime.State) { c.ExitCode = 75 }, agentv1.JobFailed, agentv1.JobReasonLocked},
		{"oom", func(c *runtime.State) { c.ExitCode = 137; c.OOMKilled = true }, agentv1.JobFailed, agentv1.JobReasonKilled},
		{"killed", func(c *runtime.State) { c.ExitCode = 137 }, agentv1.JobFailed, agentv1.JobReasonKilled},
		{"dead", func(c *runtime.State) { c.Status = "dead" }, agentv1.JobFailed, agentv1.JobReasonKilled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			u := newUp(t)
			u.mustJob("job-1")
			u.rt.Mutate(jobName("job-1"), func(c *runtime.State) {
				c.Status, c.FinishedAt = "exited", u.clk.Now()
				tc.mutate(c)
			})
			jobs := u.jobs()
			if len(jobs) != 1 || jobs[0].State != tc.state || jobs[0].Reason != tc.reason {
				t.Fatalf("jobs = %+v, want %s/%q", jobs, tc.state, tc.reason)
			}
			if tc.state != agentv1.JobRunning && jobs[0].FinishedAt.IsZero() && tc.name != "dead" {
				t.Error("a finished job has no FinishedAt")
			}
			// Nobody restarts a one-shot job.
			u.clk.Add(time.Hour - time.Minute)
			u.tick()
			if n := u.rt.Count("start " + jobName("job-1")); n != 1 {
				t.Errorf("the job container was started %d times", n)
			}
		})
	}
}

func TestJobTimeout(t *testing.T) {
	u := newUp(t)
	u.rt.KillCode = 137 // a stop that has to kill, as the engine reports it
	req := jobReq("job-1")
	req.TimeoutSeconds = 30
	if _, err := u.job(req); err != nil {
		t.Fatal(err)
	}
	u.clk.Add(29 * time.Second)
	if jobs := u.jobs(); jobs[0].State != agentv1.JobRunning {
		t.Fatalf("before the deadline: %+v", jobs)
	}
	u.clk.Add(2 * time.Second)
	jobs := u.jobs()
	if len(jobs) != 1 || jobs[0].State != agentv1.JobFailed || jobs[0].Reason != agentv1.JobReasonTimeout {
		t.Fatalf("after the deadline: %+v", jobs)
	}
	if n := u.rt.Count("stop " + jobName("job-1")); n != 1 {
		t.Errorf("stops = %d", n)
	}

	// The default is 600 seconds.
	u2 := newUp(t)
	u2.rt.KillCode = 137
	u2.mustJob("job-1")
	u2.clk.Add(599 * time.Second)
	if jobs := u2.jobs(); jobs[0].State != agentv1.JobRunning {
		t.Fatalf("599s: %+v", jobs)
	}
	u2.clk.Add(2 * time.Second)
	if jobs := u2.jobs(); jobs[0].Reason != agentv1.JobReasonTimeout {
		t.Fatalf("601s: %+v", jobs)
	}
}

func TestJobIdempotencyAndSerialization(t *testing.T) {
	u := newUp(t)
	u.mustJob("job-1")
	again := u.mustJob("job-1")
	if !again.Duplicate || again.State != agentv1.JobRunning {
		t.Errorf("same key = %+v", again)
	}
	if n := u.rt.Count("create " + jobName("job-1")); n != 1 {
		t.Errorf("creates = %d", n)
	}

	// Another key for the same product and kind while it runs.
	_, err := u.job(jobReq("job-2"))
	wantErr(t, err, errorsv1.CodeFailedPrecondition, ReasonJobInProgress)
	// Another product is independent.
	other := jobReq("job-3")
	other.Product = "vpn"
	if _, err := u.job(other); err != nil {
		t.Errorf("another product: %v", err)
	}

	// Finished: the key still answers, and a new key is welcome.
	u.rt.Exit(jobName("job-1"), 0)
	again = u.mustJob("job-1")
	if !again.Duplicate || again.State != agentv1.JobSucceeded {
		t.Errorf("same key after the end = %+v", again)
	}
	if rep, err := u.job(jobReq("job-2")); err != nil || rep.Duplicate {
		t.Errorf("new key after the end = %+v, %v", rep, err)
	}
}

func TestJobRefusals(t *testing.T) {
	t.Run("image not allowed", func(t *testing.T) {
		u := newUp(t)
		req := jobReq("j")
		req.ArtifactRef = "registry.example/other@sha256:" + strings.Repeat("e", 64)
		_, err := u.job(req)
		wantErr(t, err, errorsv1.CodeFailedPrecondition, ReasonImageNotAllowed)
	})
	t.Run("image not present", func(t *testing.T) {
		u := newUp(t)
		u.rt.RemoveImage(newID)
		_, err := u.job(jobReq("j"))
		wantErr(t, err, errorsv1.CodeFailedPrecondition, ReasonImageNotPresent)
	})
	t.Run("no memory", func(t *testing.T) {
		u := newUp(t)
		u.mem = 100
		_, err := u.job(jobReq("j"))
		wantErr(t, err, errorsv1.CodeResourceExhausted, ReasonNoMemory)
	})
	t.Run("bad caller", func(t *testing.T) {
		u := newUp(t)
		req := jobReq("j")
		req.Caller.ServiceID = "wallet"
		_, err := u.job(req)
		wantErr(t, err, errorsv1.CodePermissionDenied, "")
	})
	t.Run("invalid request", func(t *testing.T) {
		u := newUp(t)
		for _, mutate := range []func(*agentv1.JobRequest){
			func(r *agentv1.JobRequest) { r.Key = "" },
			func(r *agentv1.JobRequest) { r.Kind = "backup" },
			func(r *agentv1.JobRequest) { r.ArtifactRef = "x:latest" },
			func(r *agentv1.JobRequest) { r.Product = "../etc" },
			func(r *agentv1.JobRequest) { r.TimeoutSeconds = 99999 },
		} {
			req := jobReq("j")
			mutate(&req)
			_, err := u.job(req)
			wantErr(t, err, errorsv1.CodeInvalidArgument, "")
		}
		if len(u.rt.Calls()) != 0 {
			t.Errorf("engine calls = %v", u.calls())
		}
	})
	t.Run("running jobs hold memory", func(t *testing.T) {
		u := newUp(t, func(c *Config) { c.MemoryBudgetMB = 600 }) // the instance holds 256
		u.mustJob("j1")
		other := jobReq("j2")
		other.Product = "vpn"
		_, err := u.job(other)
		wantErr(t, err, errorsv1.CodeResourceExhausted, ReasonNoMemory)
	})
}

func TestJobStartFailure(t *testing.T) {
	u := newUp(t)
	u.rt.CreateErr = errors.New("no such image")
	rep, err := u.job(jobReq("j"))
	if err != nil || rep.State != agentv1.JobFailed {
		t.Fatalf("reply = %+v, %v", rep, err)
	}
	jobs := u.jobs()
	if len(jobs) != 1 || jobs[0].State != agentv1.JobFailed || jobs[0].Reason != agentv1.JobReasonStartFailed || jobs[0].Key != "j" {
		t.Errorf("jobs = %+v", jobs)
	}
	if again, _ := u.job(jobReq("j")); !again.Duplicate || again.State != agentv1.JobFailed {
		t.Errorf("same key = %+v", again)
	}

	// Created but could not start: the half-made container does not stay.
	u2 := newUp(t)
	u2.rt.StartErr = errors.New("oci error")
	rep, _ = u2.job(jobReq("j"))
	if rep.State != agentv1.JobFailed {
		t.Fatalf("reply = %+v", rep)
	}
	if u2.has(jobName("j")) {
		t.Error("a job container that never started was left")
	}
	// A new key is a new attempt, and the failed one does not block it.
	if rep, err := u2.job(jobReq("j2")); err != nil || rep.State != agentv1.JobRunning {
		t.Errorf("retry with a new key = %+v, %v", rep, err)
	}
}

// A create that timed out may have made the container: it is not a verdict,
// nothing is recorded, and the same key can be sent again.
func TestJobCreateTimeoutIsNotAFailure(t *testing.T) {
	u := newUp(t)
	u.rt.CreateErr = context.DeadlineExceeded
	if _, err := u.job(jobReq("j")); err == nil {
		t.Fatal("a create that timed out must be an error the caller retries")
	}
	if jobs := u.jobs(); len(jobs) != 0 {
		t.Fatalf("a timeout was recorded as a result: %+v", jobs)
	}
	u.rt.CreateErr = nil
	if rep, err := u.job(jobReq("j")); err != nil || rep.State != agentv1.JobRunning {
		t.Errorf("the same key after the engine recovered = %+v, %v", rep, err)
	}
}

func TestJobReaping(t *testing.T) {
	u := newUp(t)
	u.mustJob("j")
	u.rt.Exit(jobName("j"), 0)
	u.clk.Add(59 * time.Minute)
	if jobs := u.jobs(); len(jobs) != 1 || jobs[0].State != agentv1.JobSucceeded {
		t.Fatalf("before the hour: %+v", jobs)
	}
	u.clk.Add(2 * time.Minute)
	if jobs := u.jobs(); len(jobs) != 0 {
		t.Fatalf("after the hour: %+v", jobs)
	}
	if u.has(jobName("j")) {
		t.Error("the finished job container was not removed")
	}

	// A running job is never reaped, however old.
	u.mustJob("k")
	u.clk.Add(10 * time.Hour)
	u.rt.KillCode = 137
	u.tick() // past its allowance it is killed
	u.clk.Add(2 * time.Hour)
	if jobs := u.jobs(); len(jobs) != 0 {
		t.Errorf("a killed job after retention: %+v", jobs)
	}

	// So is the memory of a job that never got a container.
	u.rt.CreateErr = errors.New("x")
	_, _ = u.job(jobReq("never"))
	if jobs := u.jobs(); len(jobs) != 1 {
		t.Fatalf("jobs = %+v", jobs)
	}
	u.clk.Add(2 * time.Hour)
	if jobs := u.jobs(); len(jobs) != 0 {
		t.Errorf("start-failure record kept: %+v", jobs)
	}
}

// §4.6: the record is the container; a restarted agent reports the same.
func TestJobSurvivesAnAgentRestart(t *testing.T) {
	u := newUp(t)
	u.mustJob("j")
	u.rt.Exit(jobName("j"), 75)
	u.restartAgent()
	jobs := u.jobs()
	if len(jobs) != 1 || jobs[0].Key != "j" || jobs[0].Reason != agentv1.JobReasonLocked {
		t.Fatalf("after a restart: %+v", jobs)
	}
	// A running one keeps its allowance across the restart.
	u2 := newUp(t)
	u2.mustJob("j")
	u2.restartAgent()
	if rep := u2.mustJob("j"); !rep.Duplicate || rep.State != agentv1.JobRunning {
		t.Errorf("duplicate after a restart = %+v", rep)
	}
}

// A job container whose Start never happened (the agent died between the two
// calls) is started by Tick.
func TestJobCreatedButNeverStartedIsStarted(t *testing.T) {
	u := newUp(t)
	u.rt.AddContainer(runtime.State{
		Name: jobName("j"), Image: newID, Status: "created",
		Labels: map[string]string{
			LabelManaged: "true", LabelJob: "migrate", LabelJobKey: "j", LabelJobTimeout: "600",
			LabelProduct: "uploader", LabelVersion: "2.0.0", LabelArtifactRef: newRef,
		},
	})
	jobs := u.jobs()
	if len(jobs) != 1 || jobs[0].State != agentv1.JobRunning {
		t.Fatalf("jobs = %+v", jobs)
	}
	if c, _ := u.rt.Container(jobName("j")); c.Status != "running" {
		t.Errorf("status = %s", c.Status)
	}
}

// A job container is not an instance: Tick neither warns about its missing
// instance label nor counts it, restarts it or treats it as drift.
func TestJobsAreInvisibleToInstanceSupervision(t *testing.T) {
	u := newUp(t, func(c *Config) { c.Capacity = 1 })
	u.mustJob("j")
	u.rt.Exit(jobName("j"), 1)
	hb := u.tick()
	if hb.Used != 1 || len(hb.Instances) != 1 || hb.Instances[0].Instance != u.inst {
		t.Errorf("heartbeat = %+v", hb)
	}
	if u.rt.Count("start "+jobName("j")) != 1 {
		t.Error("restarted a finished job")
	}
	// Provisioning still fills the one slot: the job did not take it.
	if _, err := u.provision("inst:b", "prov-b"); err == nil {
		t.Error("capacity 1 allowed a second instance")
	}
}
