package console

import (
	"context"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
)

// VersionAdmin is the operator's side of version upgrades, served by creator
// (agentmanager/UPGRADE.md §5.10, creator/v1/rollout.go): which release every
// instance runs, preparing a release's migration, and rolling a release out.
// It is separate (like WithdrawalAdmin) so a console without it turns the
// routes off with 501 instead of failing to compile.
//
// Who acted and the idempotency keys are decided by the hub from the session,
// never taken from a request body.
type VersionAdmin interface {
	AdminVersions(ctx context.Context, product string) (creatorv1.ProductVersionsList, error)
	AdminVersionPrepare(ctx context.Context, req creatorv1.PrepareVersion) (creatorv1.VersionPrep, error)
	AdminRollouts(ctx context.Context, q RolloutQuery) (creatorv1.RolloutList, error)
	AdminRollout(ctx context.Context, q RolloutItemsQuery) (creatorv1.RolloutDetail, error)
	AdminRolloutStart(ctx context.Context, req creatorv1.StartRollout) (creatorv1.Rollout, error)
	AdminRolloutPause(ctx context.Context, req creatorv1.RolloutAction) (creatorv1.Rollout, error)
	AdminRolloutResume(ctx context.Context, req creatorv1.RolloutAction) (creatorv1.Rollout, error)
	AdminRolloutAbort(ctx context.Context, req creatorv1.RolloutAction) (creatorv1.Rollout, error)
	AdminInstanceUpgrade(ctx context.Context, req creatorv1.UpgradeInstance) (creatorv1.Rollout, error)
	AdminInstanceRollback(ctx context.Context, req creatorv1.RollbackInstance) (creatorv1.Rollout, error)
}

// RolloutQuery filters the rollout history. The hub validates and clamps it.
type RolloutQuery struct {
	Product, Instance string
	State             creatorv1.RolloutState
	Kind              creatorv1.RolloutKind
	Limit, Offset     int
}

// RolloutItemsQuery asks for one rollout and a page of its items.
type RolloutItemsQuery struct {
	Rollout       string
	ItemState     creatorv1.ItemState
	Limit, Offset int
}

var _ VersionAdmin = (*Client)(nil)

func (c *Client) AdminVersions(ctx context.Context, product string) (creatorv1.ProductVersionsList, error) {
	return ask[creatorv1.VersionsRequest, creatorv1.ProductVersionsList](ctx, c, creatorv1.SubjAdminVersions, creatorv1.VersionsRequest{Caller: c.caller, Product: product})
}

func (c *Client) AdminVersionPrepare(ctx context.Context, req creatorv1.PrepareVersion) (creatorv1.VersionPrep, error) {
	req.Caller = c.caller
	if err := req.Validate(); err != nil {
		return creatorv1.VersionPrep{}, err
	}
	return ask[creatorv1.PrepareVersion, creatorv1.VersionPrep](ctx, c, creatorv1.SubjAdminVersionPrepare, req)
}

func (c *Client) AdminRollouts(ctx context.Context, q RolloutQuery) (creatorv1.RolloutList, error) {
	return ask[creatorv1.RolloutsRequest, creatorv1.RolloutList](ctx, c, creatorv1.SubjAdminRollouts, creatorv1.RolloutsRequest{
		Caller: c.caller, Product: q.Product, State: q.State, Kind: q.Kind, Instance: q.Instance, Limit: q.Limit, Offset: q.Offset})
}

func (c *Client) AdminRollout(ctx context.Context, q RolloutItemsQuery) (creatorv1.RolloutDetail, error) {
	return ask[creatorv1.RolloutRequest, creatorv1.RolloutDetail](ctx, c, creatorv1.SubjAdminRollout, creatorv1.RolloutRequest{
		Caller: c.caller, Rollout: q.Rollout, ItemState: q.ItemState, Limit: q.Limit, Offset: q.Offset})
}

func (c *Client) AdminRolloutStart(ctx context.Context, req creatorv1.StartRollout) (creatorv1.Rollout, error) {
	req.Caller = c.caller
	if err := req.Validate(); err != nil {
		return creatorv1.Rollout{}, err
	}
	return ask[creatorv1.StartRollout, creatorv1.Rollout](ctx, c, creatorv1.SubjAdminRolloutStart, req)
}

func (c *Client) rolloutAction(ctx context.Context, subject string, req creatorv1.RolloutAction) (creatorv1.Rollout, error) {
	req.Caller = c.caller
	if err := req.Validate(); err != nil {
		return creatorv1.Rollout{}, err
	}
	return ask[creatorv1.RolloutAction, creatorv1.Rollout](ctx, c, subject, req)
}

func (c *Client) AdminRolloutPause(ctx context.Context, req creatorv1.RolloutAction) (creatorv1.Rollout, error) {
	return c.rolloutAction(ctx, creatorv1.SubjAdminRolloutPause, req)
}

func (c *Client) AdminRolloutResume(ctx context.Context, req creatorv1.RolloutAction) (creatorv1.Rollout, error) {
	return c.rolloutAction(ctx, creatorv1.SubjAdminRolloutResume, req)
}

func (c *Client) AdminRolloutAbort(ctx context.Context, req creatorv1.RolloutAction) (creatorv1.Rollout, error) {
	return c.rolloutAction(ctx, creatorv1.SubjAdminRolloutAbort, req)
}

func (c *Client) AdminInstanceUpgrade(ctx context.Context, req creatorv1.UpgradeInstance) (creatorv1.Rollout, error) {
	req.Caller = c.caller
	if err := req.Validate(); err != nil {
		return creatorv1.Rollout{}, err
	}
	return ask[creatorv1.UpgradeInstance, creatorv1.Rollout](ctx, c, creatorv1.SubjAdminInstanceUpgrade, req)
}

func (c *Client) AdminInstanceRollback(ctx context.Context, req creatorv1.RollbackInstance) (creatorv1.Rollout, error) {
	req.Caller = c.caller
	if err := req.Validate(); err != nil {
		return creatorv1.Rollout{}, err
	}
	return ask[creatorv1.RollbackInstance, creatorv1.Rollout](ctx, c, creatorv1.SubjAdminInstanceRollback, req)
}
