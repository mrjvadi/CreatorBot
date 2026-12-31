package agent

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	agentv1 "github.com/mrjvadi/platform-contracts/agent/v1"
	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
	productv1 "github.com/mrjvadi/platform-contracts/product/v1"

	"github.com/mrjvadi/agentmanager/internal/runtime"
	"github.com/mrjvadi/platform-sdk-go/identity"
)

// ── authentication comes first ────────────────────────────────────────────

func TestABadCallerIsRefusedBeforeAnyValidationDetailIsRevealed(t *testing.T) {
	r := newRig(t)
	bad := provReq("", "") // invalid in several ways
	bad.Caller = agentv1.Caller{ServiceID: "creator"}
	// The verified signer is wallet; claiming creator is a forgery.
	ctx := identity.WithSigner(context.Background(), "wallet")
	_, err := r.a.Provision(ctx, bad)
	wantErr(t, err, errorsv1.CodeUnauthenticated, "")
	if strings.Contains(err.Error(), "required") {
		t.Fatalf("a bad caller learned a validation detail: %v", err)
	}

	_, err = r.a.Teardown(ctx, agentv1.TeardownRequest{Caller: bad.Caller})
	wantErr(t, err, errorsv1.CodeUnauthenticated, "")
	_, err = r.a.Status(ctx, agentv1.StatusRequest{Caller: bad.Caller})
	wantErr(t, err, errorsv1.CodeUnauthenticated, "")
}

func TestAValidServiceThatIsNotAllowedIsPermissionDenied(t *testing.T) {
	r := newRig(t)
	req := provReq("a", "k1")
	req.Caller = agentv1.Caller{ServiceID: "wallet"}
	_, err := r.provisionWith(req)
	wantErr(t, err, errorsv1.CodePermissionDenied, "")
	if len(r.rt.Calls()) != 0 {
		t.Fatalf("a refused caller reached the engine: %v", r.rt.Calls())
	}
}

func TestAProductInstanceCallerIsRefused(t *testing.T) {
	r := newRig(t)
	req := provReq("a", "k1")
	req.Caller = agentv1.Caller{ServiceID: "bot_9"}
	_, err := r.provisionWith(req)
	wantErr(t, err, errorsv1.CodeUnauthenticated, "")
}

func TestAnAgentWithNoAllowedCallersRefusesEveryCommand(t *testing.T) {
	r := newRig(t)
	a, err := New(r.cfg, Deps{Runtime: r.rt, Auth: newAuth(""), Now: r.clk.Now})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	_, err = a.Provision(context.Background(), provReq("a", "k"))
	wantErr(t, err, errorsv1.CodePermissionDenied, "")
}

// ── validation ────────────────────────────────────────────────────────────

func TestAMalformedRequestIsInvalidArgument(t *testing.T) {
	r := newRig(t)
	req := provReq("a", "k1")
	req.ArtifactRef = "registry.example/uploader:latest"
	_, err := r.provisionWith(req)
	wantErr(t, err, errorsv1.CodeInvalidArgument, "")
}

func TestARequestForAnotherServerIsWrongServer(t *testing.T) {
	r := newRig(t)
	req := provReq("a", "k1")
	req.Server = "s2"
	_, err := r.provisionWith(req)
	wantErr(t, err, errorsv1.CodeInvalidArgument, ReasonWrongServer)
	if len(r.rt.Calls()) != 0 {
		t.Fatalf("engine touched: %v", r.rt.Calls())
	}
}

func TestAnInstanceOrProductThatCouldNamePathsIsRefused(t *testing.T) {
	r := newRig(t)
	for _, inst := range []string{"../etc", "a/b", ".hidden", "a b", ".."} {
		_, err := r.provision(inst, "k")
		wantErr(t, err, errorsv1.CodeInvalidArgument, "")
	}
	for _, product := range []string{"../base", "a/b", ".env", "x\\y"} {
		req := provReq("ok", "k")
		req.Product = product
		_, err := r.provisionWith(req)
		wantErr(t, err, errorsv1.CodeInvalidArgument, "")
	}
	if _, err := os.Stat(filepath.Join(r.root, "..", "etc")); err == nil {
		t.Fatal("a traversal id created a directory")
	}
}

// ── idempotency ───────────────────────────────────────────────────────────

func TestARepeatedKeyDoesNothingTwice(t *testing.T) {
	r := newRig(t)
	first := r.mustProvision("a", "k1")
	if first.Observed != agentv1.ObservedProvisioning || first.Duplicate {
		t.Fatalf("first = %+v", first)
	}
	second, err := r.provision("a", "k1")
	if err != nil {
		t.Fatal(err)
	}
	r.a.Wait()
	if !second.Duplicate {
		t.Fatalf("second = %+v, want Duplicate", second)
	}
	if n := r.rt.Count("create " + LocalName("a")); n != 1 {
		t.Fatalf("created %d times", n)
	}
	if n := r.rt.Count("start " + LocalName("a")); n != 1 {
		t.Fatalf("started %d times", n)
	}
}

func TestADuplicateReportsTheCurrentStateNotProvisioning(t *testing.T) {
	r := newRig(t)
	r.mustProvision("a", "k1")
	rep, err := r.provision("a", "k1")
	if err != nil || rep.Observed != agentv1.ObservedRunning {
		t.Fatalf("rep = %+v, %v; want running (health 200)", rep, err)
	}
}

func TestAnotherKeyForTheSameInstanceIsAlreadyExists(t *testing.T) {
	r := newRig(t)
	r.mustProvision("a", "k1")
	_, err := r.provision("a", "k2")
	wantErr(t, err, errorsv1.CodeAlreadyExists, ReasonOtherKey)
	if n := r.rt.Count("create " + LocalName("a")); n != 1 {
		t.Fatalf("created %d times", n)
	}
}

func TestAnUnmanagedContainerWithTheNameIsNotAdoptedOrTouched(t *testing.T) {
	r := newRig(t)
	r.rt.AddContainer(runtime.State{Name: LocalName("a"), Status: "running", Labels: map[string]string{}})
	_, err := r.provision("a", "k1")
	wantErr(t, err, errorsv1.CodeAlreadyExists, ReasonOtherKey)
	if got := r.rt.Calls(); len(got) != 0 {
		t.Fatalf("engine mutated: %v", got)
	}
}

func TestALostCreateRaceIsAnsweredFromTheWinner(t *testing.T) {
	r := newRig(t)
	// The other provision creates the container between our inspect and create.
	r.rt.BeforeCreate = func(spec runtime.Spec) {
		r.rt.AddContainer(runtime.State{Name: spec.Name, Status: "created", Labels: spec.Labels})
	}
	rep, err := r.provision("a", "k1")
	if err != nil || !rep.Duplicate {
		t.Fatalf("rep = %+v, %v; want Duplicate after a 409", rep, err)
	}

	r2 := newRig(t)
	r2.rt.BeforeCreate = func(spec runtime.Spec) {
		l := map[string]string{LabelManaged: "true", LabelProvisionKey: "someone-else"}
		r2.rt.AddContainer(runtime.State{Name: spec.Name, Status: "created", Labels: l})
	}
	_, err = r2.provision("a", "k1")
	wantErr(t, err, errorsv1.CodeAlreadyExists, ReasonOtherKey)
}

func TestConcurrentProvisionsOfOneInstanceCreateExactlyOneContainer(t *testing.T) {
	r := newRig(t)
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := r.provision("a", "same"); err != nil {
				t.Errorf("Provision = %v", err)
			}
		}()
	}
	wg.Wait()
	r.a.Wait()
	if n := r.rt.Count("create " + LocalName("a")); n != 1 {
		t.Fatalf("created %d containers", n)
	}
	if n := r.rt.Count("start " + LocalName("a")); n != 1 {
		t.Fatalf("started %d times", n)
	}
}

func TestConcurrentProvisionsNeverExceedCapacity(t *testing.T) {
	r := newRig(t, func(c *Config) { c.Capacity = 2 })
	var wg sync.WaitGroup
	var mu sync.Mutex
	ok := 0
	for _, id := range []string{"a", "b", "c", "d", "e"} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := r.provision(id, "k-"+id); err == nil {
				mu.Lock()
				ok++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	r.a.Wait()
	if ok != 2 {
		t.Fatalf("%d provisions succeeded, want exactly the capacity 2", ok)
	}
}

// ── preconditions ─────────────────────────────────────────────────────────

func TestAnInstanceThatWasTornDownCannotBeProvisionedAgain(t *testing.T) {
	r := newRig(t)
	r.mustProvision("a", "k1")
	if _, err := r.teardown("a", "t1"); err != nil {
		t.Fatal(err)
	}
	r.a.Wait()
	_, err := r.provision("a", "k1")
	wantErr(t, err, errorsv1.CodeFailedPrecondition, ReasonInstanceGone)
	_, err = r.provision("a", "k-new")
	wantErr(t, err, errorsv1.CodeFailedPrecondition, ReasonInstanceGone)
}

func TestADrainingServerRefusesNewInstances(t *testing.T) {
	r := newRig(t, func(c *Config) { c.Draining = true })
	_, err := r.provision("a", "k1")
	wantErr(t, err, errorsv1.CodeFailedPrecondition, ReasonDraining)
}

func TestAnImageNotOnTheWhitelistIsRefusedEvenIfPresent(t *testing.T) {
	r := newRig(t)
	other := "registry.example/other@sha256:" + strings.Repeat("b", 64)
	r.rt.AddImage(runtime.Image{ID: otherID, RepoDigests: []string{other}})
	req := provReq("a", "k1")
	req.ArtifactRef = other
	_, err := r.provisionWith(req)
	wantErr(t, err, errorsv1.CodeFailedPrecondition, ReasonImageNotAllowed)
}

func TestTheWhitelistMatchIsExactNotAPrefix(t *testing.T) {
	r := newRig(t)
	req := provReq("a", "k1")
	req.ArtifactRef = imgRef + "0"
	_, err := r.provisionWith(req)
	wantErr(t, err, errorsv1.CodeFailedPrecondition, ReasonImageNotAllowed)
}

func TestAnAllowedImageThatIsNotOnTheMachineIsRefused(t *testing.T) {
	r := newRig(t)
	ref := "registry.example/missing@sha256:" + strings.Repeat("c", 64)
	r.cfg.AllowedImages = append(r.cfg.AllowedImages, ref)
	a, _ := New(r.cfg, Deps{Runtime: r.rt, Auth: newAuth(secret, "creator"), Prober: r.probe,
		MemAvailable: func() (int64, error) { return 4096, nil }, Now: r.clk.Now})
	defer a.Close()
	req := provReq("a", "k1")
	req.ArtifactRef = ref
	_, err := a.Provision(context.Background(), req)
	wantErr(t, err, errorsv1.CodeFailedPrecondition, ReasonImageNotPresent)
}

func TestAnImageIsFoundByRepoDigest(t *testing.T) {
	r := newRig(t)
	r.mustProvision("a", "k1")
	if got := r.rt.Specs()[0].Image; got != imgID {
		t.Fatalf("Image = %q, want the local id %q", got, imgID)
	}
}

func TestALoadedImageWithNoRepoDigestsIsFoundByItsId(t *testing.T) {
	rt := newRig(t)
	// Fresh engine holding only a docker-loaded image: id == digest, no RepoDigests.
	rt.rt = freshRuntime(rt.clk.Now)
	rt.rt.AddImage(runtime.Image{ID: digest})
	a, _ := New(rt.cfg, Deps{Runtime: rt.rt, Auth: newAuth(secret, "creator"), Prober: rt.probe,
		MemAvailable: func() (int64, error) { return 4096, nil }, Now: rt.clk.Now})
	defer a.Close()
	if _, err := a.Provision(context.Background(), provReq("a", "k1")); err != nil {
		t.Fatalf("Provision = %v", err)
	}
	a.Wait()
	if got := rt.rt.Specs()[0].Image; got != digest {
		t.Fatalf("Image = %q, want %q", got, digest)
	}
}

func TestAFullServerIsNoCapacity(t *testing.T) {
	r := newRig(t, func(c *Config) { c.Capacity = 1 })
	r.mustProvision("a", "k1")
	_, err := r.provision("b", "k2")
	wantErr(t, err, errorsv1.CodeResourceExhausted, ReasonNoCapacity)
}

func TestATornDownInstanceNoLongerCountsAgainstCapacity(t *testing.T) {
	r := newRig(t, func(c *Config) { c.Capacity = 1 })
	r.mustProvision("a", "k1")
	if _, err := r.teardown("a", "t"); err != nil {
		t.Fatal(err)
	}
	// Tombstoned but the container may still be there: the slot is free.
	if _, err := r.provision("b", "k2"); err != nil {
		t.Fatalf("Provision = %v", err)
	}
}

func TestNotEnoughFreeMemoryIsNoMemory(t *testing.T) {
	r := newRig(t)
	r.mem = 100 // below the 256 default
	_, err := r.provision("a", "k1")
	wantErr(t, err, errorsv1.CodeResourceExhausted, ReasonNoMemory)
}

func TestTheMemoryBudgetCountsWhatEarlierContainersReserved(t *testing.T) {
	r := newRig(t, func(c *Config) { c.MemoryBudgetMB = 600 })
	r.mustProvision("a", "k1") // reserves 256 → 344 left
	req := provReq("b", "k2")
	req.MemoryMB = 400
	_, err := r.provisionWith(req)
	wantErr(t, err, errorsv1.CodeResourceExhausted, ReasonNoMemory)
	req.MemoryMB = 344
	if _, err := r.provisionWith(req); err != nil {
		t.Fatalf("Provision(344) = %v", err)
	}
}

func TestRequestedMemoryIsCappedNotRefused(t *testing.T) {
	r := newRig(t)
	req := provReq("a", "k1")
	req.MemoryMB = 100000
	if _, err := r.provisionWith(req); err != nil {
		t.Fatal(err)
	}
	r.a.Wait()
	if got := r.rt.Specs()[0].MemoryBytes; got != 512<<20 {
		t.Fatalf("MemoryBytes = %d, want 512 MiB (MaxMemoryMB)", got)
	}
}

func TestAnUnreadableMemoryFigureIsAnInternalErrorNotAnAdmission(t *testing.T) {
	r := newRig(t)
	r.memErr = os_errExample
	_, err := r.provision("a", "k1")
	wantErr(t, err, errorsv1.CodeInternal, "")
	if len(r.rt.Calls()) != 0 {
		t.Fatalf("created despite no memory reading: %v", r.rt.Calls())
	}
}

func TestAnUnavailableEngineIsUnavailable(t *testing.T) {
	r := newRig(t)
	r.rt.SetUnavailable(true)
	_, err := r.provision("a", "k1")
	wantErr(t, err, errorsv1.CodeUnavailable, "")
	if _, err := os.Stat(filepath.Join(r.root, LocalName("a"))); err == nil {
		t.Fatal("a data directory was made for a provision that never reached the engine")
	}
}

// ── what is created ───────────────────────────────────────────────────────

func TestTheCreateSpecCarriesTheLocalImageDataBindUserAndLimits(t *testing.T) {
	r := newRig(t)
	req := provReq("a", "k1")
	req.MemoryMB = 300
	if _, err := r.provisionWith(req); err != nil {
		t.Fatal(err)
	}
	r.a.Wait()
	s := r.rt.Specs()[0]
	checks := map[string]bool{
		"name":    s.Name == LocalName("a"),
		"image":   s.Image == imgID,
		"bind":    s.DataHostPath == filepath.Join(r.root, LocalName("a")) && s.DataPath == "/data",
		"user":    s.User == "65532:65532",
		"memory":  s.MemoryBytes == 300<<20,
		"cpus":    s.NanoCPUs == 1_500_000_000,
		"pids":    s.PidsLimit == 256,
		"restart": s.MaxRestarts == 5,
		"network": s.Network == "pn",
		"stop":    s.StopTimeout.Seconds() == productv1.StopGraceSeconds,
	}
	for name, ok := range checks {
		if !ok {
			t.Errorf("spec %s wrong: %+v", name, s)
		}
	}
	for k, want := range map[string]string{
		LabelManaged: "true", LabelInstance: "a", LabelProvisionKey: "k1", LabelArtifactRef: imgRef,
		LabelOwner: "tg:42", LabelProduct: "uploader", LabelVersion: "1.2.3", LabelSubscription: "sub-1",
	} {
		if s.Labels[k] != want {
			t.Errorf("label %s = %q, want %q", k, s.Labels[k], want)
		}
	}
	fi, err := os.Stat(filepath.Join(r.root, LocalName("a")))
	if err != nil || fi.Mode().Perm() != 0o700 {
		t.Fatalf("data dir = %v, %v; want 0700", fi, err)
	}
}

func TestDefaultMemoryIsUsedWhenTheRequestAsksForNone(t *testing.T) {
	r := newRig(t)
	r.mustProvision("a", "k1")
	if got := r.rt.Specs()[0].MemoryBytes; got != 256<<20 {
		t.Fatalf("MemoryBytes = %d", got)
	}
}

func TestTheContainerIsStartedInTheBackground(t *testing.T) {
	r := newRig(t)
	rep, err := r.provision("a", "k1")
	if err != nil || rep.Observed != agentv1.ObservedProvisioning {
		t.Fatalf("rep = %+v, %v", rep, err)
	}
	r.a.Wait()
	if st, _ := r.rt.Container(LocalName("a")); st.Status != "running" {
		t.Fatalf("status = %q after Wait", st.Status)
	}
}

func TestChownDataHandsTheDirectoryToTheConfiguredUser(t *testing.T) {
	uid, gid := os.Getuid(), os.Getgid()
	if uid == 0 || gid == 0 {
		t.Skip("root test user is refused by LAW-AGENT-REG-01 non-root product user")
	}
	r := newRig(t, func(c *Config) {
		c.ChownData = true
		c.User = itoa(uid) + ":" + itoa(gid)
	})
	r.mustProvision("a", "k1") // chown to ourselves is permitted without root
}

// ── environment ───────────────────────────────────────────────────────────

func TestTheEnvironmentIsLayeredBaseThenProductThenPlatformVariables(t *testing.T) {
	r := newRig(t, func(c *Config) { c.PlatformKey = strings.Repeat("ab", 32) })
	writeFile(t, filepath.Join(r.envDir, "base.env"), "NATS_URL=nats://base\nREDIS_URL=redis://base\nSHARED=base\n")
	writeFile(t, filepath.Join(r.envDir, "uploader.env"), "SHARED=product\nUPLOADER_POSTGRES_DSN=\"postgres://x\"\n")
	writeFile(t, filepath.Join(r.envDir, "other.env"), "NOT_FOR_US=1\n")
	req := provReq("a", "k1")
	req.Free = true
	req.PlatformSlots = 1
	req.Settings = []byte(`{"token":"123:abc"}`)
	if _, err := r.provisionWith(req); err != nil {
		t.Fatal(err)
	}
	r.a.Wait()
	env := envMap(r.rt.Specs()[0].Env)
	want := map[string]string{
		"NATS_URL": "nats://base", "REDIS_URL": "redis://base", "SHARED": "product",
		"UPLOADER_POSTGRES_DSN": "postgres://x",
		productv1.EnvInstanceID: "a", productv1.EnvProduct: "uploader", productv1.EnvVersion: "1.2.3",
		productv1.EnvOwner: "tg:42", productv1.EnvSubscription: "sub-1", productv1.EnvDataDir: "/data",
		productv1.EnvHealthAddr: ":8080", productv1.EnvAdminAddr: ":8081", productv1.EnvFree: "1",
		productv1.EnvPlatformSlots: "1", productv1.EnvSettings: `{"token":"123:abc"}`,
		productv1.EnvPlatformKey: strings.Repeat("ab", 32),
	}
	for k, v := range want {
		if env[k] != v {
			t.Errorf("%s = %q, want %q", k, env[k], v)
		}
	}
	if _, ok := env["NOT_FOR_US"]; ok {
		t.Error("another product's env file leaked in")
	}
}

func TestFreeSettingsAndPlatformKeyAreAbsentWhenNotApplicable(t *testing.T) {
	r := newRig(t)
	r.mustProvision("a", "k1")
	env := envMap(r.rt.Specs()[0].Env)
	for _, k := range []string{productv1.EnvFree, productv1.EnvSettings, productv1.EnvPlatformKey} {
		if v, ok := env[k]; ok {
			t.Errorf("%s = %q, want unset", k, v)
		}
	}
	if env[productv1.EnvPlatformSlots] != "2" {
		t.Errorf("slots = %q", env[productv1.EnvPlatformSlots])
	}
}

func TestAFileCannotOverrideAReservedVariable(t *testing.T) {
	r := newRig(t)
	writeFile(t, filepath.Join(r.envDir, "base.env"),
		"PRODUCT_INSTANCE_ID=evil\nPRODUCT_FREE=1\nPRODUCT_SETTINGS={\"x\":1}\nPRODUCT_PLATFORM_KEY=ff\nPRODUCT_DATA_DIR=/host\n")
	writeFile(t, filepath.Join(r.envDir, "uploader.env"), "PRODUCT_OWNER=evil\nPRODUCT_PLATFORM_SLOTS=9\n")
	r.mustProvision("a", "k1")
	env := envMap(r.rt.Specs()[0].Env)
	if env[productv1.EnvInstanceID] != "a" || env[productv1.EnvOwner] != "tg:42" ||
		env[productv1.EnvDataDir] != "/data" || env[productv1.EnvPlatformSlots] != "2" {
		t.Fatalf("a file overrode a reserved variable: %v", env)
	}
	for _, k := range []string{productv1.EnvFree, productv1.EnvSettings, productv1.EnvPlatformKey} {
		if _, ok := env[k]; ok {
			t.Errorf("file-provided %s survived although the request does not set it", k)
		}
	}
}

func TestAMalformedEnvFileFailsTheProvisionWithoutLeakingItsContent(t *testing.T) {
	r := newRig(t)
	writeFile(t, filepath.Join(r.envDir, "base.env"), "this-is-super-secret\n")
	_, err := r.provision("a", "k1")
	wantErr(t, err, errorsv1.CodeInternal, "")
	if strings.Contains(err.(*errorsv1.Error).Message, "secret") {
		t.Fatalf("message leaks: %v", err)
	}
	if r.rt.Count("create "+LocalName("a")) != 0 {
		t.Fatal("container created with a broken environment")
	}
}

func TestAProductNameFileIsNeverReadOutsideTheEnvDir(t *testing.T) {
	r := newRig(t)
	writeFile(t, filepath.Join(filepath.Dir(r.envDir), "evil.env"), "LEAK=1\n")
	req := provReq("a", "k1")
	req.Product = "../evil"
	_, err := r.provisionWith(req)
	wantErr(t, err, errorsv1.CodeInvalidArgument, "")
}

func TestNeitherSettingsNorEnvValuesAreLogged(t *testing.T) {
	var buf strings.Builder
	r := newRig(t)
	r.a.log = newTextLogger(&buf)
	writeFile(t, filepath.Join(r.envDir, "base.env"), "DB_PASSWORD=hunter2-secret\nPRODUCT_OWNER=hunter2-secret\n")
	req := provReq("a", "k1")
	req.Settings = []byte(`{"token":"tok-123456"}`)
	if _, err := r.provisionWith(req); err != nil {
		t.Fatal(err)
	}
	r.a.Wait()
	r.tick()
	for _, s := range []string{"hunter2-secret", "tok-123456"} {
		if strings.Contains(buf.String(), s) {
			t.Fatalf("log contains %q:\n%s", s, buf.String())
		}
	}
	if !strings.Contains(buf.String(), "PRODUCT_OWNER") {
		t.Fatalf("the reserved key name should be logged:\n%s", buf.String())
	}
}
