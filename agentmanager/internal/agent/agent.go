package agent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	agentv1 "github.com/mrjvadi/platform-contracts/agent/v1"
	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
	productv1 "github.com/mrjvadi/platform-contracts/product/v1"

	"github.com/mrjvadi/agentmanager/internal/envfile"
	"github.com/mrjvadi/agentmanager/internal/runtime"
)

// Labels the agent puts on every container it makes (DESIGN.md §5). Only a
// container carrying LabelManaged=true is ever listed, reported, stopped or
// removed: the agent shares an engine with the platform's own services, and
// "stop whatever the message names" is how a database goes down (§2).
const (
	LabelManaged      = "platform.managed"
	LabelInstance     = "platform.instance"
	LabelProvisionKey = "platform.provision_key"
	LabelArtifactRef  = "platform.artifact_ref"
	LabelOwner        = "platform.owner"
	LabelProduct      = "platform.product"
	LabelVersion      = "platform.version"
	LabelSubscription = "platform.subscription"

	// LabelPublicURL is the PRODUCT_PUBLIC_URL the container runs with (absent
	// when it has none), and LabelReconfigureKey the key of the last applied
	// reconfigure. Neither is a secret; they let reconfigure tell what runs.
	LabelPublicURL      = "platform.public_url"
	LabelReconfigureKey = "platform.reconfigure_key"

	// LabelEgress is the mark of the egress the container runs with (absent
	// when it connects directly). It decides the container's network.
	LabelEgress = "platform.egress"

	// LabelUpgradeKey is the key of the upgrade that made the container and
	// LabelPrevArtifactRef the image it replaced. The key is how recovery
	// tells the new container from the old one when both have the instance's
	// name at different moments (UPGRADE.md §2.6).
	LabelUpgradeKey      = "platform.upgrade_key"
	LabelPrevArtifactRef = "platform.prev_artifact_ref"

	// LabelJob marks a one-shot job container (its value is the kind),
	// LabelJobKey is the request key and LabelJobTimeout the seconds it may
	// run. A job container has no LabelInstance.
	LabelJob        = "platform.job"
	LabelJobKey     = "platform.job_key"
	LabelJobTimeout = "platform.job_timeout"
)

const (
	containerPrefix = "inst-"
	dataPath        = "/data"
	healthPort      = "8080"
	adminPort       = "8081"
	publicPort      = "8082"
	tombstoneDir    = ".tombstones"
	stopGrace       = productv1.StopGraceSeconds * time.Second
	mib             = 1 << 20
)

// Agent runs product containers. Build one with New.
type Agent struct {
	cfg Config
	d   Deps
	log *slog.Logger

	// locks holds one mutex per instance id, so concurrent provision,
	// teardown and status of one instance take turns while different
	// instances run in parallel. Entries are never removed: an id costs a
	// few bytes, and removing one while another goroutine holds it would
	// hand two callers different mutexes.
	lmu   sync.Mutex
	locks map[string]*sync.Mutex

	// admit serializes the capacity and memory check with the create that
	// follows it. Without it, two different instances could both see the
	// last free slot.
	admit sync.Mutex

	// smu guards the in-memory supervision state below. None of it needs to
	// survive a restart: probes are re-taken and backoff starts over, which
	// is the safe direction (DESIGN.md §5).
	smu       sync.Mutex
	probes    map[string]probeResult
	restarts  map[string]*restartState
	finishing map[string]bool

	// reconfiguring holds the key of a reconfigure in flight per instance, so
	// Tick does not restart the container that is being stopped on purpose.
	// The durable half of a reconfigure is a file (pending.go).
	reconfiguring map[string]string

	// upgrading holds the instances with a live upgrade goroutine, so Tick
	// does not start a second one for a journal that is being driven.
	upgrading map[string]bool

	// imu guards allowed, the image whitelist. It is replaceable at run time
	// (SetAllowedImages, on SIGHUP).
	imu     sync.RWMutex
	allowed []string

	// jmu serializes the admission of jobs; jobFails remembers the jobs that
	// never got a container, so their failure can still be reported.
	jmu      sync.Mutex
	jobFails map[string]agentv1.JobStatus

	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup
	closed bool
	cmu    sync.Mutex
}

type probeResult struct {
	ok bool
	at time.Time
}

type restartState struct {
	attempts int
	next     time.Time
}

// New builds an Agent. It does not touch the engine or the disk.
func New(cfg Config, d Deps) (*Agent, error) {
	cfg.applyDefaults()
	if err := cfg.validate(); err != nil {
		return nil, err
	}
	if err := d.validate(); err != nil {
		return nil, err
	}
	if d.Prober == nil {
		d.Prober = NewHTTPProber()
	}
	if d.Host == nil {
		d.Host = ProcHostFacts
	}
	if d.MemAvailable == nil {
		d.MemAvailable = ProcMemAvailable
	}
	if d.Now == nil {
		d.Now = time.Now
	}
	if d.Logger == nil {
		d.Logger = discardLogger()
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &Agent{
		cfg: cfg, d: d, log: d.Logger,
		locks:     map[string]*sync.Mutex{},
		probes:    map[string]probeResult{},
		restarts:  map[string]*restartState{},
		finishing: map[string]bool{},

		reconfiguring: map[string]string{},
		upgrading:     map[string]bool{},
		allowed:       append([]string(nil), cfg.AllowedImages...),
		jobFails:      map[string]agentv1.JobStatus{},
		ctx:           ctx, cancel: cancel,
	}, nil
}

// Wait blocks until background work (container starts, teardown completion)
// has finished. Tests use it to be deterministic.
func (a *Agent) Wait() { a.wg.Wait() }

// Close stops accepting background work, cancels what is running and waits
// for it. A teardown cut short is finished by the next Tick, or after a
// restart, because its tombstone is already on disk.
func (a *Agent) Close() {
	a.cmu.Lock()
	a.closed = true
	a.cmu.Unlock()
	a.cancel()
	a.wg.Wait()
}

// bg runs fn in the background. It reports false when the agent is closed.
func (a *Agent) bg(fn func(ctx context.Context)) bool {
	a.cmu.Lock()
	if a.closed {
		a.cmu.Unlock()
		return false
	}
	a.wg.Add(1)
	a.cmu.Unlock()
	go func() {
		defer a.wg.Done()
		fn(a.ctx)
	}()
	return true
}

func (a *Agent) lock(instance string) *sync.Mutex {
	a.lmu.Lock()
	defer a.lmu.Unlock()
	m, ok := a.locks[instance]
	if !ok {
		m = &sync.Mutex{}
		a.locks[instance] = m
	}
	return m
}

// ── shared plumbing ────────────────────────────────────────────────────────

// LocalName maps an instance id to the one name this machine uses for it: the
// container name, the DNS host of its health and admin URLs, its data
// directory and its tombstone file. The id itself (which may hold ':') only
// appears in the platform.instance label and in replies.
//
// It is "inst-" + the first 24 hex digits of sha256(id):
//   - a DNS label is at most 63 characters of [a-z0-9-]; ids are up to 128
//     characters and may hold ':', so the id cannot be used directly;
//   - it must be injective in practice. Replacing ':' with '-' would make
//     "inst:a" and "inst-a" the same name; 96 bits of a hash make a
//     collision negligible, and a stray container that does collide is
//     caught by the label check in managed;
//   - hex is valid in Docker names, DNS and paths ('/', '.', '..' cannot occur).
func LocalName(instance string) string {
	sum := sha256.Sum256([]byte(instance))
	return containerPrefix + hex.EncodeToString(sum[:])[:24]
}

func containerName(instance string) string { return LocalName(instance) }
func (a *Agent) tombstonePath(instance string) string {
	return filepath.Join(a.cfg.DataRoot, tombstoneDir, LocalName(instance))
}
func (a *Agent) dataDir(instance string) string {
	return filepath.Join(a.cfg.DataRoot, LocalName(instance))
}

func (a *Agent) tombstoned(instance string) bool {
	_, err := os.Stat(a.tombstonePath(instance))
	return err == nil
}

// authorize runs before anything else: a caller that cannot prove who it is
// must not learn from the reply whether its request was well-formed.
func (a *Agent) authorize(ctx context.Context, c agentv1.Caller) error {
	if err := a.d.Auth.Check(ctx, c.ServiceID); err != nil {
		a.log.Warn("command refused", "caller", c.ServiceID, "reason", err.Error())
		return fromAuth(err)
	}
	return nil
}

func invalid(msg string) error {
	return errorsv1.New(errorsv1.CodeInvalidArgument, msg)
}

func checkInstance(id string) error {
	if !instanceRE.MatchString(id) {
		// Ids become container names and file names; anything that could
		// climb out of DataRoot is refused here, once.
		return invalid("agentv1: instance is not a valid id")
	}
	return nil
}

// managed inspects the container of an instance. A container with the right
// name that the agent did not make is reported as absent, and logged: it is
// not ours to describe, stop or delete.
func (a *Agent) managed(ctx context.Context, instance string) (runtime.State, bool, error) {
	st, err := a.d.Runtime.Inspect(ctx, containerName(instance))
	if errors.Is(err, runtime.ErrNotFound) {
		return runtime.State{}, false, nil
	}
	if err != nil {
		return runtime.State{}, false, err
	}
	if st.Labels[LabelManaged] != "true" {
		a.log.Warn("ignoring container that is not managed", "instance", instance)
		return runtime.State{}, false, nil
	}
	if got := st.Labels[LabelInstance]; got != instance {
		a.log.Warn("ignoring container whose instance label differs from the request",
			"instance", instance, "container", st.Name, "label", got)
		return runtime.State{}, false, nil
	}
	return st, true, nil
}

// inspectNamed is managed for one of the instance's names: its own, or the
// -prev and -failed an upgrade leaves beside it.
func (a *Agent) inspectNamed(ctx context.Context, instance, name string) (runtime.State, bool, error) {
	st, err := a.d.Runtime.Inspect(ctx, name)
	if errors.Is(err, runtime.ErrNotFound) {
		return runtime.State{}, false, nil
	}
	if err != nil {
		return runtime.State{}, false, err
	}
	if st.Labels[LabelManaged] != "true" || st.Labels[LabelInstance] != instance {
		a.log.Warn("ignoring container that is not this instance's", "instance", instance, "container", name)
		return runtime.State{}, false, nil
	}
	return st, true, nil
}

// ownContainers returns every managed container the instance has.
func (a *Agent) ownContainers(ctx context.Context, instance string) ([]runtime.State, error) {
	var out []runtime.State
	for _, name := range []string{containerName(instance), prevName(instance), failedName(instance)} {
		st, ok, err := a.inspectNamed(ctx, instance, name)
		if err != nil {
			return nil, err
		}
		if ok {
			out = append(out, st)
		}
	}
	return out, nil
}

func (a *Agent) engineErr(op, instance string, err error) error {
	if errors.Is(err, runtime.ErrUnavailable) {
		a.log.Warn("engine unavailable", "op", op, "instance", instance)
	} else {
		a.log.Error("engine call failed", "op", op, "instance", instance, "err", err)
	}
	return fromRuntime(err)
}

func (a *Agent) internalErr(op, instance string, err error) error {
	a.log.Error("internal failure", "op", op, "instance", instance, "err", err)
	return internal(err)
}

// imageID finds ref on the machine (DESIGN.md §9): an image whose RepoDigests
// holds the exact reference came from a registry; one whose id is the digest
// was loaded by hand and has no RepoDigests at all. The id is what create
// uses, so what the agent checked is what runs.
func imageID(images []runtime.Image, ref string) (string, bool) {
	_, digest, ok := strings.Cut(ref, "@")
	if !ok {
		return "", false
	}
	for _, img := range images {
		for _, rd := range img.RepoDigests {
			if rd == ref {
				return img.ID, true
			}
		}
		if img.ID == digest {
			return img.ID, true
		}
	}
	return "", false
}

func (a *Agent) allowedImage(ref string) bool {
	a.imu.RLock()
	defer a.imu.RUnlock()
	for _, r := range a.allowed {
		if r == ref {
			return true
		}
	}
	return false
}

// SetAllowedImages replaces the image whitelist. Every entry must be pinned
// by digest; on a bad entry nothing changes. Commands already accepted are
// not affected (an upgrade in flight finishes), and a container already
// running from an image that left the list keeps running.
func (a *Agent) SetAllowedImages(refs []string) error {
	for i, ref := range refs {
		if !validAllowedImages([]string{ref}) {
			return fmt.Errorf("agent: allowed image %d is not pinned by digest (@sha256:)", i)
		}
	}
	a.imu.Lock()
	a.allowed = append([]string(nil), refs...)
	a.imu.Unlock()
	return nil
}

func (a *Agent) allowedList() []string {
	a.imu.RLock()
	defer a.imu.RUnlock()
	return append([]string(nil), a.allowed...)
}

// ── provision ──────────────────────────────────────────────────────────────

// Provision creates and starts one instance (DESIGN.md §5). Starting happens
// in the background; the reply says provisioning, and Status or the heartbeat
// say when it is up.
func (a *Agent) Provision(ctx context.Context, req agentv1.ProvisionRequest) (agentv1.ProvisionReply, error) {
	var zero agentv1.ProvisionReply
	if err := a.authorize(ctx, req.Caller); err != nil {
		return zero, err
	}
	if err := req.Validate(); err != nil {
		return zero, invalid(err.Error())
	}
	if err := checkInstance(req.Instance); err != nil {
		return zero, err
	}
	if !productRE.MatchString(req.Product) {
		return zero, invalid("agentv1: product is not a valid id")
	}
	if req.Server != a.cfg.ServerID {
		return zero, fail(errorsv1.CodeInvalidArgument, ReasonWrongServer, "this command is for another server")
	}

	inst := req.Instance
	lk := a.lock(inst)
	lk.Lock()
	defer lk.Unlock()

	if a.tombstoned(inst) {
		return zero, fail(errorsv1.CodeFailedPrecondition, ReasonInstanceGone, "instance was torn down")
	}

	st, err := a.d.Runtime.Inspect(ctx, containerName(inst))
	switch {
	case err == nil:
		return a.existing(ctx, req, st)
	case !errors.Is(err, runtime.ErrNotFound):
		return zero, a.engineErr("provision", inst, err)
	}

	a.admit.Lock()
	defer a.admit.Unlock()

	localImage, memMB, err := a.admission(ctx, req)
	if err != nil {
		return zero, err
	}

	dir := a.dataDir(inst)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return zero, a.internalErr("provision", inst, err)
	}
	if a.cfg.ChownData {
		if err := a.chown(dir); err != nil {
			return zero, a.internalErr("provision", inst, err)
		}
	}
	env, err := a.buildEnv(req)
	if err != nil {
		return zero, a.internalErr("provision", inst, err)
	}

	id, err := a.d.Runtime.Create(ctx, runtime.Spec{
		Name:         containerName(inst),
		Image:        localImage,
		Env:          env,
		Labels:       a.labels(req),
		User:         a.cfg.User,
		MemoryBytes:  memMB * mib,
		NanoCPUs:     int64(a.cfg.CPUs * 1e9),
		PidsLimit:    a.cfg.PidsLimit,
		Network:      a.networkOf(a.labels(req)),
		DataHostPath: dir,
		DataPath:     dataPath,
		MaxRestarts:  a.cfg.MaxRestarts,
		StopTimeout:  stopGrace,
	})
	if errors.Is(err, runtime.ErrConflict) {
		// Another provision for this instance won the name. Docker refusing
		// the duplicate is what makes two containers impossible; what is
		// left is answering as the existing-container case.
		st, ierr := a.d.Runtime.Inspect(ctx, containerName(inst))
		if ierr != nil {
			return zero, a.engineErr("provision", inst, ierr)
		}
		return a.existing(ctx, req, st)
	}
	if err != nil {
		return zero, a.engineErr("provision", inst, err)
	}

	a.log.Info("instance created", "instance", inst, "product", req.Product, "version", req.Version)
	a.bg(func(bctx context.Context) { a.startCreated(bctx, inst, id) })
	return agentv1.ProvisionReply{Instance: inst, Observed: agentv1.ObservedProvisioning}, nil
}

// startCreated starts a container just made. It takes the instance lock, so
// a teardown that arrived in between wins, and it checks the tombstone for
// the same reason.
func (a *Agent) startCreated(ctx context.Context, inst, id string) {
	lk := a.lock(inst)
	lk.Lock()
	defer lk.Unlock()
	if a.tombstoned(inst) {
		return
	}
	if err := a.d.Runtime.Start(ctx, id); err != nil {
		// Not fatal: the container exists, and Tick starts an exited or
		// created one it finds.
		a.log.Warn("start failed", "instance", inst, "err", err)
	}
}

// existing answers a provision for an instance whose container is there.
func (a *Agent) existing(ctx context.Context, req agentv1.ProvisionRequest, st runtime.State) (agentv1.ProvisionReply, error) {
	if st.Labels[LabelManaged] != "true" || st.Labels[LabelInstance] != req.Instance || st.Labels[LabelProvisionKey] != req.Key {
		if st.Labels[LabelInstance] != req.Instance {
			a.log.Warn("provision: container with this name belongs to another instance",
				"instance", req.Instance, "container", st.Name, "label", st.Labels[LabelInstance])
		}
		return agentv1.ProvisionReply{}, fail(errorsv1.CodeAlreadyExists, ReasonOtherKey,
			"instance already exists for another request")
	}
	cur := a.statusOf(ctx, req.Instance, st, false, true)
	return agentv1.ProvisionReply{Instance: req.Instance, Observed: cur.Observed, Duplicate: true}, nil
}

// admission runs the preconditions of DESIGN.md §5 in their stated order and
// returns the local image id and the memory limit to create with.
func (a *Agent) admission(ctx context.Context, req agentv1.ProvisionRequest) (string, int64, error) {
	if req.Egress.Mark() != "" && a.cfg.RestrictedNetwork == "" {
		return "", 0, fail(errorsv1.CodeFailedPrecondition, ReasonNoRestrictedNetwork, "this server has no restricted network")
	}
	if a.cfg.Draining {
		return "", 0, fail(errorsv1.CodeFailedPrecondition, ReasonDraining, "server is draining")
	}
	if !a.allowedImage(req.ArtifactRef) {
		return "", 0, fail(errorsv1.CodeFailedPrecondition, ReasonImageNotAllowed, "image is not on the whitelist")
	}
	images, err := a.d.Runtime.Images(ctx)
	if err != nil {
		return "", 0, a.engineErr("provision", req.Instance, err)
	}
	localImage, ok := imageID(images, req.ArtifactRef)
	if !ok {
		return "", 0, fail(errorsv1.CodeFailedPrecondition, ReasonImageNotPresent, "image is not on this server")
	}
	list, err := a.d.Runtime.List(ctx, LabelManaged, "true")
	if err != nil {
		return "", 0, a.engineErr("provision", req.Instance, err)
	}
	used, _ := a.usage(list)
	if used >= a.cfg.Capacity {
		return "", 0, fail(errorsv1.CodeResourceExhausted, ReasonNoCapacity, "server is full")
	}

	memMB := req.MemoryMB
	if memMB <= 0 {
		memMB = a.cfg.DefaultMemoryMB
	}
	if memMB > a.cfg.MaxMemoryMB {
		memMB = a.cfg.MaxMemoryMB
	}
	free, err := a.memoryFreeMB(list)
	if err != nil {
		return "", 0, a.internalErr("provision", req.Instance, err)
	}
	if memMB > free {
		return "", 0, fail(errorsv1.CodeResourceExhausted, ReasonNoMemory, "not enough free memory")
	}
	return localImage, memMB, nil
}

func (a *Agent) chown(dir string) error {
	uidS, gidS, _ := strings.Cut(a.cfg.User, ":")
	uid, err1 := strconv.Atoi(uidS)
	gid, err2 := strconv.Atoi(gidS)
	if err1 != nil || err2 != nil {
		return fmt.Errorf("user %q is not numeric uid:gid", a.cfg.User)
	}
	return os.Chown(dir, uid, gid)
}

func (a *Agent) labels(req agentv1.ProvisionRequest) map[string]string {
	// The title is deliberately not a label: nothing on the server needs it,
	// and a renter-chosen string has no place in engine metadata.
	l := map[string]string{
		LabelManaged:      "true",
		LabelInstance:     req.Instance,
		LabelProvisionKey: req.Key,
		LabelArtifactRef:  req.ArtifactRef,
		LabelOwner:        req.Owner,
		LabelProduct:      req.Product,
		LabelVersion:      req.Version,
		LabelSubscription: req.Subscription,
	}
	if req.PublicURL != "" {
		l[LabelPublicURL] = req.PublicURL
	}
	if mark := req.Egress.Mark(); mark != "" {
		l[LabelEgress] = mark
	}
	return l
}

// reservedEnv are the variables the agent owns. A file cannot set them, so a
// product's identity and its settings can only come from the request.
var reservedEnv = map[string]bool{
	productv1.EnvInstanceID:    true,
	productv1.EnvProduct:       true,
	productv1.EnvVersion:       true,
	productv1.EnvOwner:         true,
	productv1.EnvSubscription:  true,
	productv1.EnvDataDir:       true,
	productv1.EnvHealthAddr:    true,
	productv1.EnvAdminAddr:     true,
	productv1.EnvPublicAddr:    true,
	productv1.EnvPublicURL:     true,
	productv1.EnvSettings:      true,
	productv1.EnvPlatformSlots: true,
	productv1.EnvFree:          true,
	productv1.EnvPlatformKey:   true,
	productv1.EnvOutgoingURL:   true,
	// Identity (LAW-SECCLOSE-01): a file must never plant another
	// instance's signing key or a registry that trusts it.
	"PRODUCT_SIGNING_KEY":         true,
	"PRODUCT_SIGNING_KEY_FILE":    true,
	"SERVICE_IDENTITY_ID":         true,
	"SERVICE_SIGNING_KEY":         true,
	"SERVICE_SIGNING_KEY_FILE":    true,
	"SERVICE_PUBLIC_KEYS":         true,
	"SERVICE_PUBLIC_KEYS_FILE":    true,
	productv1.EnvTelegramProxyURL: true,

	// The job variables: the owner credential of a migrate job comes only
	// from <product>.migrate.env, read only for jobs (job.go), so no file an
	// instance reads can plant them.
	productv1.EnvJob:                true,
	productv1.EnvMigrateDSN:         true,
	productv1.EnvMigrateLockTimeout: true,
}

// fileEnv layers base.env, then <product>.env (DESIGN.md §4). A variable in
// the reserved list is ignored with a warning. The product id has already
// passed productRE, so it cannot name a path.
func (a *Agent) fileEnv(product string) (map[string]string, error) {
	merged := map[string]string{}
	if a.cfg.EnvDir != "" {
		for _, name := range []string{"base.env", product + ".env"} {
			kv, err := envfile.Parse(filepath.Join(a.cfg.EnvDir, name))
			if err != nil {
				return nil, err
			}
			for k, v := range kv {
				if reservedEnv[k] {
					// The key name is safe to log; the value is not.
					a.log.Warn("env file tries to set a reserved variable; ignored", "file", name, "key", k)
					continue
				}
				merged[k] = v
			}
		}
	}
	return merged, nil
}

func sortedEnv(merged map[string]string) []string {
	keys := make([]string, 0, len(merged))
	for k := range merged {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	env := make([]string, 0, len(keys))
	for _, k := range keys {
		env = append(env, k+"="+merged[k])
	}
	return env
}

// buildEnv layers the files, then the product/v1 variables of the request.
func (a *Agent) buildEnv(req agentv1.ProvisionRequest) ([]string, error) {
	merged, err := a.fileEnv(req.Product)
	if err != nil {
		return nil, err
	}
	// The instance's own identity, over any shared seed in the files.
	// IdentityDir set and the file missing or another instance's: refuse
	// (fail closed) rather than start under a shared identity.
	if err := a.mergeIdentity(merged, req.Instance); err != nil {
		return nil, err
	}
	merged[productv1.EnvInstanceID] = req.Instance
	merged[productv1.EnvProduct] = req.Product
	merged[productv1.EnvVersion] = req.Version
	merged[productv1.EnvOwner] = req.Owner
	merged[productv1.EnvSubscription] = req.Subscription
	merged[productv1.EnvDataDir] = dataPath
	merged[productv1.EnvHealthAddr] = ":" + healthPort
	merged[productv1.EnvAdminAddr] = ":" + adminPort
	merged[productv1.EnvPublicAddr] = ":" + publicPort
	if req.PublicURL != "" {
		merged[productv1.EnvPublicURL] = req.PublicURL
	}
	merged[productv1.EnvPlatformSlots] = strconv.Itoa(req.PlatformSlots)
	if req.Free {
		merged[productv1.EnvFree] = "1"
	}
	if len(req.Settings) > 0 {
		merged[productv1.EnvSettings] = string(req.Settings)
	}
	if a.cfg.PlatformKey != "" {
		merged[productv1.EnvPlatformKey] = a.cfg.PlatformKey
	}
	setEgressEnv(merged, req.Egress)
	return sortedEnv(merged), nil
}

// ── teardown ───────────────────────────────────────────────────────────────

type tombstone struct {
	// Instance is the real id: the file is named by LocalName, which cannot
	// be turned back into it.
	Instance string    `json:"instance"`
	Key      string    `json:"key"`
	At       time.Time `json:"at"`
}

// writeTombstone records that the instance is gone, atomically. The first
// tombstone wins: a repeated teardown must not rewrite the key it answered.
func (a *Agent) writeTombstone(instance, key string) error {
	path := a.tombstonePath(instance)
	if _, err := os.Stat(path); err == nil {
		return nil
	}
	body, err := json.Marshal(tombstone{Instance: instance, Key: key, At: a.d.Now().UTC()})
	if err != nil {
		return err
	}
	return writeAtomic(path, body)
}

// writeAtomic writes body to path through a synced temp file and a rename,
// mode 0600.
func writeAtomic(path string, body []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".tmp-")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(body); err != nil {
		tmp.Close()
		return err
	}
	// Synced before the rename: a file that vanishes in a power cut would,
	// for a tombstone, let a late provision bring the instance back.
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// Teardown removes an instance, data included (DESIGN.md §5). The tombstone
// is written before anything else, so from that moment status says gone or
// stopped and provision refuses; the slow part happens in the background.
func (a *Agent) Teardown(ctx context.Context, req agentv1.TeardownRequest) (agentv1.TeardownReply, error) {
	var zero agentv1.TeardownReply
	if err := a.authorize(ctx, req.Caller); err != nil {
		return zero, err
	}
	if err := req.Validate(); err != nil {
		return zero, invalid(err.Error())
	}
	if err := checkInstance(req.Instance); err != nil {
		return zero, err
	}
	inst := req.Instance
	lk := a.lock(inst)
	lk.Lock()
	defer lk.Unlock()

	if err := a.writeTombstone(inst, req.Key); err != nil {
		return zero, a.internalErr("teardown", inst, err)
	}
	own, err := a.ownContainers(ctx, inst)
	if err != nil {
		return zero, a.engineErr("teardown", inst, err)
	}
	if len(own) == 0 {
		a.removeData(inst)
		return agentv1.TeardownReply{Instance: inst, Observed: agentv1.ObservedGone}, nil
	}
	a.startFinish(inst)
	return agentv1.TeardownReply{Instance: inst, Observed: agentv1.ObservedStopped}, nil
}

// startFinish completes a teardown in the background, once at a time per
// instance.
func (a *Agent) startFinish(inst string) {
	a.smu.Lock()
	if a.finishing[inst] {
		a.smu.Unlock()
		return
	}
	a.finishing[inst] = true
	a.smu.Unlock()
	ok := a.bg(func(ctx context.Context) {
		defer a.clearFinishing(inst)
		a.finish(ctx, inst)
	})
	if !ok {
		a.clearFinishing(inst)
	}
}

func (a *Agent) clearFinishing(inst string) {
	a.smu.Lock()
	delete(a.finishing, inst)
	a.smu.Unlock()
}

// finish stops and removes the container and deletes the data. It is
// idempotent, and a failure is only logged: the tombstone is still there, so
// the next Tick tries again.
//
// It deliberately does not take the instance lock. Stop can run for the full
// grace period, and holding the lock would make every Status for the instance
// wait that long. The tombstone is what makes this safe: provision refuses
// the instance, startCreated and restart check it, and finishing is already
// one at a time per instance.
func (a *Agent) finish(ctx context.Context, inst string) {
	// Every container the instance has: its own, and the -prev and -failed
	// an upgrade keeps (UPGRADE.md §2.2).
	own, err := a.ownContainers(ctx, inst)
	if err != nil {
		a.log.Warn("teardown: inspect failed", "instance", inst, "err", err)
		return
	}
	for _, st := range own {
		if err := a.d.Runtime.Stop(ctx, st.ID, stopGrace); err != nil && !errors.Is(err, runtime.ErrNotFound) {
			// Remove forces a running container, so a failed stop is not a
			// reason to leave it.
			a.log.Warn("teardown: stop failed", "instance", inst, "err", err)
		}
		if err := a.d.Runtime.Remove(ctx, st.ID); err != nil && !errors.Is(err, runtime.ErrNotFound) {
			a.log.Warn("teardown: remove failed", "instance", inst, "err", err)
			return
		}
	}
	a.removeData(inst)
	a.forget(inst)
	a.log.Info("instance removed", "instance", inst)
}

func (a *Agent) removeData(inst string) {
	a.removePending(inst)
	a.removeJournal(inst)
	if err := os.RemoveAll(a.dataDir(inst)); err != nil {
		a.log.Warn("teardown: removing data failed", "instance", inst, "err", err)
	}
	a.forget(inst)
}

// forget drops the in-memory supervision state of an instance.
func (a *Agent) forget(inst string) {
	a.smu.Lock()
	delete(a.probes, inst)
	delete(a.restarts, inst)
	a.smu.Unlock()
}

// ── status ─────────────────────────────────────────────────────────────────

// Status answers what one instance is doing (DESIGN.md §7). An instance the
// agent has never heard of is unknown, not an error.
func (a *Agent) Status(ctx context.Context, req agentv1.StatusRequest) (agentv1.StatusReply, error) {
	var zero agentv1.StatusReply
	if err := a.authorize(ctx, req.Caller); err != nil {
		return zero, err
	}
	if err := req.Validate(); err != nil {
		return zero, invalid(err.Error())
	}
	if err := checkInstance(req.Instance); err != nil {
		return zero, err
	}
	inst := req.Instance
	lk := a.lock(inst)
	lk.Lock()
	defer lk.Unlock()

	tomb := a.tombstoned(inst)
	st, found, err := a.managed(ctx, inst)
	if err != nil {
		return zero, a.engineErr("status", inst, err)
	}
	if !found {
		o := agentv1.ObservedUnknown
		if tomb {
			o = agentv1.ObservedGone
		} else if _, ok := a.readPending(inst); ok {
			return a.pendingStatus(inst), nil
		} else if us, ok := a.upgradeOnly(inst); ok {
			return us, nil
		}
		return agentv1.InstanceStatus{Instance: inst, Observed: o, ObservedAt: a.d.Now()}, nil
	}
	return a.statusOf(ctx, inst, st, tomb, true), nil
}

// finalExit reports whether an exited container must not be started again
// (DESIGN.md §6), and the reason to report.
func (a *Agent) finalExit(st runtime.State) (string, bool) {
	switch {
	case st.ExitCode == productv1.ExitConfigInvalid:
		return StatusConfigInvalid, true
	case st.ExitCode == productv1.ExitUnsupported:
		return StatusUnsupported, true
	// Exit 0 is excluded: a clean exit is a product stopped by the host's
	// shutdown, and a count left over from earlier crashes must not turn
	// that into a permanent failure.
	case st.ExitCode != 0 && st.RestartCount >= a.cfg.MaxRestarts:
		return StatusCrashLoop, true
	}
	return "", false
}

// statusOf derives the reported state of a container that exists. live says
// whether a missing health probe may be taken now (a command) or must not be
// (the heartbeat, which uses what Tick just measured).
func (a *Agent) statusOf(ctx context.Context, inst string, st runtime.State, tomb, live bool) agentv1.InstanceStatus {
	out := a.statusCore(ctx, inst, st, tomb, live)
	if tomb {
		return out
	}
	u := a.upgradeStatus(inst)
	if u == nil {
		return out
	}
	out.Upgrade = u
	switch {
	case u.Phase != agentv1.UpgradeDone:
		// An upgrade is on its way: not up, not failed, whatever the
		// container at the instance's name looks like this second.
		out.Observed, out.Reason, out.AdminURL, out.PublicUpstream = agentv1.ObservedProvisioning, "", "", ""
	case u.Outcome == agentv1.UpgradeFailed && out.Observed != agentv1.ObservedRunning:
		out.Observed, out.Reason = agentv1.ObservedFailed, u.Reason
	}
	return out
}

func (a *Agent) statusCore(ctx context.Context, inst string, st runtime.State, tomb, live bool) agentv1.InstanceStatus {
	out := agentv1.InstanceStatus{
		Instance:    inst,
		ArtifactRef: st.Labels[LabelArtifactRef],
		Egress:      st.Labels[LabelEgress],
		ObservedAt:  a.d.Now(),
	}
	if tomb {
		out.Observed = agentv1.ObservedStopped
		return out
	}
	switch st.Status {
	case "created", "restarting":
		out.Observed = agentv1.ObservedProvisioning
	case "running":
		a.running(ctx, inst, st, live, &out)
	case "exited":
		if reason, final := a.finalExit(st); final {
			out.Observed, out.Reason = agentv1.ObservedFailed, reason
		} else {
			// Not final: Tick will start it again, so to the caller it is
			// on its way up.
			out.Observed = agentv1.ObservedProvisioning
		}
	case "dead":
		out.Observed, out.Reason = agentv1.ObservedFailed, StatusDead
	case "paused":
		out.Observed, out.Reason = agentv1.ObservedFailed, StatusPaused
	case "removing":
		out.Observed = agentv1.ObservedStopped
	default:
		out.Observed = agentv1.ObservedProvisioning
	}
	return out
}

func (a *Agent) running(ctx context.Context, inst string, st runtime.State, live bool, out *agentv1.InstanceStatus) {
	adminURL := "http://" + containerName(inst) + ":" + adminPort
	if !a.cfg.HealthProbe || a.healthy(ctx, inst, live) {
		out.Observed, out.AdminURL = agentv1.ObservedRunning, adminURL
		out.PublicUpstream = "http://" + containerName(inst) + ":" + publicPort
		return
	}
	if a.d.Now().Sub(st.StartedAt) < a.cfg.StartupGrace {
		out.Observed = agentv1.ObservedProvisioning
		return
	}
	out.Observed, out.Reason = agentv1.ObservedFailed, StatusUnhealthy
}

// probeTTL is how old a cached probe may be and still answer a Status call:
// three ticks, so one missed pass does not make every command probe live,
// while a probe from before an outage is never believed.
func (a *Agent) probeTTL() time.Duration { return 3 * a.cfg.TickEvery }

// healthy returns the instance's health. The cache Tick fills is used when
// fresh; otherwise, if live, one probe is taken now.
func (a *Agent) healthy(ctx context.Context, inst string, live bool) bool {
	a.smu.Lock()
	p, ok := a.probes[inst]
	a.smu.Unlock()
	if ok && a.d.Now().Sub(p.at) < a.probeTTL() {
		return p.ok
	}
	if !live {
		return false
	}
	return a.probe(ctx, inst)
}

// probe asks the product's /healthz and caches the answer.
func (a *Agent) probe(ctx context.Context, inst string) bool {
	pctx, cancel := context.WithTimeout(ctx, a.cfg.ProbeTimeout)
	defer cancel()
	url := "http://" + containerName(inst) + ":" + healthPort + productv1.HealthPath
	status, err := a.d.Prober.Probe(pctx, url)
	ok := err == nil && status == 200
	a.smu.Lock()
	a.probes[inst] = probeResult{ok: ok, at: a.d.Now()}
	a.smu.Unlock()
	return ok
}
