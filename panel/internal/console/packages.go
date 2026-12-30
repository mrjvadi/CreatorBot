package console

import (
	"context"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
)

// Packages is the resource-package side of creator (creator/PACKAGES.md). The
// person is always the session's, passed by the hub, never read from a body.
type Packages interface {
	PackageCatalog(ctx context.Context) (creatorv1.PackageCatalog, error)
	PackageBuy(ctx context.Context, req creatorv1.PackageBuyRequest) (creatorv1.PackageOrder, error)
	Packages(ctx context.Context, user string) (creatorv1.PackageList, error)
	PackageRenew(ctx context.Context, req creatorv1.PackageRef) (creatorv1.PackageOrder, error)
	PackageRenewal(ctx context.Context, req creatorv1.PackageRef, cancel bool) (creatorv1.Package, error)
	PackageBotCreate(ctx context.Context, req creatorv1.PackageBotRequest) (creatorv1.Purchase, error)
	PackageBotRemove(ctx context.Context, req creatorv1.PackageBotRemoveRequest) (creatorv1.PackageBotRemoved, error)

	AdminPackagePlans(ctx context.Context) (creatorv1.PackagePlanList, error)
	AdminPackagePlanCreate(ctx context.Context, req creatorv1.AdminPackagePlanCreate) (creatorv1.CatalogChange, error)
	AdminUserPackages(ctx context.Context, user string) (creatorv1.PackageList, error)
}

func (c *Client) PackageCatalog(ctx context.Context) (creatorv1.PackageCatalog, error) {
	return ask[creatorv1.CatalogRequest, creatorv1.PackageCatalog](ctx, c, creatorv1.SubjPackageCatalog, creatorv1.CatalogRequest{Caller: c.caller})
}

func (c *Client) PackageBuy(ctx context.Context, req creatorv1.PackageBuyRequest) (creatorv1.PackageOrder, error) {
	req.Caller = c.caller
	return ask[creatorv1.PackageBuyRequest, creatorv1.PackageOrder](ctx, c, creatorv1.SubjPackageBuy, req)
}

func (c *Client) Packages(ctx context.Context, user string) (creatorv1.PackageList, error) {
	return ask[creatorv1.ForUser, creatorv1.PackageList](ctx, c, creatorv1.SubjPackages, creatorv1.ForUser{Caller: c.caller, User: user})
}

func (c *Client) PackageRenew(ctx context.Context, req creatorv1.PackageRef) (creatorv1.PackageOrder, error) {
	req.Caller = c.caller
	return ask[creatorv1.PackageRef, creatorv1.PackageOrder](ctx, c, creatorv1.SubjPackageRenew, req)
}

func (c *Client) PackageRenewal(ctx context.Context, req creatorv1.PackageRef, cancel bool) (creatorv1.Package, error) {
	req.Caller = c.caller
	subj := creatorv1.SubjPackageRenewalResume
	if cancel {
		subj = creatorv1.SubjPackageRenewalCancel
	}
	return ask[creatorv1.PackageRef, creatorv1.Package](ctx, c, subj, req)
}

func (c *Client) PackageBotCreate(ctx context.Context, req creatorv1.PackageBotRequest) (creatorv1.Purchase, error) {
	req.Caller = c.caller
	return ask[creatorv1.PackageBotRequest, creatorv1.Purchase](ctx, c, creatorv1.SubjPackageBotCreate, req)
}

func (c *Client) PackageBotRemove(ctx context.Context, req creatorv1.PackageBotRemoveRequest) (creatorv1.PackageBotRemoved, error) {
	req.Caller = c.caller
	return ask[creatorv1.PackageBotRemoveRequest, creatorv1.PackageBotRemoved](ctx, c, creatorv1.SubjPackageBotRemove, req)
}

func (c *Client) AdminPackagePlans(ctx context.Context) (creatorv1.PackagePlanList, error) {
	return ask[creatorv1.AdminRequest, creatorv1.PackagePlanList](ctx, c, creatorv1.SubjAdminPackagePlans, creatorv1.AdminRequest{Caller: c.caller})
}

func (c *Client) AdminPackagePlanCreate(ctx context.Context, req creatorv1.AdminPackagePlanCreate) (creatorv1.CatalogChange, error) {
	req.Caller = c.caller
	return ask[creatorv1.AdminPackagePlanCreate, creatorv1.CatalogChange](ctx, c, creatorv1.SubjAdminPackagePlanCreate, req)
}

func (c *Client) AdminUserPackages(ctx context.Context, user string) (creatorv1.PackageList, error) {
	return ask[creatorv1.AdminUserPackagesRequest, creatorv1.PackageList](ctx, c, creatorv1.SubjAdminUserPackages,
		creatorv1.AdminUserPackagesRequest{Caller: c.caller, User: user})
}
