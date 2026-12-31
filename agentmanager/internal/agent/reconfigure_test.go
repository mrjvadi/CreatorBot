package agent

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	agentv1 "github.com/mrjvadi/platform-contracts/agent/v1"
	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
	productv1 "github.com/mrjvadi/platform-contracts/product/v1"
	"github.com/mrjvadi/platform-sdk-go/identity"

	"github.com/mrjvadi/agentmanager/internal/auth"
	"github.com/mrjvadi/agentmanager/internal/runtime"
)

func (r *rig) reconfigure(instance, key, url string) (agentv1.ReconfigureReply, error) {
	return r.a.Reconfigure(context.Background(), agentv1.ReconfigureRequest{
		Caller: creator(), Key: key, Instance: instance, PublicURL: url,
	})
}

func (r *rig) provisionURL(instance, key, url string) {
	r.t.Helper()
	req := provReq(instance, key)
	req.PublicURL = url
	if _, err := r.a.Provision(context.Background(), req); err != nil {
		r.t.Fatal(err)
	}
	r.a.Wait()
}

func TestProvisionCarriesThePublicAddrAndURL(t *testing.T) {
	r := newRig(t)
	r.provisionURL("a", "k1", "https://bot.example.com")
	env := envMap(r.rt.Specs()[0].Env)
	if env[productv1.EnvPublicAddr] != ":8082" || env[productv1.EnvPublicURL] != "https://bot.example.com" {
		t.Fatalf("env = %v", env)
	}
	st, _ := r.rt.Container(LocalName("a"))
	if st.Labels[LabelPublicURL] != "https://bot.example.com" {
		t.Fatalf("labels = %v", st.Labels)
	}
}

func TestWithoutAPublicURLOnlyTheAddrIsSet(t *testing.T) {
	r := newRig(t)
	r.mustProvision("a", "k1")
	env := envMap(r.rt.Specs()[0].Env)
	if env[productv1.EnvPublicAddr] != ":8082" {
		t.Fatalf("env = %v", env)
	}
	if _, ok := env[productv1.EnvPublicURL]; ok {
		t.Fatal("PRODUCT_PUBLIC_URL set without a url")
	}
}

func TestEnvFilesCannotSetThePublicVariables(t *testing.T) {
	r := newRig(t)
	writeFile(t, filepath.Join(r.envDir, "base.env"), "PRODUCT_PUBLIC_ADDR=:1\nPRODUCT_PUBLIC_URL=https://evil.example\n")
	r.mustProvision("a", "k1")
	env := envMap(r.rt.Specs()[0].Env)
	if env[productv1.EnvPublicAddr] != ":8082" {
		t.Fatalf("addr overridden: %v", env)
	}
	if _, ok := env[productv1.EnvPublicURL]; ok {
		t.Fatal("file set PRODUCT_PUBLIC_URL")
	}
}

func TestPublicUpstreamOnlyWhenRunning(t *testing.T) {
	r := newRig(t)
	r.mustProvision("a", "k1")
	want := "http://" + LocalName("a") + ":8082"
	if got := r.status("a").PublicUpstream; got != want {
		t.Fatalf("running upstream = %q, want %q", got, want)
	}
	if hb := r.tick(); len(hb.Instances) != 1 || hb.Instances[0].PublicUpstream != want {
		t.Fatalf("heartbeat = %+v", hb.Instances)
	}
	r.rt.Mutate(LocalName("a"), func(s *runtime.State) { s.Status = "created" })
	if got := r.status("a").PublicUpstream; got != "" {
		t.Fatalf("created instance reports upstream %q", got)
	}
	r.rt.Exit(LocalName("a"), 1)
	if got := r.status("a").PublicUpstream; got != "" {
		t.Fatalf("exited instance reports upstream %q", got)
	}
}

func TestReconfigureRecreatesWithTheSameSpecAndNewURL(t *testing.T) {
	r := newRig(t)
	r.provisionURL("a", "k1", "https://old.example.com")
	writeFile(t, filepath.Join(r.root, LocalName("a"), "marker"), "keep")
	before, _ := r.rt.Container(LocalName("a"))
	rep, err := r.reconfigure("a", "r1", "https://new.example.com")
	if err != nil || rep.Observed != agentv1.ObservedProvisioning || rep.Duplicate {
		t.Fatalf("rep = %+v, %v", rep, err)
	}
	r.a.Wait()

	specs := r.rt.Specs()
	if len(specs) != 2 {
		t.Fatalf("creates = %d", len(specs))
	}
	o, n := specs[0], specs[1]
	if n.Image != o.Image || n.DataHostPath != o.DataHostPath || n.DataPath != o.DataPath || n.User != o.User ||
		n.MemoryBytes != o.MemoryBytes || n.NanoCPUs != o.NanoCPUs || n.PidsLimit != o.PidsLimit ||
		n.Network != o.Network || n.Name != o.Name || n.MaxRestarts != o.MaxRestarts {
		t.Fatalf("spec changed:\nold %+v\nnew %+v", o, n)
	}
	ne, oe := envMap(n.Env), envMap(o.Env)
	if ne[productv1.EnvPublicURL] != "https://new.example.com" {
		t.Fatalf("env = %v", ne)
	}
	oe[productv1.EnvPublicURL] = ne[productv1.EnvPublicURL]
	if len(ne) != len(oe) {
		t.Fatalf("env sets differ: %v vs %v", ne, oe)
	}
	for k, v := range oe {
		if ne[k] != v {
			t.Fatalf("env %s changed", k)
		}
	}
	for k, v := range o.Labels {
		if k != LabelPublicURL && n.Labels[k] != v {
			t.Fatalf("label %s changed: %q -> %q", k, v, n.Labels[k])
		}
	}
	if n.Labels[LabelPublicURL] != "https://new.example.com" || n.Labels[LabelReconfigureKey] != "r1" ||
		n.Labels[LabelProvisionKey] != "k1" {
		t.Fatalf("labels = %v", n.Labels)
	}
	calls := strings.Join(r.rt.Calls(), ",")
	if !strings.Contains(calls, "stop "+LocalName("a")+",remove "+LocalName("a")+",create "+LocalName("a")+",start "+LocalName("a")) {
		t.Fatalf("calls = %s", calls)
	}
	after, ok := r.rt.Container(LocalName("a"))
	if !ok || after.Status != "running" || after.ID == before.ID {
		t.Fatalf("after = %+v", after)
	}
	if b, err := os.ReadFile(filepath.Join(r.root, LocalName("a"), "marker")); err != nil || string(b) != "keep" {
		t.Fatalf("data lost: %v", err)
	}
	// The original provision key is still a duplicate.
	if rep, err := r.provision("a", "k1"); err != nil || !rep.Duplicate {
		t.Fatalf("provision k1 = %+v, %v", rep, err)
	}
}

func TestReconfigureWithTheSameKeyIsADuplicate(t *testing.T) {
	r := newRig(t)
	r.mustProvision("a", "k1")
	if _, err := r.reconfigure("a", "r1", "https://x.example.com"); err != nil {
		t.Fatal(err)
	}
	r.a.Wait()
	n := len(r.rt.Calls())
	rep, err := r.reconfigure("a", "r1", "https://other.example.com")
	if err != nil || !rep.Duplicate {
		t.Fatalf("rep = %+v, %v", rep, err)
	}
	r.a.Wait()
	if len(r.rt.Calls()) != n {
		t.Fatalf("duplicate acted: %v", r.rt.Calls()[n:])
	}
}

func TestReconfigureToTheRunningURLChangesNothing(t *testing.T) {
	r := newRig(t)
	r.provisionURL("a", "k1", "https://x.example.com")
	n := len(r.rt.Calls())
	rep, err := r.reconfigure("a", "r1", "https://x.example.com")
	if err != nil || rep.Duplicate || rep.Observed != agentv1.ObservedRunning {
		t.Fatalf("rep = %+v, %v", rep, err)
	}
	r.a.Wait()
	if len(r.rt.Calls()) != n {
		t.Fatalf("no-op acted: %v", r.rt.Calls()[n:])
	}
	if st, _ := r.rt.Container(LocalName("a")); st.Labels[LabelReconfigureKey] != "" {
		t.Fatal("no-op recorded a key")
	}
}

func TestReconfigureWithAnEmptyURLRemovesTheVariable(t *testing.T) {
	r := newRig(t)
	r.provisionURL("a", "k1", "https://x.example.com")
	if _, err := r.reconfigure("a", "r1", ""); err != nil {
		t.Fatal(err)
	}
	r.a.Wait()
	n := r.rt.Specs()[1]
	if _, ok := envMap(n.Env)[productv1.EnvPublicURL]; ok {
		t.Fatalf("variable survived: %v", n.Env)
	}
	if _, ok := n.Labels[LabelPublicURL]; ok {
		t.Fatalf("label survived: %v", n.Labels)
	}
}

func TestReconfigureOfAnUnknownInstanceIsNotFound(t *testing.T) {
	r := newRig(t)
	_, err := r.reconfigure("nope", "r1", "https://x.example.com")
	wantErr(t, err, errorsv1.CodeFailedPrecondition, ReasonNotFound)
}

func TestReconfigureOfATornDownInstanceIsGone(t *testing.T) {
	r := newRig(t)
	r.mustProvision("a", "k1")
	if _, err := r.teardown("a", "t1"); err != nil {
		t.Fatal(err)
	}
	r.a.Wait()
	_, err := r.reconfigure("a", "r1", "https://x.example.com")
	wantErr(t, err, errorsv1.CodeFailedPrecondition, ReasonInstanceGone)
}

func TestReconfigureChecksTheCallerBeforeTheRequest(t *testing.T) {
	r := newRig(t)
	_, err := r.a.Reconfigure(identity.WithSigner(context.Background(), "wallet"), agentv1.ReconfigureRequest{
		Caller: agentv1.Caller{ServiceID: "creator"}, Instance: "", Key: "",
	})
	wantErr(t, err, errorsv1.CodeUnauthenticated, "")
	_, err = r.a.Reconfigure(context.Background(), agentv1.ReconfigureRequest{Caller: creator(), Instance: "a"})
	wantErr(t, err, errorsv1.CodeInvalidArgument, "")
	_, err = r.reconfigure("a", "r1", "ftp://x")
	wantErr(t, err, errorsv1.CodeInvalidArgument, "")
}

func TestATeardownDuringReconfigureWins(t *testing.T) {
	r := newRig(t)
	r.mustProvision("a", "k1")
	writeFile(t, filepath.Join(r.root, LocalName("a"), "x"), "d")
	var once sync.Once
	r.rt.BeforeStop = func(string) {
		once.Do(func() {
			if _, err := r.teardown("a", "t1"); err != nil {
				t.Error(err)
			}
		})
	}
	if _, err := r.reconfigure("a", "r1", "https://x.example.com"); err != nil {
		t.Fatal(err)
	}
	r.a.Wait()
	if _, ok := r.rt.Container(LocalName("a")); ok {
		t.Fatal("container survived the teardown")
	}
	if len(r.rt.Specs()) != 1 {
		t.Fatalf("reconfigure created a container after teardown: %d creates", len(r.rt.Specs()))
	}
	if _, err := os.Stat(filepath.Join(r.root, LocalName("a"))); !os.IsNotExist(err) {
		t.Fatalf("data survived: %v", err)
	}
}

func TestACreateFailureAfterRemoveIsAFailedStatusNotAnOrphanOrAVanishing(t *testing.T) {
	r := newRig(t)
	r.mustProvision("a", "k1")
	r.rt.CreateErr = errors.New("boom")
	if _, err := r.reconfigure("a", "r1", "https://x.example.com"); err != nil {
		t.Fatal(err)
	}
	r.a.Wait()
	if _, ok := r.rt.Container(LocalName("a")); ok {
		t.Fatal("container should be gone")
	}
	st := r.status("a")
	if st.Observed != agentv1.ObservedFailed || st.Reason != StatusReconfigFail {
		t.Fatalf("status = %+v", st)
	}
	r.rt.CreateErr = errors.New("boom again") // the Tick retry fails too
	hb := r.tick()
	if len(hb.Instances) != 1 || hb.Instances[0].Observed != agentv1.ObservedFailed || hb.Used != 1 {
		t.Fatalf("heartbeat = %+v", hb)
	}
	if _, err := os.Stat(filepath.Join(r.root, LocalName("a"))); err != nil {
		t.Fatalf("data swept: %v", err)
	}
	// A new reconfigure recovers the instance.
	if _, err := r.reconfigure("a", "r2", "https://x.example.com"); err != nil {
		t.Fatal(err)
	}
	r.a.Wait()
	st = r.status("a")
	if st.Observed != agentv1.ObservedRunning {
		t.Fatalf("after retry status = %+v", st)
	}
	got, _ := r.rt.Container(LocalName("a"))
	if envMap(got.Env)[productv1.EnvPublicURL] != "https://x.example.com" {
		t.Fatalf("env = %v", got.Env)
	}
}

func TestTickDoesNotRestartAContainerBeingReconfigured(t *testing.T) {
	r := newRig(t)
	r.mustProvision("a", "k1")
	r.rt.BeforeRemove = func(string) {
		_, _ = r.a.Tick(context.Background()) // stopped (exited) here
	}
	if _, err := r.reconfigure("a", "r1", "https://x.example.com"); err != nil {
		t.Fatal(err)
	}
	r.a.Wait()
	if n := r.rt.Count("start " + LocalName("a")); n != 2 {
		t.Fatalf("starts = %d, want 2 (provision + reconfigure only)", n)
	}
}

func (r *rig) restart() *rig {
	r.t.Helper()
	a, err := New(r.cfg, Deps{
		Runtime: r.rt, Auth: auth.New("creator"), Prober: r.probe,
		MemAvailable: func() (int64, error) { return r.mem, r.memErr },
		Now:          r.clk.Now,
	})
	if err != nil {
		r.t.Fatal(err)
	}
	r.t.Cleanup(a.Close)
	n := *r
	n.a = a
	return &n
}

func (r *rig) pendingFile(inst string) string {
	return filepath.Join(r.root, ".reconfigure", LocalName(inst)+".json")
}

func failedReconfigure(t *testing.T) *rig {
	t.Helper()
	r := newRig(t)
	r.mustProvision("a", "k1")
	r.rt.CreateErr = errors.New("boom")
	if _, err := r.reconfigure("a", "r1", "https://x.example.com"); err != nil {
		t.Fatal(err)
	}
	r.a.Wait()
	return r
}

func TestAnInterruptedReconfigureSurvivesARestartAndTickFinishesIt(t *testing.T) {
	r := failedReconfigure(t)
	fi, err := os.Stat(r.pendingFile("a"))
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("pending file: %v %v", fi, err)
	}
	r2 := r.restart()
	st := r2.status("a")
	if st.Observed != agentv1.ObservedFailed || st.Reason != StatusReconfigFail {
		t.Fatalf("after restart status = %+v", st)
	}
	hb := r2.tick() // retries and succeeds
	if len(hb.Instances) != 1 || hb.Instances[0].Observed != agentv1.ObservedRunning {
		t.Fatalf("heartbeat = %+v", hb.Instances)
	}
	got, ok := r.rt.Container(LocalName("a"))
	if !ok || envMap(got.Env)[productv1.EnvPublicURL] != "https://x.example.com" ||
		got.Labels[LabelReconfigureKey] != "r1" || got.Labels[LabelProvisionKey] != "k1" {
		t.Fatalf("container = %+v", got)
	}
	if _, err := os.Stat(r.pendingFile("a")); !os.IsNotExist(err) {
		t.Fatalf("pending file remains: %v", err)
	}
}

func TestTickRetriesWithBackoff(t *testing.T) {
	r := failedReconfigure(t)
	r.rt.CreateErr = errors.New("again")
	r.tick() // fails, backoff starts
	creates := len(r.rt.Specs())
	r.tick() // not due yet
	if len(r.rt.Specs()) != creates {
		t.Fatal("retried before the backoff")
	}
	r.clk.Add(time.Minute)
	if hb := r.tick(); hb.Instances[0].Observed != agentv1.ObservedRunning {
		t.Fatalf("heartbeat = %+v", hb.Instances)
	}
}

func TestACrashAfterCreateLeavesAFileThatIsTreatedAsDone(t *testing.T) {
	r := failedReconfigure(t)
	// The container exists (created by the swap) but the file was not deleted.
	data, _ := os.ReadFile(r.pendingFile("a"))
	r.tick() // Tick finishes the create (label key r1) and deletes the file
	writeFile(t, r.pendingFile("a"), string(data))
	n := len(r.rt.Specs())
	r.restart().tick()
	if len(r.rt.Specs()) != n {
		t.Fatal("recreated although a container exists")
	}
	if _, err := os.Stat(r.pendingFile("a")); !os.IsNotExist(err) {
		t.Fatalf("file remains: %v", err)
	}
}

func TestATombstoneBeatsALeftoverReconfigureFile(t *testing.T) {
	r := failedReconfigure(t)
	if _, err := r.teardown("a", "t1"); err != nil {
		t.Fatal(err)
	}
	r.a.Wait()
	if _, err := os.Stat(r.pendingFile("a")); !os.IsNotExist(err) {
		t.Fatalf("teardown left the file: %v", err)
	}
	// A file written after the tombstone is removed by Tick, not acted on.
	writeFile(t, r.pendingFile("a"), `{"instance":"a","spec":{}}`)
	n := len(r.rt.Specs())
	r.restart().tick()
	if len(r.rt.Specs()) != n {
		t.Fatal("created for a torn-down instance")
	}
	if _, err := os.Stat(r.pendingFile("a")); !os.IsNotExist(err) {
		t.Fatalf("file remains: %v", err)
	}
}

func TestThePendingFileIsNeverLogged(t *testing.T) {
	var buf strings.Builder
	r := newRig(t)
	r.a.log = slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	req := provReq("a", "k1")
	req.Settings = []byte(`{"token":"s3cr3t-token"}`)
	if _, err := r.a.Provision(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	r.a.Wait()
	r.rt.CreateErr = errors.New("boom")
	if _, err := r.reconfigure("a", "r1", "https://x.example.com"); err != nil {
		t.Fatal(err)
	}
	r.a.Wait()
	if data, _ := os.ReadFile(r.pendingFile("a")); !strings.Contains(string(data), "s3cr3t-token") {
		t.Fatal("file should hold the env")
	}
	r.tick()
	if strings.Contains(buf.String(), "s3cr3t-token") {
		t.Fatalf("secret logged: %s", buf.String())
	}
}

func TestACrashBeforeRemoveResumesTheSwapFromTheFile(t *testing.T) {
	r := newRig(t)
	r.provisionURL("a", "k1", "https://old.example.com")
	// Capture the spec a swap would use, then restore it as a leftover file
	// next to the untouched old container.
	r.rt.CreateErr = errors.New("boom")
	if _, err := r.reconfigure("a", "r1", "https://new.example.com"); err != nil {
		t.Fatal(err)
	}
	r.a.Wait()
	data, err := os.ReadFile(r.pendingFile("a"))
	if err != nil {
		t.Fatal(err)
	}
	r.rt.CreateErr = nil
	// Bring back an "old" container: the state before remove.
	r.tick() // recovers the instance (key r1)
	r.rt.Mutate(LocalName("a"), func(s *runtime.State) {
		s.Labels[LabelReconfigureKey] = ""
		s.Labels[LabelPublicURL] = "https://old.example.com"
	})
	writeFile(t, r.pendingFile("a"), string(data))
	oldID := func() string { c, _ := r.rt.Container(LocalName("a")); return c.ID }()

	r.restart().tick()

	got, ok := r.rt.Container(LocalName("a"))
	if !ok || got.ID == oldID || got.Status != "running" {
		t.Fatalf("not resumed: %+v", got)
	}
	if got.Labels[LabelReconfigureKey] != "r1" || got.Labels[LabelPublicURL] != "https://new.example.com" ||
		envMap(got.Env)[productv1.EnvPublicURL] != "https://new.example.com" {
		t.Fatalf("container = %+v", got)
	}
	if _, err := os.Stat(r.pendingFile("a")); !os.IsNotExist(err) {
		t.Fatalf("file remains: %v", err)
	}
}
