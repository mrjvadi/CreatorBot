package console

import (
	"context"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
)

// AdminQuery is what the operator's lists accept beyond a page: a free-text
// match and one state. The hub validates and clamps it before it gets here.
type AdminQuery struct {
	Limit, Offset int
	Query, Status string
	Server        string
	PendingOnly   bool
}

// AdminLister is the searchable, filterable form of the operator lists. A
// Console that also implements it gets search and filters; one that does not
// is served the plain paged lists (the hub falls back).
type AdminLister interface {
	AdminInstancesQ(ctx context.Context, q AdminQuery) (creatorv1.InstanceList, error)
	AdminPurchasesQ(ctx context.Context, q AdminQuery) (creatorv1.PurchaseList, error)
	AdminTopupsQ(ctx context.Context, q AdminQuery) (creatorv1.TopupList, error)
}

func (c *Client) AdminInstancesQ(ctx context.Context, q AdminQuery) (creatorv1.InstanceList, error) {
	return ask[creatorv1.Page, creatorv1.InstanceList](ctx, c, creatorv1.SubjAdminInstances,
		creatorv1.Page{Caller: c.caller, Limit: q.Limit, Offset: q.Offset, Query: q.Query, Status: q.Status, Server: q.Server})
}

func (c *Client) AdminPurchasesQ(ctx context.Context, q AdminQuery) (creatorv1.PurchaseList, error) {
	return ask[creatorv1.Page, creatorv1.PurchaseList](ctx, c, creatorv1.SubjAdminPurchases,
		creatorv1.Page{Caller: c.caller, Limit: q.Limit, Offset: q.Offset, Query: q.Query, Status: q.Status})
}

func (c *Client) AdminTopupsQ(ctx context.Context, q AdminQuery) (creatorv1.TopupList, error) {
	return ask[creatorv1.TopupsRequest, creatorv1.TopupList](ctx, c, creatorv1.SubjAdminTopups,
		creatorv1.TopupsRequest{Caller: c.caller, PendingOnly: q.PendingOnly, Limit: q.Limit, Offset: q.Offset, Query: q.Query})
}

// DepositQuery asks for the TON deposits the watcher looked at.
type DepositQuery struct {
	Limit, Offset int
	Query         string
	Outcome       string // an outcome, "not_credited", or "" for all
}

// DepositLister is the operator's TON deposit list. Optional like AdminLister:
// a Console without it answers the route with 501.
type DepositLister interface {
	AdminDeposits(ctx context.Context, q DepositQuery) (creatorv1.DepositList, error)
}

func (c *Client) AdminDeposits(ctx context.Context, q DepositQuery) (creatorv1.DepositList, error) {
	return ask[creatorv1.DepositsRequest, creatorv1.DepositList](ctx, c, creatorv1.SubjAdminDeposits,
		creatorv1.DepositsRequest{Caller: c.caller, Outcome: q.Outcome, Query: q.Query, Limit: q.Limit, Offset: q.Offset})
}
