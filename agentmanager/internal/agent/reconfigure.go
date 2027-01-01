package agent

import (
	"context"
	"errors"
	"strings"

	agentv1 "github.com/mrjvadi/platform-contracts/agent/v1"
	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
	productv1 "github.com/mrjvadi/platform-contracts/product/v1"

	"github.com/mrjvadi/agentmanager/internal/runtime"
)

func (a *Agent) isReconfiguring(inst string) bool {
	a.smu.Lock()
	defer a.smu.Unlock()
	_, ok := a.reconfiguring[inst]
	return ok
}

// withPublicURL returns env with PRODUCT_PUBLIC_URL set to url, or removed
// when url is empty. Other entries keep their order and values.
func withPublicURL(env []string, url string) []string {
	prefix := productv1.EnvPublicURL + "="
	out := make([]string, 0, len(env)+1)
	for _, kv := range env {
		if !strings.HasPrefix(kv, prefix) {
			out = append(out, kv)
		}
	}
	if url != "" {
		out = append(out, prefix+url)
	}
	return out
}

func withReconfigureLabels(labels map[string]string, url, key string) map[string]string {
	out := make(map[string]string, len(labels)+2)
	for k, v := range labels {
		out[k] = v
	}
	delete(out, LabelPublicURL)
	if url != "" {
		out[LabelPublicURL] = url
	}
	out[LabelReconfigureKey] = key
	return out
}

// Reconfigure restarts an instance with a new public URL (DESIGN.md §۱۳). The
// container is recreated from the same image and data directory; the restart
// happens in the background and the reply says provisioning.
func (a *Agent) Reconfigure(ctx context.Context, req agentv1.ReconfigureRequest) (agentv1.ReconfigureReply, error) {
	var zero agentv1.ReconfigureReply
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
	if req.Egress.Mark() != "" && a.cfg.RestrictedNetwork == "" {
		return zero, fail(errorsv1.CodeFailedPrecondition, ReasonNoRestrictedNetwork, "this server has no restricted network")
	}
	lk := a.lock(inst)
	lk.Lock()
	defer lk.Unlock()

	if a.tombstoned(inst) {
		return zero, fail(errorsv1.CodeFailedPrecondition, ReasonInstanceGone, "instance was torn down")
	}
	if a.upgradeOpen(inst) {
		return zero, fail(errorsv1.CodeFailedPrecondition, ReasonUpgradeInProgress, "an upgrade of this instance is running")
	}
	a.smu.Lock()
	inflight, busy := a.reconfiguring[inst]
	a.smu.Unlock()
	failed, hasFailed := a.readPending(inst)
	if busy {
		if inflight == req.Key {
			return agentv1.ReconfigureReply{Instance: inst, Observed: agentv1.ObservedProvisioning, Duplicate: true}, nil
		}
		return zero, fail(errorsv1.CodeFailedPrecondition, ReasonReconfiguring, "another reconfigure is running")
	}

	st, found, err := a.managed(ctx, inst)
	if err != nil {
		return zero, a.engineErr("reconfigure", inst, err)
	}
	if !found {
		if !hasFailed {
			return zero, fail(errorsv1.CodeFailedPrecondition, ReasonNotFound, "instance not found")
		}
		// A reconfigure whose create failed left no container; retry it from
		// the spec kept in memory.
		spec := failed.Spec
		env, err := a.refreshIdentity(spec.Env, inst)
		if err != nil {
			return zero, a.internalErr("reconfigure", inst, err)
		}
		spec.Env, spec.Labels = withEgress(withPublicURL(env, req.PublicURL),
			withReconfigureLabels(spec.Labels, req.PublicURL, req.Key), req.Egress)
		spec.Network = a.networkOf(spec.Labels)
		if !a.startReconfigure(inst, req.Key, req.PublicURL, "", spec) {
			return zero, fail(errorsv1.CodeUnavailable, "", "agent is shutting down")
		}
		return agentv1.ReconfigureReply{Instance: inst, Observed: agentv1.ObservedProvisioning}, nil
	}

	if st.Labels[LabelReconfigureKey] == req.Key {
		cur := a.statusOf(ctx, inst, st, false, true)
		return agentv1.ReconfigureReply{Instance: inst, Observed: cur.Observed, Duplicate: true}, nil
	}
	if st.Labels[LabelPublicURL] == req.PublicURL && (req.Egress == nil || st.Labels[LabelEgress] == req.Egress.Mark()) {
		cur := a.statusOf(ctx, inst, st, false, true)
		return agentv1.ReconfigureReply{Instance: inst, Observed: cur.Observed}, nil
	}

	mem := st.MemoryBytes
	if mem <= 0 {
		mem = a.cfg.DefaultMemoryMB * mib
	}
	// The identity is refreshed from the instance's file, not copied from
	// the container being replaced: a container still running under a
	// shared identity comes back under its own.
	refreshed, err := a.refreshIdentity(st.Env, inst)
	if err != nil {
		return zero, a.internalErr("reconfigure", inst, err)
	}
	env, labels := withEgress(withPublicURL(refreshed, req.PublicURL),
		withReconfigureLabels(st.Labels, req.PublicURL, req.Key), req.Egress)
	spec := runtime.Spec{
		Name:         containerName(inst),
		Image:        st.Image,
		Env:          env,
		Labels:       labels,
		User:         a.cfg.User,
		MemoryBytes:  mem,
		NanoCPUs:     int64(a.cfg.CPUs * 1e9),
		PidsLimit:    a.cfg.PidsLimit,
		Network:      a.networkOf(labels),
		DataHostPath: a.dataDir(inst),
		DataPath:     dataPath,
		MaxRestarts:  a.cfg.MaxRestarts,
		StopTimeout:  stopGrace,
	}
	if !a.startReconfigure(inst, req.Key, req.PublicURL, st.ID, spec) {
		return zero, fail(errorsv1.CodeUnavailable, "", "agent is shutting down")
	}
	a.log.Info("reconfigure accepted", "instance", inst)
	return agentv1.ReconfigureReply{Instance: inst, Observed: agentv1.ObservedProvisioning}, nil
}

// startReconfigure records the intent and runs the swap in the background.
// oldID is empty when no container is left to stop.
func (a *Agent) startReconfigure(inst, key, url, oldID string, spec runtime.Spec) bool {
	a.smu.Lock()
	a.reconfiguring[inst] = key
	a.smu.Unlock()
	ok := a.bg(func(ctx context.Context) {
		defer func() {
			a.smu.Lock()
			delete(a.reconfiguring, inst)
			a.smu.Unlock()
		}()
		a.swap(ctx, inst, key, url, oldID, spec)
	})
	if !ok {
		a.smu.Lock()
		delete(a.reconfiguring, inst)
		a.smu.Unlock()
	}
	return ok
}

// swap stops the old container (without the instance lock: it can take the
// whole grace period, and Status must not wait for it), then under the lock
// removes it and creates and starts the new one. A tombstone found under the
// lock ends it: teardown wins, and finish deals with whatever container is
// there.
func (a *Agent) swap(ctx context.Context, inst, key, url, oldID string, spec runtime.Spec) {
	if oldID != "" {
		if err := a.d.Runtime.Stop(ctx, oldID, stopGrace); err != nil && !errors.Is(err, runtime.ErrNotFound) {
			a.log.Warn("reconfigure: stop failed", "instance", inst, "err", err)
		}
	}
	lk := a.lock(inst)
	lk.Lock()
	defer lk.Unlock()
	if a.tombstoned(inst) {
		return
	}
	// The intent is on disk before anything is removed: whatever happens to
	// this process next, the instance can be rebuilt from the file.
	if err := a.writePending(pending{Instance: inst, Key: key, PublicURL: url, Spec: spec}); err != nil {
		a.log.Error("reconfigure: cannot record intent; nothing changed", "instance", inst, "err", err)
		return
	}
	if oldID != "" {
		err := a.d.Runtime.Remove(ctx, oldID)
		switch {
		case errors.Is(err, runtime.ErrNotFound):
			// Removed by someone else (a teardown that has not written its
			// tombstone yet cannot be: it takes this lock). Stop here and
			// let Status say what is there.
			a.log.Warn("reconfigure: container vanished", "instance", inst)
			return
		case err != nil:
			// Nothing was removed. The file stays: Tick resumes the swap with
			// backoff, because creator was told it was accepted.
			a.log.Error("reconfigure: remove failed", "instance", inst, "err", err)
			return
		}
	}
	id, err := a.d.Runtime.Create(ctx, spec)
	if err != nil {
		a.log.Error("reconfigure: create failed after remove", "instance", inst, "err", err)
		return
	}
	a.removePending(inst)
	if err := a.d.Runtime.Start(ctx, id); err != nil {
		a.log.Warn("reconfigure: start failed", "instance", inst, "err", err)
	}
	a.log.Info("instance reconfigured", "instance", inst)
}
