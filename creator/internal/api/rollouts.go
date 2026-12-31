package api

import (
	"context"
	"errors"
	"strings"
	"time"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"

	"github.com/mrjvadi/creator/internal/store"
)

// Rollouts is the slice of storage the version-upgrade subjects need
// (agentmanager/UPGRADE.md §5.10).
type Rollouts interface {
	Versions(ctx context.Context, product string) ([]creatorv1.ProductVersions, error)
	PrepareVersion(ctx context.Context, req creatorv1.PrepareVersion, now time.Time) (creatorv1.VersionPrep, error)
	Rollouts(ctx context.Context, req creatorv1.RolloutsRequest) (creatorv1.RolloutList, error)
	RolloutDetail(ctx context.Context, req creatorv1.RolloutRequest) (creatorv1.RolloutDetail, error)
	StartFleetRollout(ctx context.Context, req creatorv1.StartRollout, now time.Time) (creatorv1.Rollout, error)
	StartInstanceRollout(ctx context.Context, rollback bool, key, instanceID, toVersion string, allowDowngrade bool, by string, now time.Time) (creatorv1.Rollout, error)
	SetVersionKind(ctx context.Context, req creatorv1.SetVersionKind) (creatorv1.VersionChanged, error)
	SetAutoFixes(ctx context.Context, req creatorv1.SetAutoFixes, now time.Time) (creatorv1.AutoFixesChanged, error)
	ActOnRollout(ctx context.Context, id string, act store.RolloutAction, by, note string, now time.Time) (creatorv1.Rollout, error)

	// Customer-chosen versions (UPGRADE-CHOICE.md).
	InstanceVersionsFor(ctx context.Context, who store.Asker, instanceID string, now time.Time, maxChanges int) (creatorv1.InstanceVersions, error)
	SetInstanceVersionFor(ctx context.Context, who store.Asker, instanceID, versionID, key string, now time.Time, maxChanges int) (creatorv1.InstanceVersions, error)
}

// rolloutErr maps what the rollout store refuses onto the contract's faults;
// everything else is storeErr's.
func (a *API) rolloutErr(op string, err error) error {
	var r store.Refusal
	if errors.As(err, &r) {
		return Fault{Code: r.Code, Reason: r.Reason, Message: r.Msg}
	}
	return a.storeErr(op, err)
}

// AdminVersions answers svc.v1.creator.admin.versions.
func (a *API) AdminVersions(ctx context.Context, req creatorv1.VersionsRequest) (creatorv1.ProductVersionsList, error) {
	if err := a.operator(ctx, req.Caller); err != nil {
		return creatorv1.ProductVersionsList{}, err
	}
	items, err := a.store.Versions(ctx, req.Product)
	if err != nil {
		return creatorv1.ProductVersionsList{}, a.rolloutErr("versions", err)
	}
	return creatorv1.ProductVersionsList{Items: items}, nil
}

// AdminVersionPrepare answers svc.v1.creator.admin.version.prepare.
func (a *API) AdminVersionPrepare(ctx context.Context, req creatorv1.PrepareVersion) (creatorv1.VersionPrep, error) {
	if err := a.operator(ctx, req.Caller); err != nil {
		return creatorv1.VersionPrep{}, err
	}
	if err := req.Validate(); err != nil {
		return creatorv1.VersionPrep{}, fault(CodeInvalidArgument, "%v", err)
	}
	out, err := a.store.PrepareVersion(ctx, req, a.now())
	if err != nil {
		return creatorv1.VersionPrep{}, a.rolloutErr("prepare version", err)
	}
	return out, nil
}

// AdminRollouts answers svc.v1.creator.admin.rollouts.
func (a *API) AdminRollouts(ctx context.Context, req creatorv1.RolloutsRequest) (creatorv1.RolloutList, error) {
	if err := a.operator(ctx, req.Caller); err != nil {
		return creatorv1.RolloutList{}, err
	}
	out, err := a.store.Rollouts(ctx, req)
	if err != nil {
		return creatorv1.RolloutList{}, a.rolloutErr("rollouts", err)
	}
	return out, nil
}

// AdminRollout answers svc.v1.creator.admin.rollout.
func (a *API) AdminRollout(ctx context.Context, req creatorv1.RolloutRequest) (creatorv1.RolloutDetail, error) {
	if err := a.operator(ctx, req.Caller); err != nil {
		return creatorv1.RolloutDetail{}, err
	}
	if req.Rollout == "" {
		return creatorv1.RolloutDetail{}, fault(CodeInvalidArgument, "rollout is required")
	}
	out, err := a.store.RolloutDetail(ctx, req)
	if err != nil {
		return creatorv1.RolloutDetail{}, a.rolloutErr("rollout", err)
	}
	return out, nil
}

// AdminRolloutStart answers svc.v1.creator.admin.rollout.start.
func (a *API) AdminRolloutStart(ctx context.Context, req creatorv1.StartRollout) (creatorv1.Rollout, error) {
	if err := a.operator(ctx, req.Caller); err != nil {
		return creatorv1.Rollout{}, err
	}
	if err := req.Validate(); err != nil {
		return creatorv1.Rollout{}, fault(CodeInvalidArgument, "%v", err)
	}
	out, err := a.store.StartFleetRollout(ctx, req, a.now())
	if err != nil {
		return creatorv1.Rollout{}, a.rolloutErr("start rollout", err)
	}
	a.log.Info("rollout started", "rollout", out.ID, "product", out.Product, "to", out.ToVersion, "items", out.Counts.Total, "by", req.By)
	return out, nil
}

func (a *API) rolloutAct(ctx context.Context, req creatorv1.RolloutAction, act store.RolloutAction) (creatorv1.Rollout, error) {
	if err := a.operator(ctx, req.Caller); err != nil {
		return creatorv1.Rollout{}, err
	}
	if err := req.Validate(); err != nil {
		return creatorv1.Rollout{}, fault(CodeInvalidArgument, "%v", err)
	}
	out, err := a.store.ActOnRollout(ctx, req.Rollout, act, strings.TrimSpace(req.By), strings.TrimSpace(req.Note), a.now())
	if err != nil {
		return creatorv1.Rollout{}, a.rolloutErr(string(act)+" rollout", err)
	}
	a.log.Info("rollout "+string(act), "rollout", out.ID, "state", out.State, "by", req.By)
	return out, nil
}

// AdminRolloutPause answers svc.v1.creator.admin.rollout.pause.
func (a *API) AdminRolloutPause(ctx context.Context, req creatorv1.RolloutAction) (creatorv1.Rollout, error) {
	return a.rolloutAct(ctx, req, store.ActionPause)
}

// AdminRolloutResume answers svc.v1.creator.admin.rollout.resume.
func (a *API) AdminRolloutResume(ctx context.Context, req creatorv1.RolloutAction) (creatorv1.Rollout, error) {
	return a.rolloutAct(ctx, req, store.ActionResume)
}

// AdminRolloutAbort answers svc.v1.creator.admin.rollout.abort.
func (a *API) AdminRolloutAbort(ctx context.Context, req creatorv1.RolloutAction) (creatorv1.Rollout, error) {
	return a.rolloutAct(ctx, req, store.ActionAbort)
}

// AdminInstanceUpgrade answers svc.v1.creator.admin.instance.upgrade.
func (a *API) AdminInstanceUpgrade(ctx context.Context, req creatorv1.UpgradeInstance) (creatorv1.Rollout, error) {
	if err := a.operator(ctx, req.Caller); err != nil {
		return creatorv1.Rollout{}, err
	}
	if err := req.Validate(); err != nil {
		return creatorv1.Rollout{}, fault(CodeInvalidArgument, "%v", err)
	}
	out, err := a.store.StartInstanceRollout(ctx, false, req.Key, req.Instance, req.ToVersion, req.AllowDowngrade, req.By, a.now())
	if err != nil {
		return creatorv1.Rollout{}, a.rolloutErr("upgrade instance", err)
	}
	return out, nil
}

// AdminInstanceRollback answers svc.v1.creator.admin.instance.rollback.
func (a *API) AdminInstanceRollback(ctx context.Context, req creatorv1.RollbackInstance) (creatorv1.Rollout, error) {
	if err := a.operator(ctx, req.Caller); err != nil {
		return creatorv1.Rollout{}, err
	}
	if err := req.Validate(); err != nil {
		return creatorv1.Rollout{}, fault(CodeInvalidArgument, "%v", err)
	}
	out, err := a.store.StartInstanceRollout(ctx, true, req.Key, req.Instance, "", false, req.By, a.now())
	if err != nil {
		return creatorv1.Rollout{}, a.rolloutErr("roll back instance", err)
	}
	return out, nil
}

// InstanceVersions answers svc.v1.creator.instance.versions: the releases the
// owner of an instance can choose from, and which of them can be installed
// now. The user is required, this is the customer's decision, never an
// operator's (they have admin.instance.upgrade).
func (a *API) InstanceVersions(ctx context.Context, req creatorv1.InstanceRequest) (creatorv1.InstanceVersions, error) {
	if err := a.service(ctx, req.Caller); err != nil {
		return creatorv1.InstanceVersions{}, err
	}
	if req.Instance == "" || !strings.HasPrefix(req.User, "user:") {
		return creatorv1.InstanceVersions{}, fault(CodeInvalidArgument, "instance and user are required")
	}
	out, err := a.store.InstanceVersionsFor(ctx, a.asker(ctx, req.Caller, req.User, req.PlatformAdmin), req.Instance, a.now(), a.cfg.VersionChangesPerDay)
	if err != nil {
		return creatorv1.InstanceVersions{}, a.rolloutErr("instance versions", err)
	}
	return out, nil
}

// InstanceVersionSet answers svc.v1.creator.instance.version.set: the owner
// moves their bot to a release, up or down. Ownership and every rule of
// UPGRADE-CHOICE.md (R4–R8) are checked in one place, versionpolicy.
func (a *API) InstanceVersionSet(ctx context.Context, req creatorv1.SetInstanceVersion) (creatorv1.InstanceVersions, error) {
	if err := a.service(ctx, req.Caller); err != nil {
		return creatorv1.InstanceVersions{}, err
	}
	if err := req.Validate(); err != nil {
		return creatorv1.InstanceVersions{}, fault(CodeInvalidArgument, "%v", err)
	}
	out, err := a.store.SetInstanceVersionFor(ctx, a.asker(ctx, req.Caller, req.User, req.PlatformAdmin), req.Instance, req.VersionID, req.Key, a.now(), a.cfg.VersionChangesPerDay)
	if err != nil {
		return creatorv1.InstanceVersions{}, a.rolloutErr("set instance version", err)
	}
	if out.InFlight != nil {
		a.log.Info("customer version change", "instance", req.Instance, "user", req.User, "rollout", out.InFlight.Rollout, "to", out.InFlight.To.Version)
	}
	return out, nil
}
