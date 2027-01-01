package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	agentv1 "github.com/mrjvadi/platform-contracts/agent/v1"
	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
	productv1 "github.com/mrjvadi/platform-contracts/product/v1"

	"github.com/mrjvadi/agentmanager/internal/runtime"
)

// The upgrade of a running instance to another image (UPGRADE.md §2).
//
// The shape, in one paragraph: stop the old container (a bot token cannot be
// polled twice), move it aside as <name>-prev, make the new container under
// the instance's own name from the same data directory, watch it until it has
// answered /healthz for a stretch, then delete -prev; or, if it does not,
// stop it, keep it as <name>-failed for its logs, and bring the old one back.
// Every step is written to a journal first and recovery reads the engine, not
// the journal, to learn where a crash left things, so after any crash there
// is one running container, never two and never (barring "failed") none.

const (
	suffixPrev   = "-prev"
	suffixFailed = "-failed"
)

func prevName(inst string) string   { return LocalName(inst) + suffixPrev }
func failedName(inst string) string { return LocalName(inst) + suffixFailed }

// roleOf says whether a managed container is one an upgrade keeps beside an
// instance ("previous" or "failed") rather than the instance itself (""). The
// role is its name: an engine cannot change a label after creation, and a
// rename is exactly what an upgrade does.
func roleOf(st runtime.State) string {
	inst := instanceOf(st)
	if inst == "" {
		return ""
	}
	switch st.Name {
	case prevName(inst):
		return "previous"
	case failedName(inst):
		return "failed"
	}
	return ""
}

// withoutSettings returns env without PRODUCT_SETTINGS and without the
// instance's identity secrets: the finished journal is a report that
// outlives the work, and neither the renter's settings nor the signing
// key or NATS seed belongs in it. (SERVICE_PUBLIC_KEYS is public and the
// inbox prefix names no secret; both may stay.)
func withoutSettings(env []string) []string {
	drop := map[string]bool{
		productv1.EnvSettings: true,
		"PRODUCT_SIGNING_KEY": true,
		"NATS_NKEY_SEED":      true,
	}
	out := make([]string, 0, len(env))
	for _, kv := range env {
		k, _, _ := strings.Cut(kv, "=")
		if !drop[k] {
			out = append(out, kv)
		}
	}
	return out
}

// sameSettings reports whether a request's settings (empty: "keep") equal the
// running container's, ignoring insignificant whitespace.
func sameSettings(req json.RawMessage, running string) bool {
	if len(req) == 0 {
		return true
	}
	var a, b bytes.Buffer
	if json.Compact(&a, req) != nil || json.Compact(&b, []byte(running)) != nil {
		return false
	}
	return bytes.Equal(a.Bytes(), b.Bytes())
}

func envMap(env []string) map[string]string {
	m := make(map[string]string, len(env))
	for _, kv := range env {
		k, v, _ := strings.Cut(kv, "=")
		m[k] = v
	}
	return m
}

// errGone ends an upgrade because a teardown won.
var errGone = errors.New("agent: instance was torn down")

func unavailable(err error) bool { return errors.Is(err, runtime.ErrUnavailable) }

// interrupted reports whether err means "stop here, change nothing in the
// journal": the engine could not be reached, or the agent itself is being
// closed (a cancelled context fails an engine call with its own error). The
// next Tick, or the next agent, resumes from the engine's state. Neither says
// anything about the container, so neither may send an upgrade down the
// rollback path.
func interrupted(ctx context.Context, err error) bool {
	return unavailable(err) || ctx.Err() != nil || errors.Is(err, context.Canceled)
}

// ── accept ─────────────────────────────────────────────────────────────────

// Upgrade accepts a move of one instance to another image (UPGRADE.md §2.4).
// Everything that can be refused is refused before anything changes; once it
// is accepted the journal holds the intent and the work runs in the
// background. The reply says phase=stopping, never the result.
func (a *Agent) Upgrade(ctx context.Context, req agentv1.UpgradeRequest) (agentv1.UpgradeReply, error) {
	var zero agentv1.UpgradeReply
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

	if a.tombstoned(inst) {
		return zero, fail(errorsv1.CodeFailedPrecondition, ReasonInstanceGone, "instance was torn down")
	}
	if j, ok := a.readJournal(inst); ok {
		if j.Key == req.Key {
			return agentv1.UpgradeReply{Instance: inst, Phase: j.Phase, Outcome: j.Outcome, Duplicate: true}, nil
		}
		if j.open() {
			return zero, fail(errorsv1.CodeFailedPrecondition, ReasonUpgradeInProgress, "another upgrade of this instance is running")
		}
	}
	if a.isReconfiguring(inst) {
		return zero, fail(errorsv1.CodeFailedPrecondition, ReasonReconfiguring, "a reconfigure is running")
	}
	if _, ok := a.readPending(inst); ok {
		return zero, fail(errorsv1.CodeFailedPrecondition, ReasonReconfiguring, "a reconfigure is unfinished")
	}

	st, found, err := a.managed(ctx, inst)
	if err != nil {
		return zero, a.engineErr("upgrade", inst, err)
	}
	if !found {
		return zero, fail(errorsv1.CodeFailedPrecondition, ReasonNotFound, "instance not found")
	}
	if st.Labels[LabelArtifactRef] == req.ArtifactRef && sameSettings(req.Settings, envMap(st.Env)[productv1.EnvSettings]) {
		// Idempotency per (instance, target image, settings): a new key for an
		// image that already runs, with the settings it already has, restarts
		// nothing.
		return agentv1.UpgradeReply{Instance: inst, Phase: agentv1.UpgradeDone, Outcome: agentv1.UpgradeSucceeded, AlreadyCurrent: true}, nil
	}
	product := st.Labels[LabelProduct]
	if !productRE.MatchString(product) {
		return zero, a.internalErr("upgrade", inst, errors.New("container has no valid product label"))
	}

	if !a.allowedImage(req.ArtifactRef) {
		return zero, fail(errorsv1.CodeFailedPrecondition, ReasonImageNotAllowed, "image is not on the whitelist")
	}
	images, err := a.d.Runtime.Images(ctx)
	if err != nil {
		return zero, a.engineErr("upgrade", inst, err)
	}
	localImage, ok := imageID(images, req.ArtifactRef)
	if !ok {
		return zero, fail(errorsv1.CodeFailedPrecondition, ReasonImageNotPresent, "image is not on this server")
	}

	memMB := (st.MemoryBytes + mib - 1) / mib
	if memMB <= 0 {
		memMB = a.cfg.DefaultMemoryMB
	}
	if want := req.MemoryMB; want > 0 {
		if want > a.cfg.MaxMemoryMB {
			want = a.cfg.MaxMemoryMB
		}
		// Stop-first: the current container's memory is free by the time the
		// new one exists, so only a raise needs room, and only the difference.
		if want > memMB {
			a.admit.Lock()
			list, lerr := a.d.Runtime.List(ctx, LabelManaged, "true")
			var free int64
			if lerr == nil {
				free, lerr = a.memoryFreeMB(list)
			}
			a.admit.Unlock()
			if lerr != nil {
				return zero, a.engineErr("upgrade", inst, lerr)
			}
			if want > free+memMB {
				return zero, fail(errorsv1.CodeResourceExhausted, ReasonNoMemory, "not enough free memory")
			}
		}
		memMB = want
	}

	env, err := a.upgradeEnv(inst, product, req.Version, st, req.Settings)
	if err != nil {
		return zero, a.internalErr("upgrade", inst, err)
	}
	labels := make(map[string]string, len(st.Labels)+4)
	for k, v := range st.Labels {
		labels[k] = v
	}
	labels[LabelArtifactRef] = req.ArtifactRef
	labels[LabelVersion] = req.Version
	labels[LabelUpgradeKey] = req.Key
	labels[LabelPrevArtifactRef] = st.Labels[LabelArtifactRef]

	monitor := req.MonitorSeconds
	if monitor == 0 {
		monitor = int(a.cfg.UpgradeMonitor / time.Second)
	}
	now := a.d.Now().UTC()
	j := upgradeJournal{
		UpgradeStatus: agentv1.UpgradeStatus{
			Key: req.Key, Target: req.ArtifactRef, Version: req.Version, Previous: st.Labels[LabelArtifactRef],
			Phase: agentv1.UpgradeStopping, StartedAt: now, At: now,
		},
		Instance:         inst,
		PrevLocalImage:   st.Image,
		TargetLocalImage: localImage,
		PrevWasHealthy:   st.Status == "running" && (!a.cfg.HealthProbe || a.probe(ctx, inst)),
		MonitorSeconds:   monitor,
		Spec: runtime.Spec{
			Name:         containerName(inst),
			Image:        localImage,
			Env:          env,
			Labels:       labels,
			User:         a.cfg.User,
			MemoryBytes:  memMB * mib,
			NanoCPUs:     int64(a.cfg.CPUs * 1e9),
			PidsLimit:    a.cfg.PidsLimit,
			Network:      a.networkOf(labels),
			DataHostPath: a.dataDir(inst),
			DataPath:     dataPath,
			MaxRestarts:  a.cfg.MaxRestarts,
			StopTimeout:  stopGrace,
		},
	}
	// The intent is on disk before anything is touched.
	if err := a.writeJournal(&j); err != nil {
		return zero, a.internalErr("upgrade", inst, err)
	}
	if !a.startUpgrade(inst, false) {
		return zero, fail(errorsv1.CodeUnavailable, "", "agent is shutting down")
	}
	a.log.Info("upgrade accepted", "instance", inst, "key", req.Key, "target", req.ArtifactRef, "version", req.Version)
	return agentv1.UpgradeReply{Instance: inst, Phase: agentv1.UpgradeStopping}, nil
}

// upgradeEnv builds the new container's environment (UPGRADE.md §2.4 step 8):
// the server's env files read again now, since the new version may need a
// variable the old one did not, over which come the instance's own reserved
// variables, copied from the container that runs and not from the request
// (there are none: an upgrade is not a provision), and the new version.
//
// settings, when not empty, replaces PRODUCT_SETTINGS (a change of the renter's
// own configuration, such as the bot token). The old container is untouched, so
// a rollback returns to the old settings with no extra step.
func (a *Agent) upgradeEnv(inst, product, version string, cur runtime.State, settings json.RawMessage) ([]string, error) {
	merged, err := a.fileEnv(product)
	if err != nil {
		return nil, err
	}
	old := envMap(cur.Env)
	for _, k := range []string{
		productv1.EnvOwner, productv1.EnvSubscription, productv1.EnvSettings,
		productv1.EnvPublicURL, productv1.EnvPlatformSlots, productv1.EnvFree,
		productv1.EnvOutgoingURL, productv1.EnvTelegramProxyURL,
	} {
		if v, ok := old[k]; ok {
			merged[k] = v
		}
	}
	if len(settings) > 0 {
		merged[productv1.EnvSettings] = string(settings)
	}
	merged[productv1.EnvInstanceID] = inst
	merged[productv1.EnvProduct] = product
	merged[productv1.EnvVersion] = version
	merged[productv1.EnvDataDir] = dataPath
	merged[productv1.EnvHealthAddr] = ":" + healthPort
	merged[productv1.EnvAdminAddr] = ":" + adminPort
	merged[productv1.EnvPublicAddr] = ":" + publicPort
	if a.cfg.PlatformKey != "" {
		merged[productv1.EnvPlatformKey] = a.cfg.PlatformKey
	}
	// The instance's own identity, read now and over any shared seed in
	// the files or the old container. IdentityDir set and the file
	// missing or another instance's: refuse the upgrade (fail closed)
	// before anything is touched.
	if err := a.mergeIdentity(merged, inst); err != nil {
		return nil, err
	}
	return sortedEnv(merged), nil
}

// ── the background run ─────────────────────────────────────────────────────

// startUpgrade runs the journal's upgrade in the background, one goroutine
// per instance. resumed says the run is a recovery after a restart, in which
// a new container found stopped is started again instead of being judged
// failed (a host reboot stops everything; UPGRADE.md §2.6 C13).
func (a *Agent) startUpgrade(inst string, resumed bool) bool {
	a.smu.Lock()
	if a.upgrading[inst] {
		a.smu.Unlock()
		return true
	}
	a.upgrading[inst] = true
	a.smu.Unlock()
	clear := func() {
		a.smu.Lock()
		delete(a.upgrading, inst)
		a.smu.Unlock()
	}
	ok := a.bg(func(ctx context.Context) {
		defer clear()
		a.driveUpgrade(ctx, inst, resumed)
	})
	if !ok {
		clear()
	}
	return ok
}

func (a *Agent) driveUpgrade(ctx context.Context, inst string, resumed bool) {
	err := a.runUpgrade(ctx, inst, resumed)
	switch {
	case err == nil, ctx.Err() != nil:
	case errors.Is(err, errGone):
		// A teardown won: the journal goes with the instance.
		a.removeJournal(inst)
		a.startFinish(inst)
	default:
		// The journal is untouched; the next Tick resumes from the engine's
		// state. Not an error to shout about when the engine is just down.
		if interrupted(ctx, err) {
			a.log.Warn("upgrade paused: engine unavailable", "instance", inst)
		} else {
			a.log.Error("upgrade paused", "instance", inst, "err", err)
		}
	}
}

// run carries what one pass over the phases needs.
type upgradeRun struct {
	resumed bool
}

func (a *Agent) runUpgrade(ctx context.Context, inst string, resumed bool) error {
	run := &upgradeRun{resumed: resumed}
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		if a.tombstoned(inst) {
			return errGone
		}
		j, ok := a.readJournal(inst)
		if !ok || !j.open() {
			return nil
		}
		var err error
		switch j.Phase {
		case agentv1.UpgradeStopping, agentv1.UpgradeStarting:
			err = a.upForward(ctx, &j, run)
		case agentv1.UpgradeVerifying:
			err = a.upVerify(ctx, &j, run)
		case agentv1.UpgradeCommitting:
			err = a.upCommit(ctx, &j, run)
		case agentv1.UpgradeRollingBack:
			err = a.upRollback(ctx, &j)
		default:
			// A phase this agent does not know (a journal from a newer
			// one): the safe direction is back.
			err = a.setRollback(ctx, &j, agentv1.UpgradeReasonStartFailed)
		}
		if err != nil {
			return err
		}
	}
}

// locked runs f under the instance lock, refusing when a teardown has won.
func (a *Agent) locked(inst string, f func() error) error {
	lk := a.lock(inst)
	lk.Lock()
	defer lk.Unlock()
	if a.tombstoned(inst) {
		return errGone
	}
	return f()
}

// finishUpgrade ends the upgrade: the journal becomes the report.
func (a *Agent) finishUpgrade(inst string, j *upgradeJournal, outcome agentv1.UpgradeOutcome, reason string) error {
	return a.locked(inst, func() error {
		j.Phase, j.Outcome, j.Reason = agentv1.UpgradeDone, outcome, reason
		// The report outlives the work. The environment the new container
		// was made with may carry a secret that a rolled-back change never
		// used (a rejected bot token), so it does not stay on disk.
		j.Spec.Env = withoutSettings(j.Spec.Env)
		if outcome == agentv1.UpgradeSucceeded {
			j.Reason = ""
		}
		if err := a.writeJournal(j); err != nil {
			return err
		}
		a.mu(func() { delete(a.restarts, inst) })
		a.log.Info("upgrade ended", "instance", inst, "key", j.Key, "outcome", string(outcome), "reason", reason)
		return nil
	})
}

func (a *Agent) setPhase(inst string, j *upgradeJournal, phase agentv1.UpgradePhase, reason string, mutate func()) error {
	return a.locked(inst, func() error {
		j.Phase = phase
		if reason != "" {
			j.Reason = reason
		}
		if mutate != nil {
			mutate()
		}
		return a.writeJournal(j)
	})
}

func (a *Agent) setRollback(ctx context.Context, j *upgradeJournal, reason string) error {
	a.log.Warn("upgrade failed; rolling back", "instance", j.Instance, "key", j.Key, "reason", reason)
	return a.setPhase(j.Instance, j, agentv1.UpgradeRollingBack, reason, nil)
}

// observe reads the three containers an upgrade can leave an instance with.
type observed struct {
	cur, prev          runtime.State
	curOK, prevOK      bool
	curIsNew, curIsOld bool
}

func (a *Agent) observe(ctx context.Context, j *upgradeJournal) (observed, error) {
	var o observed
	var err error
	if o.cur, o.curOK, err = a.inspectNamed(ctx, j.Instance, containerName(j.Instance)); err != nil {
		return o, err
	}
	if o.prev, o.prevOK, err = a.inspectNamed(ctx, j.Instance, prevName(j.Instance)); err != nil {
		return o, err
	}
	o.curIsNew = o.curOK && o.cur.Labels[LabelUpgradeKey] == j.Key
	o.curIsOld = o.curOK && !o.curIsNew
	return o, nil
}

func active(st runtime.State) bool {
	return st.Status == "running" || st.Status == "restarting"
}

// stopContainer stops one container without the instance lock (it can take
// the whole grace period) and says whether it is stopped afterwards.
func (a *Agent) stopContainer(ctx context.Context, id string) error {
	err := a.d.Runtime.Stop(ctx, id, stopGrace)
	if err != nil && !errors.Is(err, runtime.ErrNotFound) {
		return err
	}
	return nil
}

// ── forward: stop, move aside, create, start ───────────────────────────────

func (a *Agent) upForward(ctx context.Context, j *upgradeJournal, run *upgradeRun) error {
	inst := j.Instance
	o, err := a.observe(ctx, j)
	if err != nil {
		return err
	}
	if !o.curIsNew && !o.curOK && !o.prevOK {
		// Neither the old container nor the new one exists: removed behind
		// the agent's back.
		return a.finishUpgrade(inst, j, agentv1.UpgradeFailed, agentv1.UpgradeReasonPreviousLost)
	}

	if o.curIsOld {
		// The old container still has the instance's name: stop it, then
		// move it aside. (C1–C3.)
		if active(o.cur) {
			images, err := a.d.Runtime.Images(ctx)
			if err != nil {
				return err
			}
			if !hasImageID(images, j.TargetLocalImage) {
				// The target left the machine after acceptance. The old
				// container has not been touched: nothing to undo.
				return a.finishUpgrade(inst, j, agentv1.UpgradeRolledBack, agentv1.UpgradeReasonImageNotPresent)
			}
			if err := a.stopContainer(ctx, o.cur.ID); err != nil {
				if interrupted(ctx, err) {
					return err
				}
				a.log.Warn("upgrade: stop failed; nothing changed", "instance", inst, "err", err)
				return a.finishUpgrade(inst, j, agentv1.UpgradeRolledBack, agentv1.UpgradeReasonStopFailed)
			}
			st, found, err := a.inspectNamed(ctx, inst, containerName(inst))
			if err != nil {
				return err
			}
			if found && active(st) {
				return a.finishUpgrade(inst, j, agentv1.UpgradeRolledBack, agentv1.UpgradeReasonStopFailed)
			}
		}
		return a.locked(inst, func() error {
			if j.Phase != agentv1.UpgradeStarting {
				j.Phase = agentv1.UpgradeStarting
				if err := a.writeJournal(j); err != nil {
					return err
				}
			}
			// One -prev and one -failed per instance: the leftovers of an
			// earlier upgrade go before this one's are made.
			if err := a.dropOwn(ctx, inst, failedName(inst)); err != nil {
				return err
			}
			if o.prevOK {
				if err := a.dropOwn(ctx, inst, prevName(inst)); err != nil {
					return err
				}
			}
			if err := a.d.Runtime.Rename(ctx, o.cur.ID, prevName(inst)); err != nil {
				if interrupted(ctx, err) {
					return err
				}
				// The old container is stopped at the instance's own name;
				// rolling back is starting it again.
				a.log.Warn("upgrade: rename failed", "instance", inst, "err", err)
				j.Phase, j.Reason = agentv1.UpgradeRollingBack, agentv1.UpgradeReasonStartFailed
				return a.writeJournal(j)
			}
			return nil
		})
	}

	// The old container is aside (or the new one is already made). C4–C6.
	return a.locked(inst, func() error {
		if j.Phase != agentv1.UpgradeStarting {
			j.Phase = agentv1.UpgradeStarting
			if err := a.writeJournal(j); err != nil {
				return err
			}
		}
		cur := o.cur
		if !o.curIsNew {
			id, err := a.d.Runtime.Create(ctx, j.Spec)
			if errors.Is(err, runtime.ErrConflict) {
				// Somebody holds the name. If it is our container (a crash
				// between create and the next write) carry on; if not, it
				// is not ours to remove.
				st, ok, ierr := a.inspectNamed(ctx, inst, containerName(inst))
				if ierr != nil {
					return ierr
				}
				if ok && st.Labels[LabelUpgradeKey] == j.Key {
					cur, err = st, nil
				}
			}
			if err != nil {
				if interrupted(ctx, err) {
					return err
				}
				a.log.Warn("upgrade: create failed", "instance", inst, "err", err)
				j.Phase, j.Reason = agentv1.UpgradeRollingBack, agentv1.UpgradeReasonStartFailed
				return a.writeJournal(j)
			}
			if cur.ID == "" {
				cur.ID = id
			}
		}
		// The new container starts only when nothing else of this instance
		// is running (never two on one token).
		if o.prevOK && active(o.prev) {
			if err := a.stopContainer(ctx, o.prev.ID); err != nil {
				return err
			}
		}
		now := a.d.Now().UTC()
		if cur.Status == "created" || (cur.Status == "exited" && !a.finalCode(cur)) || cur.Status == "" {
			if err := a.d.Runtime.Start(ctx, cur.ID); err != nil {
				if interrupted(ctx, err) {
					return err
				}
				a.log.Warn("upgrade: start failed", "instance", inst, "err", err)
				j.Phase, j.Reason = agentv1.UpgradeRollingBack, agentv1.UpgradeReasonStartFailed
				return a.writeJournal(j)
			}
			now = a.d.Now().UTC()
		}
		run.resumed = false
		j.Phase = agentv1.UpgradeVerifying
		j.VerifyFrom = now
		j.Deadline = now.Add(time.Duration(j.MonitorSeconds) * time.Second)
		return a.writeJournal(j)
	})
}

func hasImageID(images []runtime.Image, id string) bool {
	for _, img := range images {
		if img.ID == id {
			return true
		}
	}
	return false
}

// finalCode reports whether an exited container left with a code that means
// "starting me again is pointless" (DESIGN.md §6).
func (a *Agent) finalCode(st runtime.State) bool {
	return st.ExitCode == productv1.ExitConfigInvalid || st.ExitCode == productv1.ExitUnsupported
}

// dropOwn removes one of the instance's own leftover containers by name.
func (a *Agent) dropOwn(ctx context.Context, inst, name string) error {
	st, ok, err := a.inspectNamed(ctx, inst, name)
	if err != nil || !ok {
		return err
	}
	if err := a.d.Runtime.Remove(ctx, st.ID); err != nil && !errors.Is(err, runtime.ErrNotFound) {
		return err
	}
	return nil
}

// ── verify: the health gate ────────────────────────────────────────────────

func (a *Agent) upVerify(ctx context.Context, j *upgradeJournal, run *upgradeRun) error {
	inst := j.Instance
	o, err := a.observe(ctx, j)
	if err != nil {
		return err
	}
	if !o.curIsNew {
		// The new container is gone or replaced. If the old one is still
		// aside, go back; if nothing is, the rollback says so.
		return a.setRollback(ctx, j, agentv1.UpgradeReasonCrashLoop)
	}
	if o.cur.Status != "running" && run.resumed {
		// Found stopped after a restart of the agent or the host: start it
		// and give it a window (C5, C13) — unless it left for a reason that
		// will not change.
		if !a.finalCode(o.cur) && o.cur.Status != "restarting" {
			err := a.locked(inst, func() error {
				if o.prevOK && active(o.prev) {
					if err := a.stopContainer(ctx, o.prev.ID); err != nil {
						return err
					}
				}
				return a.d.Runtime.Start(ctx, o.cur.ID)
			})
			if err != nil {
				if interrupted(ctx, err) || errors.Is(err, errGone) {
					return err
				}
				return a.setRollback(ctx, j, agentv1.UpgradeReasonStartFailed)
			}
			if o.cur, err = a.d.Runtime.Inspect(ctx, containerName(inst)); err != nil {
				return err
			}
		}
	}
	run.resumed = false
	now := a.d.Now()
	if !now.Before(j.Deadline) {
		// A window that ran out while the agent was away: a fresh one, once.
		if err := a.setPhase(inst, j, agentv1.UpgradeVerifying, "", func() {
			j.VerifyFrom = now.UTC()
			j.Deadline = now.UTC().Add(time.Duration(j.MonitorSeconds) * time.Second)
		}); err != nil {
			return err
		}
	}
	ok, reason, err := a.gate(ctx, j, o.cur)
	if err != nil {
		return err
	}
	if !ok {
		return a.setRollback(ctx, j, reason)
	}
	return a.setPhase(inst, j, agentv1.UpgradeCommitting, "", nil)
}

// gate watches the new container until it has been healthy long enough or
// has failed (UPGRADE.md §3). Success is UpgradeStable of consecutive 200s,
// counted from the first, with the same container id, running, with no
// restart and no OOM kill since the gate began. A container that exits fails
// the gate at once, without waiting for the window. It reports a reason from
// the contract's vocabulary; err means the gate could not be judged (engine
// down, agent closing) and nothing was decided.
func (a *Agent) gate(ctx context.Context, j *upgradeJournal, start runtime.State) (ok bool, reason string, err error) {
	inst := j.Instance
	var firstOK time.Time
	sawOK := false
	for {
		st, err := a.d.Runtime.Inspect(ctx, containerName(inst))
		switch {
		case errors.Is(err, runtime.ErrNotFound):
			return false, agentv1.UpgradeReasonCrashLoop, nil
		case err != nil:
			return false, "", err
		}
		if st.ID != start.ID || st.Labels[LabelUpgradeKey] != j.Key {
			return false, agentv1.UpgradeReasonCrashLoop, nil
		}
		if st.Status != "running" || st.RestartCount != start.RestartCount || st.OOMKilled {
			// It exited, or the engine restarted it (on-failure restarts any
			// non-zero exit, 78 and 69 too). The exit code the engine keeps is
			// the last run's, so the reason survives the restart.
			return false, failReason(st), nil
		}
		healthy := true
		if a.cfg.HealthProbe {
			healthy = a.probe(ctx, inst)
		}
		now := a.d.Now()
		if healthy {
			sawOK = true
			if firstOK.IsZero() {
				firstOK = now
			}
			if now.Sub(firstOK) >= a.cfg.UpgradeStable {
				return true, "", nil
			}
		} else {
			firstOK = time.Time{}
		}
		if !now.Before(j.Deadline) {
			if sawOK {
				return false, agentv1.UpgradeReasonUnstable, nil
			}
			return false, agentv1.UpgradeReasonUnhealthy, nil
		}
		if err := a.sleep(ctx, a.cfg.UpgradeProbeEvery); err != nil {
			return false, "", err
		}
	}
}

// failReason names why a container that left (or was restarted) fails the
// gate: the two exit codes with a meaning of their own, else a crash loop.
func failReason(st runtime.State) string {
	switch st.ExitCode {
	case productv1.ExitConfigInvalid:
		return agentv1.UpgradeReasonConfigInvalid
	case productv1.ExitUnsupported:
		return agentv1.UpgradeReasonUnsupported
	}
	return agentv1.UpgradeReasonCrashLoop
}

func (a *Agent) sleep(ctx context.Context, d time.Duration) error {
	if a.d.Sleep != nil {
		return a.d.Sleep(ctx, d)
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// ── commit ─────────────────────────────────────────────────────────────────

func (a *Agent) upCommit(ctx context.Context, j *upgradeJournal, run *upgradeRun) error {
	inst := j.Instance
	o, err := a.observe(ctx, j)
	if err != nil {
		return err
	}
	if !o.curIsNew {
		return a.setRollback(ctx, j, agentv1.UpgradeReasonCrashLoop)
	}
	if o.cur.Status != "running" {
		// It stopped between the gate and the commit: judge it again.
		return a.setPhase(inst, j, agentv1.UpgradeVerifying, "", nil)
	}
	if o.prevOK {
		err := a.locked(inst, func() error { return a.d.Runtime.Remove(ctx, o.prev.ID) })
		switch {
		case err == nil, errors.Is(err, runtime.ErrNotFound):
		case errors.Is(err, errGone), interrupted(ctx, err):
			return err
		default:
			// Only logged: -prev is stopped and counted nowhere, and the
			// next Tick removes it (upgradePass).
			a.log.Warn("upgrade: removing the previous container failed", "instance", inst, "err", err)
		}
	}
	return a.finishUpgrade(inst, j, agentv1.UpgradeSucceeded, "")
}

// ── rollback ───────────────────────────────────────────────────────────────

func (a *Agent) upRollback(ctx context.Context, j *upgradeJournal) error {
	inst := j.Instance
	o, err := a.observe(ctx, j)
	if err != nil {
		return err
	}

	// 1. The new container is stopped and put aside first: until it is
	// confirmed stopped, the old one does not start (C9).
	if o.curIsNew {
		if active(o.cur) || o.cur.Status == "created" {
			if err := a.stopContainer(ctx, o.cur.ID); err != nil {
				return err
			}
			st, err := a.d.Runtime.Inspect(ctx, containerName(inst))
			if err != nil && !errors.Is(err, runtime.ErrNotFound) {
				return err
			}
			if err == nil && active(st) {
				return errors.New("agent: the failed container did not stop")
			}
		}
		err := a.locked(inst, func() error {
			if err := a.dropOwn(ctx, inst, failedName(inst)); err != nil {
				return err
			}
			err := a.d.Runtime.Rename(ctx, o.cur.ID, failedName(inst))
			if err != nil && !interrupted(ctx, err) {
				// The name is wanted back more than the logs are.
				a.log.Warn("upgrade: keeping the failed container's logs failed", "instance", inst, "err", err)
				err = a.d.Runtime.Remove(ctx, o.cur.ID)
			}
			return err
		})
		if err != nil {
			return err
		}
		if o, err = a.observe(ctx, j); err != nil {
			return err
		}
	}

	// 2. The old container comes back under the instance's name (C10, C11).
	switch {
	case o.prevOK && !o.curOK:
		err := a.locked(inst, func() error { return a.d.Runtime.Rename(ctx, o.prev.ID, containerName(inst)) })
		if err != nil {
			return err
		}
	case !o.prevOK && !o.curOK:
		return a.finishUpgrade(inst, j, agentv1.UpgradeFailed, agentv1.UpgradeReasonPreviousLost)
	case o.curIsNew:
		return errors.New("agent: the failed container still holds the instance's name")
	}
	st, ok, err := a.inspectNamed(ctx, inst, containerName(inst))
	if err != nil {
		return err
	}
	if !ok {
		return a.finishUpgrade(inst, j, agentv1.UpgradeFailed, agentv1.UpgradeReasonPreviousLost)
	}
	if !active(st) {
		if err := a.locked(inst, func() error { return a.d.Runtime.Start(ctx, st.ID) }); err != nil {
			return err
		}
	}

	// 3. Healthy again? Only a container that was healthy before the upgrade
	// is held to it: an upgrade of a crash-looping bot is its repair, and
	// its rollback is no worse than what it was.
	if !j.PrevWasHealthy {
		return a.finishUpgrade(inst, j, agentv1.UpgradeRolledBack, j.Reason)
	}
	if a.waitHealthy(ctx, inst, a.cfg.UpgradeRollbackWait) {
		return a.finishUpgrade(inst, j, agentv1.UpgradeRolledBack, j.Reason)
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return a.finishUpgrade(inst, j, agentv1.UpgradeFailed, agentv1.UpgradeReasonRollbackUnhealthy)
}

// waitHealthy reports whether the instance's container answers 200 within d.
func (a *Agent) waitHealthy(ctx context.Context, inst string, d time.Duration) bool {
	deadline := a.d.Now().Add(d)
	for ctx.Err() == nil {
		st, err := a.d.Runtime.Inspect(ctx, containerName(inst))
		if err == nil && st.Status == "running" && (!a.cfg.HealthProbe || a.probe(ctx, inst)) {
			return true
		}
		if !a.d.Now().Before(deadline) {
			return false
		}
		if a.sleep(ctx, a.cfg.UpgradeProbeEvery) != nil {
			return false
		}
	}
	return false
}

// ── recovery (Tick) ────────────────────────────────────────────────────────

// upgradePass resumes every upgrade whose journal is open and has no live
// goroutine (UPGRADE.md §2.7), and clears what a finished one left. A
// tombstone wins: the journal goes and teardown collects the containers. It
// reports whether it removed a container.
func (a *Agent) upgradePass(ctx context.Context) bool {
	changed := false
	for _, inst := range a.journalList() {
		lk := a.lock(inst)
		lk.Lock()
		if a.tombstoned(inst) {
			a.removeJournal(inst)
			lk.Unlock()
			a.startFinish(inst)
			continue
		}
		j, ok := a.readJournal(inst)
		if !ok {
			lk.Unlock()
			continue
		}
		if !j.open() {
			// A commit whose Remove(prev) failed: the old container is
			// stopped and harmless, but it should not stay.
			if j.Outcome == agentv1.UpgradeSucceeded {
				if st, found, err := a.inspectNamed(ctx, inst, prevName(inst)); err == nil && found && !active(st) {
					if err := a.d.Runtime.Remove(ctx, st.ID); err == nil {
						changed = true
					}
				}
			}
			lk.Unlock()
			continue
		}
		lk.Unlock()
		a.startUpgrade(inst, true)
	}
	return changed
}
