package api

import (
	"context"
	"strings"
	"time"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"

	"github.com/mrjvadi/creator/internal/store"
)

// VersionAdmin is the slice of storage the operator's release commands need.
type VersionAdmin interface {
	SetVersionState(ctx context.Context, req creatorv1.SetVersionState, now time.Time) (creatorv1.VersionChanged, error)
	SetVersionLabel(ctx context.Context, req creatorv1.SetVersionLabel) (creatorv1.VersionChanged, error)
	DeleteVersion(ctx context.Context, req creatorv1.DeleteVersion, now time.Time) (creatorv1.VersionChanged, error)
	MovePlanVersion(ctx context.Context, req creatorv1.MovePlanVersion) (creatorv1.VersionChanged, error)
}

// asker names who is asking about a bot. The platform-admin claim counts only
// from an operator service (the panel, which authenticated the person); from
// any other caller it is ignored, so a bot cannot ask to see dev releases.
func (a *API) asker(ctx context.Context, c creatorv1.Caller, user string, platformAdmin bool) store.Asker {
	return store.Asker{User: user, PlatformAdmin: platformAdmin && a.auth.Operator(ctx, c.ServiceID)}
}

// AdminVersionState answers svc.v1.creator.admin.version.state.
func (a *API) AdminVersionState(ctx context.Context, req creatorv1.SetVersionState) (creatorv1.VersionChanged, error) {
	if err := a.operator(ctx, req.Caller); err != nil {
		return creatorv1.VersionChanged{}, err
	}
	if err := req.Validate(); err != nil {
		return creatorv1.VersionChanged{}, fault(CodeInvalidArgument, "%v", err)
	}
	out, err := a.store.SetVersionState(ctx, req, a.now())
	if err != nil {
		return out, a.rolloutErr("set version state", err)
	}
	a.log.Info("version state", "version", out.ID, "state", out.State, "by", req.By)
	return out, nil
}

// AdminVersionLabel answers svc.v1.creator.admin.version.label.
func (a *API) AdminVersionLabel(ctx context.Context, req creatorv1.SetVersionLabel) (creatorv1.VersionChanged, error) {
	if err := a.operator(ctx, req.Caller); err != nil {
		return creatorv1.VersionChanged{}, err
	}
	req.Label = strings.TrimSpace(req.Label)
	if err := req.Validate(); err != nil {
		return creatorv1.VersionChanged{}, fault(CodeInvalidArgument, "%v", err)
	}
	out, err := a.store.SetVersionLabel(ctx, req)
	if err != nil {
		return out, a.rolloutErr("rename version", err)
	}
	return out, nil
}

// AdminVersionDelete answers svc.v1.creator.admin.version.delete.
func (a *API) AdminVersionDelete(ctx context.Context, req creatorv1.DeleteVersion) (creatorv1.VersionChanged, error) {
	if err := a.operator(ctx, req.Caller); err != nil {
		return creatorv1.VersionChanged{}, err
	}
	if err := req.Validate(); err != nil {
		return creatorv1.VersionChanged{}, fault(CodeInvalidArgument, "%v", err)
	}
	out, err := a.store.DeleteVersion(ctx, req, a.now())
	if err != nil {
		return out, a.rolloutErr("delete version", err)
	}
	a.log.Info("version delete", "version", out.ID, "outcome", out.Outcome, "by", req.By)
	return out, nil
}

// AdminPlanVersion answers svc.v1.creator.admin.plan.version.
func (a *API) AdminPlanVersion(ctx context.Context, req creatorv1.MovePlanVersion) (creatorv1.VersionChanged, error) {
	if err := a.operator(ctx, req.Caller); err != nil {
		return creatorv1.VersionChanged{}, err
	}
	if err := req.Validate(); err != nil {
		return creatorv1.VersionChanged{}, fault(CodeInvalidArgument, "%v", err)
	}
	out, err := a.store.MovePlanVersion(ctx, req)
	if err != nil {
		return out, a.rolloutErr("move plan version", err)
	}
	a.log.Info("plan version", "plan", req.PlanID, "version", req.VersionID, "by", req.By)
	return out, nil
}

// AdminVersionKind answers svc.v1.creator.admin.version.kind.
func (a *API) AdminVersionKind(ctx context.Context, req creatorv1.SetVersionKind) (creatorv1.VersionChanged, error) {
	if err := a.operator(ctx, req.Caller); err != nil {
		return creatorv1.VersionChanged{}, err
	}
	if err := req.Validate(); err != nil {
		return creatorv1.VersionChanged{}, fault(CodeInvalidArgument, "%v", err)
	}
	out, err := a.store.SetVersionKind(ctx, req)
	if err != nil {
		return out, a.rolloutErr("set version kind", err)
	}
	a.log.Info("version kind", "version", out.ID, "kind", req.Kind, "by", req.By)
	return out, nil
}

// AdminAutoFixes answers svc.v1.creator.admin.product.autofixes.
func (a *API) AdminAutoFixes(ctx context.Context, req creatorv1.SetAutoFixes) (creatorv1.AutoFixesChanged, error) {
	if err := a.operator(ctx, req.Caller); err != nil {
		return creatorv1.AutoFixesChanged{}, err
	}
	if err := req.Validate(); err != nil {
		return creatorv1.AutoFixesChanged{}, fault(CodeInvalidArgument, "%v", err)
	}
	out, err := a.store.SetAutoFixes(ctx, req, a.now())
	if err != nil {
		return out, a.rolloutErr("switch automatic fixes", err)
	}
	a.log.Info("automatic fixes", "product", req.Product, "enabled", req.Enabled, "by", req.By)
	return out, nil
}
