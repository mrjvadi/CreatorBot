package main

import (
	"context"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	agentv1 "github.com/mrjvadi/platform-contracts/agent/v1"
	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
	"github.com/mrjvadi/platform-sdk-go/natsx"

	"github.com/mrjvadi/agentmanager/internal/agent"
	"github.com/mrjvadi/agentmanager/internal/runtime"
	"github.com/mrjvadi/agentmanager/internal/runtime/fake"
)

const (
	newDigest = "sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	newRef    = "registry.example/uploader@" + newDigest
	newID     = "sha256:3333333333333333333333333333333333333333333333333333333333333333"
)

// The upgrade and job commands are served on their subjects, end to end on a
// real NATS server: the reply is the acceptance, the result is the heartbeat.
func TestIntegrationUpgradeAndJobOverNATS(t *testing.T) {
	url := startNATS(t)
	rt := fake.New()
	rt.AddImage(runtime.Image{ID: fakeID, RepoDigests: []string{fakeRef}})
	rt.AddImage(runtime.Image{ID: newID, RepoDigests: []string{newRef}})
	s := startStack(t, url, rt, agent.Config{
		ServerID: "s1", Region: "eu", Capacity: 3, AllowedImages: []string{fakeRef, newRef},
		DataRoot: t.TempDir(), EnvDir: filepath.Join(t.TempDir(), "env"), Network: "pn", User: "65532:65532",
		DefaultMemoryMB: 256, MaxMemoryMB: 512, MemoryBudgetMB: 2048, CPUs: 1, PidsLimit: 64, MaxRestarts: 5,
		StartupGrace: time.Minute, HealthProbe: false, TickEvery: 100 * time.Millisecond,
		UpgradeMonitor: 5 * time.Second, UpgradeStable: 300 * time.Millisecond, UpgradeProbeEvery: 50 * time.Millisecond,
		UpgradeRollbackWait: time.Second,
	})
	ctx := context.Background()

	prov := agentv1.ProvisionRequest{
		Caller: s.caller(), Key: "k1", Instance: "inst1", Server: "s1", ArtifactRef: fakeRef,
		Owner: "tg:42", Product: "uploader", Version: "1.0.0", Subscription: "sub-1", PlatformSlots: 1, Title: "x",
	}
	if _, err := natsx.Request[agentv1.ProvisionRequest, agentv1.ProvisionReply](ctx, s.client, agentv1.Subject("s1", agentv1.CmdProvision), prov); err != nil {
		t.Fatal(err)
	}
	s.waitStatus(t, "s1", "inst1", agentv1.ObservedRunning, 5*time.Second)

	up := agentv1.UpgradeRequest{Caller: s.caller(), Key: "up-1", Instance: "inst1", ArtifactRef: newRef, Version: "2.0.0"}
	rep, err := natsx.Request[agentv1.UpgradeRequest, agentv1.UpgradeReply](ctx, s.client, agentv1.Subject("s1", agentv1.CmdUpgrade), up)
	if err != nil {
		t.Fatalf("upgrade: %v", err)
	}
	if rep.Phase != agentv1.UpgradeStopping || rep.Duplicate || rep.AlreadyCurrent {
		t.Fatalf("reply = %+v", rep)
	}
	hb := s.heartbeatWith(t, 10*time.Second, func(h agentv1.Heartbeat) bool {
		for _, in := range h.Instances {
			if in.Instance == "inst1" && in.Upgrade != nil && in.Upgrade.Phase == agentv1.UpgradeDone {
				return true
			}
		}
		return false
	})
	if err := hb.Validate(); err != nil {
		t.Error(err)
	}
	var got *agentv1.UpgradeStatus
	for _, in := range hb.Instances {
		if in.Instance == "inst1" {
			got = in.Upgrade
			if in.ArtifactRef != newRef {
				t.Errorf("heartbeat ArtifactRef = %q", in.ArtifactRef)
			}
		}
	}
	if got == nil || got.Outcome != agentv1.UpgradeSucceeded || got.Key != "up-1" || got.Validate() != nil {
		t.Fatalf("upgrade report = %+v", got)
	}

	// The same key again, and the same image under a new key.
	dup, err := natsx.Request[agentv1.UpgradeRequest, agentv1.UpgradeReply](ctx, s.client, agentv1.Subject("s1", agentv1.CmdUpgrade), up)
	if err != nil || !dup.Duplicate {
		t.Errorf("repeat = %+v, %v", dup, err)
	}
	up.Key = "up-2"
	cur, err := natsx.Request[agentv1.UpgradeRequest, agentv1.UpgradeReply](ctx, s.client, agentv1.Subject("s1", agentv1.CmdUpgrade), up)
	if err != nil || !cur.AlreadyCurrent {
		t.Errorf("same image = %+v, %v", cur, err)
	}

	// A refusal is an errors/v1 envelope with a reason.
	up.Key, up.ArtifactRef = "up-3", "registry.example/x@sha256:"+strings.Repeat("9", 64)
	_, err = natsx.Request[agentv1.UpgradeRequest, agentv1.UpgradeReply](ctx, s.client, agentv1.Subject("s1", agentv1.CmdUpgrade), up)
	if errorsv1.CodeOf(err) != errorsv1.CodeFailedPrecondition || errorsv1.Reason(err) != agent.ReasonImageNotAllowed {
		t.Errorf("refusal = %v", err)
	}
	up.Caller.ServiceID = "wallet"
	_, err = natsx.Request[agentv1.UpgradeRequest, agentv1.UpgradeReply](ctx, s.client, agentv1.Subject("s1", agentv1.CmdUpgrade), up)
	if errorsv1.CodeOf(err) != errorsv1.CodeUnauthenticated {
		t.Errorf("wrong key: %v", err)
	}

	// A job: accepted, then reported in the heartbeat.
	job := agentv1.JobRequest{Caller: s.caller(), Key: "job-1", Kind: agentv1.JobMigrate, Product: "uploader", Version: "2.0.0", ArtifactRef: newRef}
	jrep, err := natsx.Request[agentv1.JobRequest, agentv1.JobReply](ctx, s.client, agentv1.Subject("s1", agentv1.CmdJob), job)
	if err != nil || jrep.State != agentv1.JobRunning {
		t.Fatalf("job = %+v, %v", jrep, err)
	}
	rt.Exit(agentJobName(t, rt), 0)
	hb = s.heartbeatWith(t, 10*time.Second, func(h agentv1.Heartbeat) bool {
		return len(h.Jobs) == 1 && h.Jobs[0].State == agentv1.JobSucceeded
	})
	if hb.Jobs[0].Key != "job-1" || hb.Jobs[0].Kind != agentv1.JobMigrate {
		t.Errorf("jobs = %+v", hb.Jobs)
	}
	if err := hb.Validate(); err != nil {
		t.Error(err)
	}
}

func agentJobName(t *testing.T, rt *fake.Runtime) string {
	t.Helper()
	for _, c := range rt.Containers() {
		if c.Labels[agent.LabelJob] != "" {
			return c.Name
		}
	}
	t.Fatal("no job container")
	return ""
}

func TestLoadConfigUpgradeAndJobDefaults(t *testing.T) {
	setEnv(t, map[string]string{"SERVER_ID": "s1", "DATA_ROOT": "/srv/data"})
	c, err := loadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if c.UpgradeMonitor != 120*time.Second || c.UpgradeStable != 15*time.Second || c.UpgradeProbeEvery != time.Second ||
		c.UpgradeRollbackWait != time.Minute || c.JobRetention != time.Hour {
		t.Errorf("defaults: %+v", c)
	}
	ac := c.agentConfig()
	if ac.UpgradeMonitor != c.UpgradeMonitor || ac.UpgradeStable != c.UpgradeStable || ac.JobRetention != c.JobRetention ||
		ac.UpgradeProbeEvery != c.UpgradeProbeEvery || ac.UpgradeRollbackWait != c.UpgradeRollbackWait {
		t.Errorf("agentConfig = %+v", ac)
	}
}

func TestLoadConfigUpgradeRanges(t *testing.T) {
	base := map[string]string{"SERVER_ID": "s1", "DATA_ROOT": "/d"}
	with := func(k, v string) map[string]string {
		m := map[string]string{k: v}
		for bk, bv := range base {
			m[bk] = bv
		}
		return m
	}
	for _, tc := range []struct {
		k, v string
		ok   bool
	}{
		{"UPGRADE_MONITOR", "30s", true}, {"UPGRADE_MONITOR", "300s", true}, {"UPGRADE_MONITOR", "29s", false}, {"UPGRADE_MONITOR", "301s", false},
		{"UPGRADE_STABLE", "5s", true}, {"UPGRADE_STABLE", "60s", true}, {"UPGRADE_STABLE", "61s", false}, {"UPGRADE_STABLE", "4s", false}, {"UPGRADE_STABLE", "20s", true},
		{"UPGRADE_PROBE_EVERY", "500ms", true}, {"UPGRADE_PROBE_EVERY", "5s", true}, {"UPGRADE_PROBE_EVERY", "100ms", false}, {"UPGRADE_PROBE_EVERY", "6s", false},
		{"UPGRADE_ROLLBACK_WAIT", "10s", true}, {"UPGRADE_ROLLBACK_WAIT", "120s", true}, {"UPGRADE_ROLLBACK_WAIT", "9s", false}, {"UPGRADE_ROLLBACK_WAIT", "121s", false},
		{"JOB_RETENTION", "10m", true}, {"JOB_RETENTION", "soon", false}, {"JOB_RETENTION", "0s", false},
	} {
		setEnv(t, with(tc.k, tc.v))
		_, err := loadConfig()
		if (err == nil) != tc.ok {
			t.Errorf("%s=%s: err = %v, want ok=%v", tc.k, tc.v, err, tc.ok)
		}
	}
	// The stable stretch must fit in the window.
	setEnv(t, map[string]string{"SERVER_ID": "s1", "DATA_ROOT": "/d", "UPGRADE_MONITOR": "30s", "UPGRADE_STABLE": "30s"})
	if _, err := loadConfig(); err == nil {
		t.Error("UPGRADE_STABLE >= UPGRADE_MONITOR accepted")
	}
}

func TestAllowedImagesFile(t *testing.T) {
	digest := func(c string) string { return "sha256:" + strings.Repeat(c, 64) }
	a, b, c := "r/a@"+digest("a"), "r/b@"+digest("b"), "r/c@"+digest("c")
	dir := t.TempDir()
	file := filepath.Join(dir, "images")
	if err := os.WriteFile(file, []byte("# the current releases\n"+b+"\n"+a+" # also in the env\n\n"+c+","+b+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	setEnv(t, map[string]string{"SERVER_ID": "s1", "DATA_ROOT": "/d", "ALLOWED_IMAGES": a, "ALLOWED_IMAGES_FILE": file})
	cfg, err := loadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(cfg.AllowedImages, " "); got != a+" "+b+" "+c {
		t.Errorf("images = %v", cfg.AllowedImages)
	}

	// Errors: a missing file, an unpinned entry.
	setEnv(t, map[string]string{"SERVER_ID": "s1", "DATA_ROOT": "/d", "ALLOWED_IMAGES_FILE": filepath.Join(dir, "nope")})
	if _, err := loadConfig(); err == nil {
		t.Error("a missing ALLOWED_IMAGES_FILE accepted at startup")
	}
	if err := os.WriteFile(file, []byte(a+"\nnginx:latest\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	setEnv(t, map[string]string{"SERVER_ID": "s1", "DATA_ROOT": "/d", "ALLOWED_IMAGES_FILE": file})
	_, err = loadConfig()
	if err == nil || !strings.Contains(err.Error(), "entry 1") || strings.Contains(err.Error(), "nginx") {
		t.Errorf("unpinned entry: %v", err)
	}
}

// SIGHUP reloads the whitelist into a running agent; a bad file changes
// nothing; restarting still works (the env part is unchanged).
func TestReloadAllowedImagesOnSIGHUP(t *testing.T) {
	digest := func(c string) string { return "sha256:" + strings.Repeat(c, 64) }
	a, b := "r/a@"+digest("a"), "r/b@"+digest("b")
	file := filepath.Join(t.TempDir(), "images")
	if err := os.WriteFile(file, []byte(a+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	setEnv(t, map[string]string{"SERVER_ID": "s1", "DATA_ROOT": "/d", "ALLOWED_IMAGES_FILE": file})
	cfg, err := loadConfig()
	if err != nil {
		t.Fatal(err)
	}
	rt := fake.New()
	rt.AddImage(runtime.Image{ID: "sha256:" + strings.Repeat("1", 64), RepoDigests: []string{a}})
	rt.AddImage(runtime.Image{ID: "sha256:" + strings.Repeat("2", 64), RepoDigests: []string{b}})
	root := t.TempDir()
	ac := cfg.agentConfig()
	ac.DataRoot, ac.Network, ac.TickEvery = root, "pn", time.Second
	ac.DefaultMemoryMB, ac.MaxMemoryMB, ac.CPUs, ac.PidsLimit, ac.MaxRestarts, ac.Capacity = 64, 64, 1, 64, 1, 1
	ag, err := agent.New(ac, agent.Deps{Runtime: rt, Auth: testAuth(), Logger: quietLog()})
	if err != nil {
		t.Fatal(err)
	}
	defer ag.Close()
	present := func() []string {
		hb, err := ag.Tick(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		return hb.Images
	}
	if got := present(); len(got) != 1 || got[0] != a {
		t.Fatalf("before: %v", got)
	}

	// A real SIGHUP to this process, through the same wiring main uses.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	hup := make(chan os.Signal, 1)
	signal.Notify(hup, syscall.SIGHUP)
	defer signal.Stop(hup)
	var reloads atomic.Int32
	go reloadOnSignal(ctx, hup, func() error {
		reloads.Add(1)
		return reloadImages(cfg, ag, quietLog())
	}, quietLog())

	send := func() {
		t.Helper()
		before := reloads.Load()
		if err := syscall.Kill(os.Getpid(), syscall.SIGHUP); err != nil {
			t.Fatal(err)
		}
		deadline := time.Now().Add(5 * time.Second)
		for reloads.Load() == before {
			if time.Now().After(deadline) {
				t.Fatal("SIGHUP was not handled")
			}
			time.Sleep(10 * time.Millisecond)
		}
		time.Sleep(20 * time.Millisecond) // the reload itself finishes after the counter moves
	}

	if err := os.WriteFile(file, []byte(a+"\n"+b+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	send()
	if got := present(); len(got) != 2 {
		t.Fatalf("after adding: %v", got)
	}

	// A malformed file: nothing changes.
	if err := os.WriteFile(file, []byte("nginx:latest\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	send()
	if got := present(); len(got) != 2 {
		t.Fatalf("after a bad file: %v", got)
	}

	// Removing an entry takes effect.
	if err := os.WriteFile(file, []byte(b+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	send()
	if got := present(); len(got) != 1 || got[0] != b {
		t.Fatalf("after removing: %v", got)
	}

	// Cancelling the context ends the watcher.
	cancel()
}
