package console

import (
	"context"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
)

type AdminUsers interface {
	AdminUsers(ctx context.Context, q AdminQuery) (creatorv1.AdminUserList, error)
	AdminUser(ctx context.Context, user string) (creatorv1.AdminUserDetail, error)
	AdminUserCredit(ctx context.Context, req creatorv1.AdminUserCreditRequest) (creatorv1.AdminUserCreditReply, error)
	AdminUserPanel(ctx context.Context, req creatorv1.AdminUserPanelRequest) (creatorv1.AdminUserPanelReply, error)
}

var _ AdminUsers = (*Client)(nil)

func (c *Client) AdminUsers(ctx context.Context, q AdminQuery) (creatorv1.AdminUserList, error) {
	return ask[creatorv1.Page, creatorv1.AdminUserList](ctx, c, creatorv1.SubjAdminUsers,
		creatorv1.Page{Caller: c.caller, Query: q.Query, Limit: q.Limit, Offset: q.Offset})
}

func (c *Client) AdminUser(ctx context.Context, user string) (creatorv1.AdminUserDetail, error) {
	return ask[creatorv1.AdminUserRequest, creatorv1.AdminUserDetail](ctx, c, creatorv1.SubjAdminUser,
		creatorv1.AdminUserRequest{Caller: c.caller, User: user})
}

func (c *Client) AdminUserCredit(ctx context.Context, req creatorv1.AdminUserCreditRequest) (creatorv1.AdminUserCreditReply, error) {
	req.Caller = c.caller
	return ask[creatorv1.AdminUserCreditRequest, creatorv1.AdminUserCreditReply](ctx, c, creatorv1.SubjAdminUserCredit, req)
}

func (c *Client) AdminUserPanel(ctx context.Context, req creatorv1.AdminUserPanelRequest) (creatorv1.AdminUserPanelReply, error) {
	req.Caller = c.caller
	return ask[creatorv1.AdminUserPanelRequest, creatorv1.AdminUserPanelReply](ctx, c, creatorv1.SubjAdminUserPanel, req)
}
