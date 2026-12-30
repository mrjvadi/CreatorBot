// Package fleet keeps creator's picture of the machines and the instances on
// them current, and acts on the difference between what creator wants and
// what it sees.
//
// Two loops. The heartbeat consumer turns each agent's report (agent/v1
// Heartbeat) into rows: the server's capacity and images with creator's
// receipt time, and every instance's observed state with the agent's time
// (the two clocks, REVIEW §3.3). The reconciler ends what should not be
// running any more: a subscription whose grace period ran out has its
// instance marked removed and torn down. Both are idempotent, so running two
// creatord replicas is safe: the report guard drops the older write and the
// teardown is keyed.
package fleet

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	agentv1 "github.com/mrjvadi/platform-contracts/agent/v1"

	"github.com/mrjvadi/creator/internal/instance"
	"github.com/mrjvadi/creator/internal/placement"
	"github.com/mrjvadi/creator/internal/purchase"
	"github.com/mrjvadi/creator/internal/store"
	"github.com/mrjvadi/creator/internal/subscription"
)

// Store is the slice of storage the two loops need.
type Store interface {
	SaveServer(ctx context.Context, srv placement.Server) error
	Report(ctx context.Context, id instance.ID, o instance.Observed, reason string, at time.Time) (instance.Instance, bool, error)
	SetAdminURL(ctx context.Context, id instance.ID, url string) error
	SetPublicUpstream(ctx context.Context, id instance.ID, upstream string) error
	SetEgress(ctx context.Context, id instance.ID, mark string) error
	ReportUpgrade(ctx context.Context, instanceID string, u agentv1.UpgradeStatus) error
	ReportJobs(ctx context.Context, server string, jobs []agentv1.JobStatus, now time.Time) error

	Lapsed(ctx context.Context, now time.Time, limit int) ([]subscription.Subscription, error)
	InstanceFor(ctx context.Context, sub subscription.ID) (instance.Instance, bool, error)
	Want(ctx context.Context, id instance.ID, d instance.Desired, at time.Time) (instance.Instance, error)
}

// Fleet runs the loops.
type Fleet struct {
	store Store
	prov  purchase.Provisioner
	now   func() time.Time
	log   *slog.Logger
}

// New builds one.
func New(s Store, prov purchase.Provisioner, now func() time.Time, log *slog.Logger) (*Fleet, error) {
	if s == nil || prov == nil || now == nil {
		return nil, fmt.Errorf("fleet: a store, a provisioner and a clock are required")
	}
	if log == nil {
		log = slog.Default()
	}
	return &Fleet{store: s, prov: prov, now: now, log: log}, nil
}

// Heartbeat applies one agent report.
//
// The server row is stamped with creator's clock: placement compares it with
// creator's now. Each instance report carries the agent's clock, which the
// store's guard compares with the previous report from the same agent.
func (f *Fleet) Heartbeat(ctx context.Context, h agentv1.Heartbeat) error {
	if err := h.Validate(); err != nil {
		return err
	}
	if err := f.store.SaveServer(ctx, placement.Server{
		ID: instance.ServerID(h.Server), Region: h.Region, Capacity: h.Capacity,
		MemoryFreeMB: h.MemoryFreeMB, Draining: h.Draining, LastSeen: f.now(),
		Images:    h.Images,
		HostKnown: h.HostKnown(), MemTotalMB: h.MemTotalMB, MemAvailableMB: h.MemAvailableMB,
		CPUCount: h.CPUCount, Load1: h.Load1, Load5: h.Load5,
	}); err != nil {
		return err
	}
	for _, st := range h.Instances {
		// The agent's word about an upgrade is level, not edge, and is kept
		// apart from the observed state: it only feeds the rollout runner and
		// never touches the release the instance is recorded as running.
		if st.Upgrade != nil && st.Instance != "" {
			if err := st.Upgrade.Validate(); err != nil {
				f.log.Warn("malformed upgrade status ignored", "server", h.Server, "instance", st.Instance, "err", err)
			} else if err := f.store.ReportUpgrade(ctx, st.Instance, *st.Upgrade); err != nil {
				return err
			}
		}
		o := observed(st.Observed)
		if o == instance.ObservedUnknown || st.Instance == "" {
			continue
		}
		at := st.ObservedAt
		if at.IsZero() {
			at = h.At
		}
		_, applied, err := f.store.Report(ctx, instance.ID(st.Instance), o, st.Reason, at)
		switch {
		case errors.Is(err, store.ErrNotFound):
			// An instance the agent has that creator does not: a purchase
			// still provisioning (normal) or a leak (not). The saga's status
			// call covers the first; the second is for the operator's eye.
			f.log.Debug("report for an instance creator does not hold", "server", h.Server, "instance", st.Instance)
			continue
		case err != nil:
			return err
		case !applied:
			continue
		}
		if st.AdminURL != "" {
			if err := f.store.SetAdminURL(ctx, instance.ID(st.Instance), st.AdminURL); err != nil {
				return err
			}
		}
		if err := f.store.SetEgress(ctx, instance.ID(st.Instance), st.Egress); err != nil {
			return err
		}
		if st.PublicUpstream != "" {
			if err := f.store.SetPublicUpstream(ctx, instance.ID(st.Instance), st.PublicUpstream); err != nil {
				return err
			}
		}
	}
	if len(h.Jobs) > 0 {
		if err := f.store.ReportJobs(ctx, h.Server, h.Jobs, f.now()); err != nil {
			return err
		}
	}
	return nil
}

// Reconcile ends instances whose subscriptions have lapsed. It returns how
// many it acted on. It is the only thing it does: it does not correct drift
// between the release an instance is recorded as running and the image the
// agent reports, and it does not restart or "repair" an instance mid-upgrade,
// so it can never fight the rollout runner. A lapsed instance is torn down
// even with an upgrade in flight (the teardown wins; the runner then ends the
// item as skipped). One instance that cannot be torn down does not stop the
// rest; it is logged and retried next pass.
func (f *Fleet) Reconcile(ctx context.Context, limit int) (int, error) {
	now := f.now()
	lapsed, err := f.store.Lapsed(ctx, now, limit)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, sub := range lapsed {
		if err := ctx.Err(); err != nil {
			return n, err
		}
		inst, ok, err := f.store.InstanceFor(ctx, sub.ID)
		if err != nil {
			return n, err
		}
		if !ok {
			continue // already removed
		}
		if instance.DesiredFor(sub, now) != instance.DesiredRemoved {
			continue // Lapsed and DesiredFor disagree only if a clock is off; do nothing loud
		}
		// Teardown first, then the decision. The other order would hide the
		// instance from the next pass (InstanceFor skips removed ones) with
		// the container still running if the teardown failed. This order
		// repeats a keyed teardown at worst, which the agent replays.
		if err := f.prov.Teardown(ctx, "sub:"+string(sub.ID)+":teardown", string(inst.Server), string(inst.ID)); err != nil {
			f.log.Error("lapsed instance could not be torn down; will retry", "instance", inst.ID, "err", err)
			continue
		}
		if _, err := f.store.Want(ctx, inst.ID, instance.DesiredRemoved, now); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

func observed(o agentv1.Observed) instance.Observed {
	switch o {
	case agentv1.ObservedProvisioning:
		return instance.ObservedProvisioning
	case agentv1.ObservedRunning:
		return instance.ObservedRunning
	case agentv1.ObservedStopped:
		return instance.ObservedStopped
	case agentv1.ObservedFailed:
		return instance.ObservedFailed
	case agentv1.ObservedGone:
		return instance.ObservedGone
	default:
		return instance.ObservedUnknown
	}
}
