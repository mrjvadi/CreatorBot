package console

import (
	"context"

	memberv1 "github.com/mrjvadi/platform-contracts/member/v1"
)

// MemberPosterAdmin is the operator's side of the pool's poster role. Its own
// interface, so a console without it turns only these routes off.
type MemberPosterAdmin interface {
	MemberBotRoles(ctx context.Context, req memberv1.PoolRolesRequest) (memberv1.PoolActionReply, error)
	MemberBotProbe(ctx context.Context, req memberv1.PoolBotRequest) (memberv1.PoolProbeReply, error)
	MemberPosterSwitch(ctx context.Context, req memberv1.PoolPosterRequest) (memberv1.PoolPosterReply, error)
}

var _ MemberPosterAdmin = (*Client)(nil)

// MemberBotRoles sets what one bot is for.
func (c *Client) MemberBotRoles(ctx context.Context, r memberv1.PoolRolesRequest) (memberv1.PoolActionReply, error) {
	return archiveAsk[memberv1.PoolRolesRequest, memberv1.PoolActionReply](ctx, c, memberv1.SubjAdminPoolRoles, r)
}

// MemberBotProbe checks again what a helper may send.
func (c *Client) MemberBotProbe(ctx context.Context, r memberv1.PoolBotRequest) (memberv1.PoolProbeReply, error) {
	return archiveAsk[memberv1.PoolBotRequest, memberv1.PoolProbeReply](ctx, c, memberv1.SubjAdminPoolProbe, r)
}

// MemberPosterSwitch turns posting through helpers on or off.
func (c *Client) MemberPosterSwitch(ctx context.Context, r memberv1.PoolPosterRequest) (memberv1.PoolPosterReply, error) {
	return archiveAsk[memberv1.PoolPosterRequest, memberv1.PoolPosterReply](ctx, c, memberv1.SubjAdminPoolPoster, r)
}
