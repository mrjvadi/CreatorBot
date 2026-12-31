package agent

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	agentv1 "github.com/mrjvadi/platform-contracts/agent/v1"

	"github.com/mrjvadi/agentmanager/internal/auth"
	"github.com/mrjvadi/agentmanager/internal/docker"
	"github.com/mrjvadi/agentmanager/internal/runtime"
)

// Real-Docker tests of the upgrade path (AGENT_TEST_DOCKER=1). They need no
// registry: a static helper binary (testdata/probe) is built here, wrapped
// into images with `docker import` and used by their local ids, the way an
// image loaded with `docker load` is. Nothing is pulled.

// scopedRuntime is the real engine seen through the test's own containers
// only. The machine's Docker also runs other managed containers (the
// devstack's); an agent that listed them would supervise, count and restart
// what is not the test's.
type scopedRuntime struct {
	*docker.Client
	suffix string
}

func (s *scopedRuntime) List(ctx context.Context, label, value string) ([]runtime.State, error) {
	all, err := s.Client.List(ctx, label, value)
	if err != nil {
		return nil, err
	}
	var out []runtime.State
	for _, st := range all {
		if strings.Contains(st.Labels[LabelInstance], s.suffix) || strings.Contains(st.Labels[LabelJobKey], s.suffix) {
			out = append(out, st)
		}
	}
	return out, nil
}

type dockerRig struct {
	t      *testing.T
	a      *Agent
	rt     *scopedRuntime
	root   string
	envDir string
	suffix string
	refs   map[string]string // name → "repo@sha256:…"
	ids    map[string]string // name → image id
}

func dockerCLI(t *testing.T, stdin io.Reader, args ...string) string {
	t.Helper()
	cmd := exec.Command("docker", args...)
	cmd.Stdin = stdin
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		t.Fatalf("docker %s: %v: %s", strings.Join(args, " "), err, errb.String())
	}
	return strings.TrimSpace(out.String())
}

// buildProbeImages makes one image per name from the same binary, differing
// only in their environment (and so in their ids).
func buildProbeImages(t *testing.T, suffix string, variants map[string][]string) (refs, ids map[string]string) {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "probe")
	build := exec.Command("go", "build", "-o", bin, "./testdata/probe")
	build.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS=linux")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("building the probe: %v: %s", err, out)
	}
	body, err := os.ReadFile(bin)
	if err != nil {
		t.Fatal(err)
	}
	var tarball bytes.Buffer
	tw := tar.NewWriter(&tarball)
	if err := tw.WriteHeader(&tar.Header{Name: "probe", Mode: 0o755, Size: int64(len(body)), Typeflag: tar.TypeReg}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(body); err != nil {
		t.Fatal(err)
	}
	tw.Close()

	refs, ids = map[string]string{}, map[string]string{}
	for name, env := range variants {
		tag := "agentmanager-it/probe:" + suffix + "-" + name
		args := []string{"import", "-c", `ENTRYPOINT ["/probe"]`, "-c", "ENV PROBE_NAME=" + name}
		for _, e := range env {
			args = append(args, "-c", "ENV "+e)
		}
		args = append(args, "-", tag)
		dockerCLI(t, bytes.NewReader(tarball.Bytes()), args...)
		id := dockerCLI(t, nil, "image", "inspect", "-f", "{{.Id}}", tag)
		ids[name], refs[name] = id, "agentmanager-it/probe@"+id
		t.Cleanup(func() { _ = exec.Command("docker", "rmi", "-f", tag).Run() })
	}
	return refs, ids
}

// containerIPProber reaches a container's /healthz from the host through its
// bridge address (the agent in production is on the products' network).
type containerIPProber struct{ client *http.Client }

func (p containerIPProber) Probe(ctx context.Context, url string) (int, error) {
	host := strings.TrimPrefix(url, "http://")
	name, rest, _ := strings.Cut(host, ":")
	out, err := exec.CommandContext(ctx, "docker", "inspect", "-f", "{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}", name).Output()
	if err != nil {
		return 0, err
	}
	ip := strings.TrimSpace(string(out))
	if ip == "" {
		return 0, fmt.Errorf("no address")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+ip+":"+rest, nil)
	if err != nil {
		return 0, err
	}
	resp, err := p.client.Do(req)
	if err != nil {
		return 0, err
	}
	resp.Body.Close()
	return resp.StatusCode, nil
}

func newDockerRig(t *testing.T) *dockerRig {
	t.Helper()
	if os.Getenv("AGENT_TEST_DOCKER") != "1" {
		t.Skip("set AGENT_TEST_DOCKER=1 to run against a real Docker daemon")
	}
	var rnd [4]byte
	_, _ = rand.Read(rnd[:])
	suffix := hex.EncodeToString(rnd[:])
	refs, ids := buildProbeImages(t, suffix, map[string][]string{
		"a":      {"PROBE_MODE=healthy"},
		"b":      {"PROBE_MODE=healthy"},
		"never":  {"PROBE_MODE=never"},
		"exit78": {"PROBE_MODE=exit78"},
		"die":    {"PROBE_MODE=die"},
	})
	client, err := docker.New("")
	if err != nil {
		t.Fatal(err)
	}
	rt := &scopedRuntime{Client: client, suffix: suffix}
	root := t.TempDir()
	envDir := filepath.Join(root, "env")
	dataRoot := filepath.Join(root, "data")
	if err := os.MkdirAll(dataRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	var allowed []string
	for _, r := range refs {
		allowed = append(allowed, r)
	}
	cfg := Config{
		ServerID: "it", Capacity: 10, AllowedImages: allowed,
		DataRoot: dataRoot, EnvDir: envDir, Network: "agent-test-net",
		User:            fmt.Sprintf("%d:%d", os.Getuid(), os.Getgid()), // the bind-mounted data directory is ours
		DefaultMemoryMB: 64, MemoryBudgetMB: 1024, MaxMemoryMB: 128, CPUs: 0.5, PidsLimit: 64, MaxRestarts: 1,
		StartupGrace: 20 * time.Second, HealthProbe: true, TickEvery: time.Second,
		RestartBackoff: time.Second, MaxRestartBackoff: 5 * time.Second, ProbeTimeout: 2 * time.Second,
		UpgradeMonitor: 10 * time.Second, UpgradeStable: 2 * time.Second, UpgradeProbeEvery: 250 * time.Millisecond,
		UpgradeRollbackWait: 15 * time.Second, JobRetention: 3 * time.Second,
	}
	a, err := New(cfg, Deps{
		Runtime: rt, Auth: auth.New(secret, "creator"),
		Prober:       containerIPProber{client: &http.Client{Timeout: 2 * time.Second}},
		MemAvailable: func() (int64, error) { return 4096, nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	d := &dockerRig{t: t, a: a, rt: rt, root: dataRoot, envDir: envDir, suffix: suffix, refs: refs, ids: ids}
	t.Cleanup(func() {
		a.Close()
		// Whatever the test left: every container this run made, by label.
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		for _, lbl := range []string{LabelManaged} {
			list, _ := rt.List(ctx, lbl, "true")
			for _, st := range list {
				if strings.Contains(st.Labels[LabelProvisionKey], suffix) || strings.Contains(st.Labels[LabelJobKey], suffix) {
					_ = rt.Remove(ctx, st.ID)
				}
			}
		}
	})
	return d
}

func (d *dockerRig) req(inst, key, image string) agentv1.UpgradeRequest {
	return agentv1.UpgradeRequest{Caller: creator(), Key: key + d.suffix, Instance: inst, ArtifactRef: d.refs[image], Version: "v-" + image}
}

// tickUntil drives Tick, as the daemon's loop does, until cond holds.
func (d *dockerRig) tickUntil(within time.Duration, what string, cond func() bool) {
	d.t.Helper()
	deadline := time.Now().Add(within)
	for {
		if _, err := d.a.Tick(context.Background()); err != nil {
			d.t.Fatalf("Tick: %v", err)
		}
		if cond() {
			return
		}
		if time.Now().After(deadline) {
			d.t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(300 * time.Millisecond)
	}
}

func (d *dockerRig) inspect(name string) (runtime.State, bool) {
	st, err := d.rt.Inspect(context.Background(), name)
	if err != nil {
		return runtime.State{}, false
	}
	return st, true
}

// watchForTwo polls the engine while f runs and reports any moment at which
// two containers of the instance ran at once.
func (d *dockerRig) watchForTwo(inst string, f func()) {
	d.t.Helper()
	stop, done := make(chan struct{}), make(chan struct{})
	var mu sync.Mutex
	var seen []string
	maxRunning := 0
	go func() {
		defer close(done)
		for {
			select {
			case <-stop:
				return
			default:
			}
			list, err := d.rt.List(context.Background(), LabelInstance, inst)
			if err == nil {
				var run []string
				for _, st := range list {
					if st.Status == "running" || st.Status == "restarting" {
						run = append(run, st.Name)
					}
				}
				mu.Lock()
				if len(run) > maxRunning {
					maxRunning = len(run)
				}
				if len(run) > 1 {
					seen = append(seen, strings.Join(run, "+"))
				}
				mu.Unlock()
			}
			time.Sleep(50 * time.Millisecond)
		}
	}()
	f()
	close(stop)
	<-done
	mu.Lock()
	defer mu.Unlock()
	if len(seen) > 0 {
		d.t.Errorf("two containers of %s ran at once: %v", inst, seen)
	}
}

func (d *dockerRig) history(inst string) string {
	raw, _ := os.ReadFile(filepath.Join(d.a.dataDir(inst), "history"))
	return string(raw)
}

func (d *dockerRig) runUpgrade(inst, key, image string, within time.Duration) agentv1.UpgradeStatus {
	d.t.Helper()
	rep, err := d.a.Upgrade(context.Background(), d.req(inst, key, image))
	if err != nil {
		d.t.Fatalf("Upgrade(%s) = %v", image, err)
	}
	if rep.Phase != agentv1.UpgradeStopping {
		d.t.Fatalf("reply = %+v", rep)
	}
	var u agentv1.UpgradeStatus
	d.tickUntil(within, "upgrade to "+image+" to end", func() bool {
		j, ok := d.a.readJournal(inst)
		if ok && !j.open() {
			u = j.UpgradeStatus
			return true
		}
		return false
	})
	return u
}

func TestDockerRealUpgradeAndRollback(t *testing.T) {
	d := newDockerRig(t)
	inst := "inst:it-" + d.suffix
	local := LocalName(inst)

	// An instance on image a, healthy, with a file in its data directory.
	prov := agentv1.ProvisionRequest{
		Caller: creator(), Key: "prov-" + d.suffix, Instance: inst, Server: "it", ArtifactRef: d.refs["a"],
		Owner: "tg:42", Product: "uploader", Version: "v-a", Subscription: "sub-1", PlatformSlots: 1, Title: "t",
	}
	if _, err := d.a.Provision(context.Background(), prov); err != nil {
		t.Fatal(err)
	}
	d.tickUntil(30*time.Second, "the instance to be running", func() bool {
		st, err := d.a.Status(context.Background(), agentv1.StatusRequest{Caller: creator(), Instance: inst})
		return err == nil && st.Observed == agentv1.ObservedRunning
	})
	oldState, _ := d.inspect(local)

	// ── upgrade to b, a real one ────────────────────────────────────────────
	var u agentv1.UpgradeStatus
	d.watchForTwo(inst, func() { u = d.runUpgrade(inst, "up-b-", "b", 90*time.Second) })
	if u.Outcome != agentv1.UpgradeSucceeded || u.Target != d.refs["b"] || u.Previous != d.refs["a"] {
		t.Fatalf("upgrade to b = %+v", u)
	}
	cur, ok := d.inspect(local)
	if !ok || cur.Status != "running" || cur.Image != d.ids["b"] || cur.ID == oldState.ID {
		t.Fatalf("after the upgrade: %+v (%v)", cur, ok)
	}
	if cur.Labels[LabelArtifactRef] != d.refs["b"] || cur.Labels[LabelPrevArtifactRef] != d.refs["a"] || cur.Labels[LabelProvisionKey] != prov.Key {
		t.Errorf("labels = %v", cur.Labels)
	}
	if got := envMap(cur.Env)["PRODUCT_VERSION"]; got != "v-b" {
		t.Errorf("PRODUCT_VERSION = %q", got)
	}
	if _, found := d.inspect(prevName(inst)); found {
		t.Error("-prev left after success")
	}
	if h := d.history(inst); h != "a v-a\nb v-b\n" {
		t.Errorf("data directory history = %q (the data must survive and be the same)", h)
	}

	// ── upgrade to a never-healthy image: rolled back to b ──────────────────
	started := time.Now()
	d.watchForTwo(inst, func() { u = d.runUpgrade(inst, "up-never-", "never", 120*time.Second) })
	if u.Outcome != agentv1.UpgradeRolledBack || u.Reason != agentv1.UpgradeReasonUnhealthy {
		t.Fatalf("upgrade to a never-healthy image = %+v after %v", u, time.Since(started))
	}
	back, ok := d.inspect(local)
	if !ok || back.Status != "running" || back.Image != d.ids["b"] || back.Labels[LabelArtifactRef] != d.refs["b"] {
		t.Fatalf("after the rollback: %+v (%v)", back, ok)
	}
	failed, ok := d.inspect(failedName(inst))
	if !ok || failed.Image != d.ids["never"] || failed.Status == "running" {
		t.Errorf("-failed = %+v (%v); it stays for its logs, stopped", failed, ok)
	}
	if _, found := d.inspect(prevName(inst)); found {
		t.Error("-prev left after a rollback")
	}
	st, err := d.a.Status(context.Background(), agentv1.StatusRequest{Caller: creator(), Instance: inst})
	if err != nil {
		t.Fatal(err)
	}
	if st.Observed != agentv1.ObservedRunning || st.ArtifactRef != d.refs["b"] || st.Upgrade == nil || st.Upgrade.Outcome != agentv1.UpgradeRolledBack {
		t.Errorf("status = %+v", st)
	}
	if h := d.history(inst); !strings.HasPrefix(h, "a v-a\nb v-b\n") || strings.Count(h, "\n") < 4 {
		t.Errorf("history = %q", h)
	}

	// ── an image that exits 78 is refused at once ───────────────────────────
	started = time.Now()
	u = d.runUpgrade(inst, "up-78-", "exit78", 60*time.Second)
	if u.Outcome != agentv1.UpgradeRolledBack || u.Reason != agentv1.UpgradeReasonConfigInvalid {
		t.Fatalf("exit78 = %+v", u)
	}
	if took := time.Since(started); took > 40*time.Second {
		t.Errorf("a config-invalid image took %v to be refused (the window is 10s; it must not wait for it)", took)
	}
	if cur, _ := d.inspect(local); cur.Image != d.ids["b"] || cur.Status != "running" {
		t.Errorf("after exit78: %+v", cur)
	}

	// ── healthy, then dies inside the window ────────────────────────────────
	u = d.runUpgrade(inst, "up-die-", "die", 60*time.Second)
	if u.Outcome != agentv1.UpgradeRolledBack || (u.Reason != agentv1.UpgradeReasonCrashLoop && u.Reason != agentv1.UpgradeReasonUnstable) {
		t.Fatalf("die = %+v", u)
	}

	// ── a retry of the repaired target ──────────────────────────────────────
	u = d.runUpgrade(inst, "up-a-", "a", 90*time.Second)
	if u.Outcome != agentv1.UpgradeSucceeded {
		t.Fatalf("downgrade to a = %+v", u)
	}
	if _, found := d.inspect(failedName(inst)); found {
		t.Error("-failed survived the next successful upgrade")
	}

	// ── teardown collects everything ────────────────────────────────────────
	if _, err := d.a.Teardown(context.Background(), agentv1.TeardownRequest{Caller: creator(), Key: "td-" + d.suffix, Instance: inst}); err != nil {
		t.Fatal(err)
	}
	d.tickUntil(60*time.Second, "teardown", func() bool {
		list, _ := d.rt.List(context.Background(), LabelInstance, inst)
		return len(list) == 0
	})
	if _, err := os.Stat(d.a.journalPath(inst)); !os.IsNotExist(err) {
		t.Errorf("journal left: %v", err)
	}
}

// kill -9 of the agent between phases, for real: the work is done by a first
// Agent that is cancelled, and a second one finds the journal.
func TestDockerRealCrashRecovery(t *testing.T) {
	d := newDockerRig(t)
	inst := "inst:it-crash-" + d.suffix
	prov := agentv1.ProvisionRequest{
		Caller: creator(), Key: "prov-" + d.suffix, Instance: inst, Server: "it", ArtifactRef: d.refs["a"],
		Owner: "tg:42", Product: "uploader", Version: "v-a", Subscription: "sub-1", PlatformSlots: 1, Title: "t",
	}
	if _, err := d.a.Provision(context.Background(), prov); err != nil {
		t.Fatal(err)
	}
	d.tickUntil(30*time.Second, "running", func() bool {
		st, err := d.a.Status(context.Background(), agentv1.StatusRequest{Caller: creator(), Instance: inst})
		return err == nil && st.Observed == agentv1.ObservedRunning
	})

	// Start the upgrade, then take the agent away as soon as the old
	// container is aside (the window between "stopped" and "new created").
	if _, err := d.a.Upgrade(context.Background(), d.req(inst, "up-b-", "b")); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(30 * time.Second)
	for {
		if _, ok := d.inspect(prevName(inst)); ok {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the old container was never moved aside")
		}
		time.Sleep(10 * time.Millisecond)
	}
	d.a.Close() // "kill -9": cancels the run; the journal and the engine are what is left

	cfg := d.a.cfg
	a2, err := New(cfg, d.a.d)
	if err != nil {
		t.Fatal(err)
	}
	d.a = a2
	t.Cleanup(a2.Close)
	d.watchForTwo(inst, func() {
		d.tickUntil(120*time.Second, "recovery", func() bool {
			j, ok := d.a.readJournal(inst)
			return ok && !j.open()
		})
	})
	j, _ := d.a.readJournal(inst)
	if j.Outcome != agentv1.UpgradeSucceeded {
		t.Fatalf("recovered upgrade = %+v", j.UpgradeStatus)
	}
	if cur, ok := d.inspect(LocalName(inst)); !ok || cur.Image != d.ids["b"] || cur.Status != "running" {
		t.Errorf("after recovery: %+v", cur)
	}
	if _, found := d.inspect(prevName(inst)); found {
		t.Error("-prev left")
	}
	if h := d.history(inst); !strings.HasPrefix(h, "a v-a\n") || !strings.Contains(h, "b v-b\n") {
		t.Errorf("history = %q", h)
	}
	_, _ = d.a.Teardown(context.Background(), agentv1.TeardownRequest{Caller: creator(), Key: "td-" + d.suffix, Instance: inst})
	d.tickUntil(60*time.Second, "teardown", func() bool {
		list, _ := d.rt.List(context.Background(), LabelInstance, inst)
		return len(list) == 0
	})
}

func TestDockerRealJobs(t *testing.T) {
	d := newDockerRig(t)
	if err := os.MkdirAll(d.envDir, 0o755); err != nil {
		t.Fatal(err)
	}
	migrate := filepath.Join(d.envDir, "uploader.migrate.env")
	run := func(key string, timeout int) agentv1.JobStatus {
		t.Helper()
		req := agentv1.JobRequest{
			Caller: creator(), Key: key + d.suffix, Kind: agentv1.JobMigrate, Product: "uploader",
			Version: "v-b", ArtifactRef: d.refs["b"], TimeoutSeconds: timeout,
		}
		rep, err := d.a.Job(context.Background(), req)
		if err != nil {
			t.Fatalf("Job(%s) = %v", key, err)
		}
		if rep.State != agentv1.JobRunning {
			t.Fatalf("reply = %+v", rep)
		}
		var js agentv1.JobStatus
		d.tickUntil(60*time.Second, "job "+key+" to end", func() bool {
			hb, err := d.a.Tick(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			for _, j := range hb.Jobs {
				if j.Key == req.Key && j.State != agentv1.JobRunning {
					js = j
					return true
				}
			}
			return false
		})
		return js
	}

	// Without credentials the product itself says so.
	if err := os.WriteFile(migrate, []byte("PROBE_MIGRATE_EXIT=0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if js := run("nodsn-", 0); js.State != agentv1.JobFailed || js.Reason != agentv1.JobReasonConfigInvalid {
		t.Errorf("no DSN = %+v", js)
	}

	for _, tc := range []struct {
		key    string
		exit   string
		state  agentv1.JobState
		reason string
	}{
		{"ok-", "0", agentv1.JobSucceeded, ""},
		{"fail-", "1", agentv1.JobFailed, agentv1.JobReasonMigrateFailed},
		{"busy-", "75", agentv1.JobFailed, agentv1.JobReasonLocked},
		{"cfg-", "78", agentv1.JobFailed, agentv1.JobReasonConfigInvalid},
	} {
		body := "PRODUCT_MIGRATE_DSN=postgres://owner:pw@127.0.0.1/x\nPROBE_MIGRATE_EXIT=" + tc.exit + "\n"
		if err := os.WriteFile(migrate, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		js := run(tc.key, 0)
		if js.State != tc.state || js.Reason != tc.reason || js.Kind != agentv1.JobMigrate || js.Product != "uploader" || js.ArtifactRef != d.refs["b"] {
			t.Errorf("exit %s = %+v", tc.exit, js)
		}
		// What the engine made: the entrypoint with "migrate", no mounts,
		// never restarted.
		name := jobName(tc.key + d.suffix)
		if got := dockerCLI(t, nil, "inspect", "-f", "{{json .Config.Cmd}}|{{len .Mounts}}|{{.HostConfig.RestartPolicy.Name}}|{{.HostConfig.ReadonlyRootfs}}|{{.RestartCount}}", name); got != `["migrate"]|0|no|true|0` {
			t.Errorf("job container = %s", got)
		}
	}

	// A job past its allowance is killed.
	body := "PRODUCT_MIGRATE_DSN=postgres://x\nPROBE_MIGRATE_SLEEP=120\n"
	if err := os.WriteFile(migrate, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	started := time.Now()
	if js := run("slow-", 2); js.State != agentv1.JobFailed || js.Reason != agentv1.JobReasonTimeout {
		t.Errorf("slow = %+v", js)
	} else if time.Since(started) > 30*time.Second {
		t.Errorf("a 2s job took %v to be stopped", time.Since(started))
	}

	// Finished jobs are reaped after JobRetention (3s here).
	d.tickUntil(30*time.Second, "reaping", func() bool {
		list, _ := d.rt.List(context.Background(), LabelJob, "migrate")
		n := 0
		for _, st := range list {
			if strings.Contains(st.Labels[LabelJobKey], d.suffix) {
				n++
			}
		}
		return n == 0
	})
}
