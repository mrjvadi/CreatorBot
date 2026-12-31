package agent

import (
	"context"
	"errors"

	agentv1 "github.com/mrjvadi/platform-contracts/agent/v1"
	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"

	"github.com/mrjvadi/agentmanager/internal/runtime"
)

// Restart stops and starts an instance's own container. Nothing is created,
// removed or rewritten, so data, token and version are what they were. It
// runs in the background and holds the instance as a reconfigure does, so an
// upgrade or a second restart is refused and Tick leaves it alone. If the
// agent dies between the stop and the start, Tick starts the stopped
// container again.
func (a *Agent) Restart(ctx context.Context, req agentv1.RestartRequest) (agentv1.RestartReply, error) {
	var zero agentv1.RestartReply
	if err := a.authorize(ctx, req.Caller); err != nil {
		return zero, err
	}
	if err := req.Validate(); err != nil {
		return zero, invalid(err.Error())
	}
	if err := checkInstance(req.Instance); err != nil {
		return zero, err
	}
	inst, key := req.Instance, "restart:"+req.Key
	lk := a.lock(inst)
	lk.Lock()
	defer lk.Unlock()

	if a.tombstoned(inst) {
		return zero, fail(errorsv1.CodeFailedPrecondition, ReasonInstanceGone, "instance was torn down")
	}
	if a.upgradeOpen(inst) {
		return zero, fail(errorsv1.CodeFailedPrecondition, ReasonUpgradeInProgress, "an upgrade of this instance is running")
	}
	accepted := agentv1.RestartReply{Instance: inst, Observed: agentv1.ObservedProvisioning}
	a.smu.Lock()
	inflight, busy := a.reconfiguring[inst]
	a.smu.Unlock()
	if busy {
		if inflight == key {
			return accepted, nil
		}
		return zero, fail(errorsv1.CodeFailedPrecondition, ReasonReconfiguring, "another change of this instance is running")
	}
	st, found, err := a.managed(ctx, inst)
	if err != nil {
		return zero, a.engineErr("restart", inst, err)
	}
	if !found {
		return zero, fail(errorsv1.CodeFailedPrecondition, ReasonNotFound, "instance not found")
	}

	a.smu.Lock()
	a.reconfiguring[inst] = key
	a.smu.Unlock()
	done := func() {
		a.smu.Lock()
		delete(a.reconfiguring, inst)
		a.smu.Unlock()
	}
	if !a.bg(func(ctx context.Context) {
		defer done()
		a.stopStart(ctx, inst, st.ID)
	}) {
		done()
		return zero, fail(errorsv1.CodeUnavailable, "", "agent is shutting down")
	}
	a.log.Info("restart accepted", "instance", inst)
	return accepted, nil
}

// stopStart stops without the instance lock (a stop can take the whole grace
// period and Status must not wait), then starts under it: a teardown that
// arrived meanwhile wins.
func (a *Agent) stopStart(ctx context.Context, inst, id string) {
	if err := a.d.Runtime.Stop(ctx, id, stopGrace); err != nil && !errors.Is(err, runtime.ErrNotFound) {
		a.log.Warn("restart: stop failed", "instance", inst, "err", err)
		return
	}
	lk := a.lock(inst)
	lk.Lock()
	defer lk.Unlock()
	if a.tombstoned(inst) {
		return
	}
	if err := a.d.Runtime.Start(ctx, id); err != nil {
		a.log.Warn("restart: start failed", "instance", inst, "err", err)
		return
	}
	a.log.Info("instance restarted", "instance", inst)
}
