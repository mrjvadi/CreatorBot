package console

import (
	"context"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
)

// EdgeAdmin is the operator's side of the edge servers, served by creator. It
// is a separate interface (like WithdrawalAdmin) so a console without it turns
// the routes off with 501. The caller is filled in here, never taken from a
// request body.
type EdgeAdmin interface {
	AdminEdges(ctx context.Context) (creatorv1.EdgeFleet, error)
	AdminEdgeAdd(ctx context.Context, req creatorv1.EdgeAddRequest) (creatorv1.EdgeServer, error)
	AdminEdgeJoin(ctx context.Context, req creatorv1.EdgeJoinRequest) (creatorv1.EdgeServer, error)
	AdminEdgeUpdate(ctx context.Context, req creatorv1.EdgeUpdateRequest) (creatorv1.EdgeServer, error)
	AdminEdgeRemove(ctx context.Context, req creatorv1.EdgeRemoveRequest) (creatorv1.EdgeServer, error)
	AdminEdgeSettings(ctx context.Context, req creatorv1.EdgeSettingsRequest) (creatorv1.EdgeSettings, error)
}

var _ EdgeAdmin = (*Client)(nil)

func (c *Client) AdminEdges(ctx context.Context) (creatorv1.EdgeFleet, error) {
	return ask[creatorv1.AdminRequest, creatorv1.EdgeFleet](ctx, c, creatorv1.SubjAdminEdges, creatorv1.AdminRequest{Caller: c.caller})
}

func (c *Client) AdminEdgeAdd(ctx context.Context, req creatorv1.EdgeAddRequest) (creatorv1.EdgeServer, error) {
	req.Caller = c.caller
	return ask[creatorv1.EdgeAddRequest, creatorv1.EdgeServer](ctx, c, creatorv1.SubjAdminEdgeAdd, req)
}

func (c *Client) AdminEdgeJoin(ctx context.Context, req creatorv1.EdgeJoinRequest) (creatorv1.EdgeServer, error) {
	req.Caller = c.caller
	return ask[creatorv1.EdgeJoinRequest, creatorv1.EdgeServer](ctx, c, creatorv1.SubjAdminEdgeJoin, req)
}

func (c *Client) AdminEdgeUpdate(ctx context.Context, req creatorv1.EdgeUpdateRequest) (creatorv1.EdgeServer, error) {
	req.Caller = c.caller
	return ask[creatorv1.EdgeUpdateRequest, creatorv1.EdgeServer](ctx, c, creatorv1.SubjAdminEdgeUpdate, req)
}

func (c *Client) AdminEdgeRemove(ctx context.Context, req creatorv1.EdgeRemoveRequest) (creatorv1.EdgeServer, error) {
	req.Caller = c.caller
	return ask[creatorv1.EdgeRemoveRequest, creatorv1.EdgeServer](ctx, c, creatorv1.SubjAdminEdgeRemove, req)
}

func (c *Client) AdminEdgeSettings(ctx context.Context, req creatorv1.EdgeSettingsRequest) (creatorv1.EdgeSettings, error) {
	req.Caller = c.caller
	return ask[creatorv1.EdgeSettingsRequest, creatorv1.EdgeSettings](ctx, c, creatorv1.SubjAdminEdgeSettings, req)
}
