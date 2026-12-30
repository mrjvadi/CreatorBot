package console

import (
	"context"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
)

type CatalogAdmin interface {
	AdminCatalog(context.Context) (creatorv1.AdminCatalogList, error)
	AdminPlanCreate(context.Context, creatorv1.AdminPlanCreate) (creatorv1.CatalogChange, error)
	AdminCatalogVisibility(context.Context, creatorv1.AdminCatalogVisibility) (creatorv1.CatalogChange, error)
}

func (c *Client) AdminCatalog(ctx context.Context) (creatorv1.AdminCatalogList, error) {
	return ask[creatorv1.AdminRequest, creatorv1.AdminCatalogList](ctx, c, creatorv1.SubjAdminCatalog, creatorv1.AdminRequest{Caller: c.caller})
}

func (c *Client) AdminPlanCreate(ctx context.Context, req creatorv1.AdminPlanCreate) (creatorv1.CatalogChange, error) {
	req.Caller = c.caller
	return ask[creatorv1.AdminPlanCreate, creatorv1.CatalogChange](ctx, c, creatorv1.SubjAdminPlanCreate, req)
}

func (c *Client) AdminCatalogVisibility(ctx context.Context, req creatorv1.AdminCatalogVisibility) (creatorv1.CatalogChange, error) {
	req.Caller = c.caller
	return ask[creatorv1.AdminCatalogVisibility, creatorv1.CatalogChange](ctx, c, creatorv1.SubjAdminCatalogVisibility, req)
}
