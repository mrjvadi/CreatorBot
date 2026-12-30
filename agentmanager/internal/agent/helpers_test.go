package agent

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	agentv1 "github.com/mrjvadi/platform-contracts/agent/v1"
	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"

	"github.com/mrjvadi/agentmanager/internal/auth"
	"github.com/mrjvadi/agentmanager/internal/runtime"
	"github.com/mrjvadi/agentmanager/internal/runtime/fake"
)

const (
	secret  = "master-secret"
	digest  = "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	imgRef  = "registry.example/uploader@" + digest
	imgID   = "sha256:1111111111111111111111111111111111111111111111111111111111111111"
	otherID = "sha256:2222222222222222222222222222222222222222222222222222222222222222"
)

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}
func (c *clock) Add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

type fakeProber struct {
	mu     sync.Mutex
	status int
	err    error
	urls   []string

	// fn, when set, answers instead of status and err.
	fn func(url string) (int, error)
}

func (p *fakeProber) Probe(_ context.Context, url string) (int, error) {
	p.mu.Lock()
	fn := p.fn
	p.urls = append(p.urls, url)
	status, err := p.status, p.err
	p.mu.Unlock()
	if fn != nil {
		return fn(url)
	}
	return status, err
}
func (p *fakeProber) set(status int, err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.status, p.err = status, err
}
func (p *fakeProber) count() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.urls)
}

type rig struct {
	t      *testing.T
	a      *Agent
	rt     *fake.Runtime
	cfg    Config
	clk    *clock
	probe  *fakeProber
	mem    int64
	memErr error
	root   string
	envDir string
	deps   Deps

	// onSleep runs at every pause of the gate, after the clock moved.
	onSleep func()
}

// sleep is the upgrade gate's pacing in tests: time moves by the fake clock,
// instantly.
func (r *rig) sleep(ctx context.Context, d time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	r.clk.Add(d)
	if f := r.onSleep; f != nil {
		f()
	}
	return nil
}

func newRig(t *testing.T, mutate ...func(*Config)) *rig {
	t.Helper()
	root := t.TempDir()
	r := &rig{
		t: t, rt: fake.New(), root: root, envDir: filepath.Join(t.TempDir(), "env"),
		clk:   &clock{t: time.Date(2026, 10, 30, 12, 0, 0, 0, time.UTC)},
		probe: &fakeProber{status: 200},
		mem:   4096,
	}
	r.rt.SetClock(r.clk.Now)
	r.rt.AddImage(runtime.Image{ID: imgID, RepoDigests: []string{imgRef}})
	r.cfg = Config{
		ServerID: "s1", Region: "eu", Capacity: 3,
		AllowedImages: []string{imgRef}, DataRoot: root, EnvDir: r.envDir,
		Network: "pn", User: "65532:65532", PlatformKey: "",
		DefaultMemoryMB: 256, MaxMemoryMB: 512, MemoryBudgetMB: 2048,
		CPUs: 1.5, PidsLimit: 256, MaxRestarts: 5,
		StartupGrace: 2 * time.Minute, HealthProbe: true,
		TickEvery: 5 * time.Second, RestartBackoff: 10 * time.Second, MaxRestartBackoff: time.Minute,
	}
	for _, m := range mutate {
		m(&r.cfg)
	}
	r.deps = Deps{
		Runtime: r.rt, Auth: auth.New(secret, "creator"), Prober: r.probe,
		MemAvailable: func() (int64, error) { return r.mem, r.memErr },
		Now:          r.clk.Now, Sleep: r.sleep,
	}
	a, err := New(r.cfg, r.deps)
	if err != nil {
		t.Fatal(err)
	}
	r.a = a
	t.Cleanup(a.Close)
	return r
}

func creator() agentv1.Caller {
	return agentv1.Caller{ServiceID: "creator", ServiceKey: auth.ComputeServiceKey(secret, "creator")}
}

func provReq(instance, key string) agentv1.ProvisionRequest {
	return agentv1.ProvisionRequest{
		Caller: creator(), Key: key, Instance: instance, Server: "s1", ArtifactRef: imgRef,
		Owner: "tg:42", Product: "uploader", Version: "1.2.3", Subscription: "sub-1",
		PlatformSlots: 2, Title: "My bot",
	}
}

func (r *rig) provision(instance, key string) (agentv1.ProvisionReply, error) {
	return r.a.Provision(context.Background(), provReq(instance, key))
}

func (r *rig) mustProvision(instance, key string) agentv1.ProvisionReply {
	r.t.Helper()
	rep, err := r.provision(instance, key)
	if err != nil {
		r.t.Fatalf("Provision(%s) = %v", instance, err)
	}
	r.a.Wait()
	return rep
}

func (r *rig) status(instance string) agentv1.InstanceStatus {
	r.t.Helper()
	st, err := r.a.Status(context.Background(), agentv1.StatusRequest{Caller: creator(), Instance: instance})
	if err != nil {
		r.t.Fatalf("Status(%s) = %v", instance, err)
	}
	return st
}

func (r *rig) teardown(instance, key string) (agentv1.TeardownReply, error) {
	return r.a.Teardown(context.Background(), agentv1.TeardownRequest{Caller: creator(), Key: key, Instance: instance})
}

func (r *rig) tick() agentv1.Heartbeat {
	r.t.Helper()
	hb, err := r.a.Tick(context.Background())
	if err != nil {
		r.t.Fatalf("Tick = %v", err)
	}
	r.a.Wait()
	return hb
}

func (r *rig) tombstone(instance string) string {
	return filepath.Join(r.root, ".tombstones", LocalName(instance))
}

func wantErr(t *testing.T, err error, code errorsv1.Code, reason string) {
	t.Helper()
	if err == nil {
		t.Fatalf("want %s/%q, got nil error", code, reason)
	}
	var e *errorsv1.Error
	if !errors.As(err, &e) {
		t.Fatalf("want *errorsv1.Error, got %T: %v", err, err)
	}
	if e.Code != code || errorsv1.Reason(err) != reason {
		t.Fatalf("got %s/%q (%s), want %s/%q", e.Code, errorsv1.Reason(err), e.Message, code, reason)
	}
}

func writeFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}
