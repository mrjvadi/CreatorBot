package console

import (
	"context"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
)

// TrafficConsole is the account-traffic slice (LAW-TRAFFIC-01).
type TrafficConsole interface {
	TrafficStatus(context.Context, string) (creatorv1.TrafficStatus, error)
	TrafficPurchase(context.Context, creatorv1.TrafficPurchase) (creatorv1.TrafficStatus, error)
	AdminTraffic(context.Context) (creatorv1.AdminTrafficReport, error)
	AdminTrafficEdit(context.Context, creatorv1.AdminTrafficEdit) (creatorv1.TrafficStatus, error)
}

func (c *Client) TrafficStatus(ctx context.Context, user string) (creatorv1.TrafficStatus, error) {
	return ask[creatorv1.TrafficStatusRequest, creatorv1.TrafficStatus](ctx, c, creatorv1.SubjTrafficStatus,
		creatorv1.TrafficStatusRequest{Caller: c.caller, User: user})
}

func (c *Client) TrafficPurchase(ctx context.Context, req creatorv1.TrafficPurchase) (creatorv1.TrafficStatus, error) {
	req.Caller = c.caller
	return ask[creatorv1.TrafficPurchase, creatorv1.TrafficStatus](ctx, c, creatorv1.SubjTrafficPurchase, req)
}

func (c *Client) AdminTraffic(ctx context.Context) (creatorv1.AdminTrafficReport, error) {
	return ask[creatorv1.AdminTrafficRequest, creatorv1.AdminTrafficReport](ctx, c, creatorv1.SubjAdminTraffic,
		creatorv1.AdminTrafficRequest{Caller: c.caller})
}

func (c *Client) AdminTrafficEdit(ctx context.Context, req creatorv1.AdminTrafficEdit) (creatorv1.TrafficStatus, error) {
	req.Caller = c.caller
	return ask[creatorv1.AdminTrafficEdit, creatorv1.TrafficStatus](ctx, c, creatorv1.SubjAdminTrafficEdit, req)
}
