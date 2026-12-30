// Package console is the hub's view of creator and the wallet, over NATS.
//
// Every method is one request on one contract subject with the hub's own
// caller identity attached. The hub decides who the person is (its Telegram
// session) and passes that as "user:<id>"; creator decides everything else.
// Nothing here caches: what a person sees is what creator holds right now.
//
// The interface is declared here for the hub to consume and for its tests to
// fake, so the hub's HTTP layer can be tested without a broker.
package console

import (
	"context"
	"fmt"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
	walletv1 "github.com/mrjvadi/platform-contracts/wallet/v1"
	"github.com/mrjvadi/platform-sdk-go/natsx"
)

// Console is what the hub asks of the platform.
type Console interface {
	Catalog(ctx context.Context) (creatorv1.Catalog, error)
	Purchase(ctx context.Context, req creatorv1.PurchaseRequest) (creatorv1.Purchase, error)
	Purchases(ctx context.Context, user string) (creatorv1.PurchaseList, error)
	Instances(ctx context.Context, user string) (creatorv1.InstanceList, error)
	Instance(ctx context.Context, instance, user string) (creatorv1.Instance, error)
	Renew(ctx context.Context, req creatorv1.RenewRequest) (creatorv1.Purchase, error)
	Topup(ctx context.Context, req creatorv1.TopupRequest) (creatorv1.Topup, error)
	Topups(ctx context.Context, user string) (creatorv1.TopupList, error)
	Balance(ctx context.Context, user string) (walletv1.BalanceReply, error)

	Domains(ctx context.Context, instance, user string) (creatorv1.DomainList, error)
	DomainAdd(ctx context.Context, user, instance, host string) (creatorv1.Domain, error)
	DomainVerify(ctx context.Context, user, instance, host string) (creatorv1.Domain, error)
	DomainRemove(ctx context.Context, user, instance, host string) (creatorv1.Domain, error)
	DomainMain(ctx context.Context, user, instance, host string) (creatorv1.Domain, error)

	AdminStats(ctx context.Context) (creatorv1.Stats, error)
	AdminInstances(ctx context.Context, limit, offset int) (creatorv1.InstanceList, error)
	AdminPurchases(ctx context.Context, limit, offset int) (creatorv1.PurchaseList, error)
	AdminServers(ctx context.Context) (creatorv1.ServerList, error)
	AdminServerPlacement(ctx context.Context, req creatorv1.SetServerPlacement) (creatorv1.ServerPlacement, error)
	AdminTopups(ctx context.Context, pendingOnly bool) (creatorv1.TopupList, error)
	AdminTopupDecide(ctx context.Context, id int64, approve bool, by, note string) (creatorv1.Topup, error)
	AdminSlots(ctx context.Context, instance string, slots int) (creatorv1.Instance, error)
}

// Client is the NATS implementation.
type Client struct {
	conn   *natsx.Conn
	caller creatorv1.Caller
	wallet walletv1.Caller
}

// New builds a client. The key is derived from the platform's master secret
// the same way every service derives its own.
func New(conn *natsx.Conn, serviceID, serviceKey string) (*Client, error) {
	c := &Client{conn: conn,
		caller: creatorv1.Caller{ServiceID: serviceID, ServiceKey: serviceKey},
		wallet: walletv1.Caller{ServiceID: serviceID, ServiceKey: serviceKey}}
	if err := c.caller.Validate(); err != nil {
		return nil, fmt.Errorf("console: %w", err)
	}
	if conn == nil {
		return nil, fmt.Errorf("console: a connection is required")
	}
	return c, nil
}

var _ Console = (*Client)(nil)

// User is the platform spelling of a Telegram id.
func User(telegramID int64) string { return fmt.Sprintf("user:%d", telegramID) }

func ask[Req, Res any](ctx context.Context, c *Client, subject string, req Req) (Res, error) {
	return natsx.Request[Req, Res](ctx, c.conn, subject, req)
}

func (c *Client) Catalog(ctx context.Context) (creatorv1.Catalog, error) {
	return ask[creatorv1.CatalogRequest, creatorv1.Catalog](ctx, c, creatorv1.SubjCatalog, creatorv1.CatalogRequest{Caller: c.caller})
}

func (c *Client) Purchase(ctx context.Context, req creatorv1.PurchaseRequest) (creatorv1.Purchase, error) {
	req.Caller = c.caller
	if err := req.Validate(); err != nil {
		return creatorv1.Purchase{}, err
	}
	return ask[creatorv1.PurchaseRequest, creatorv1.Purchase](ctx, c, creatorv1.SubjPurchase, req)
}

func (c *Client) Purchases(ctx context.Context, user string) (creatorv1.PurchaseList, error) {
	return ask[creatorv1.ForUser, creatorv1.PurchaseList](ctx, c, creatorv1.SubjPurchases, creatorv1.ForUser{Caller: c.caller, User: user})
}

func (c *Client) Instances(ctx context.Context, user string) (creatorv1.InstanceList, error) {
	return ask[creatorv1.ForUser, creatorv1.InstanceList](ctx, c, creatorv1.SubjInstances, creatorv1.ForUser{Caller: c.caller, User: user})
}

func (c *Client) Instance(ctx context.Context, instance, user string) (creatorv1.Instance, error) {
	return ask[creatorv1.InstanceRequest, creatorv1.Instance](ctx, c, creatorv1.SubjInstance, creatorv1.InstanceRequest{Caller: c.caller, Instance: instance, User: user})
}

func (c *Client) Renew(ctx context.Context, req creatorv1.RenewRequest) (creatorv1.Purchase, error) {
	req.Caller = c.caller
	if err := req.Validate(); err != nil {
		return creatorv1.Purchase{}, err
	}
	return ask[creatorv1.RenewRequest, creatorv1.Purchase](ctx, c, creatorv1.SubjRenew, req)
}

func (c *Client) Topup(ctx context.Context, req creatorv1.TopupRequest) (creatorv1.Topup, error) {
	req.Caller = c.caller
	if err := req.Validate(); err != nil {
		return creatorv1.Topup{}, err
	}
	return ask[creatorv1.TopupRequest, creatorv1.Topup](ctx, c, creatorv1.SubjTopup, req)
}

func (c *Client) Topups(ctx context.Context, user string) (creatorv1.TopupList, error) {
	return ask[creatorv1.ForUser, creatorv1.TopupList](ctx, c, creatorv1.SubjTopups, creatorv1.ForUser{Caller: c.caller, User: user})
}

func (c *Client) Balance(ctx context.Context, user string) (walletv1.BalanceReply, error) {
	_, id, _ := cut(user)
	req := walletv1.BalanceRequest{Caller: c.wallet, Party: walletv1.Party{Kind: walletv1.PartyUser, ID: id}}
	if err := req.Validate(); err != nil {
		return walletv1.BalanceReply{}, err
	}
	return natsx.Request[walletv1.BalanceRequest, walletv1.BalanceReply](ctx, c.conn, walletv1.SubjBalance, req)
}

func (c *Client) Domains(ctx context.Context, instance, user string) (creatorv1.DomainList, error) {
	return ask[creatorv1.InstanceRequest, creatorv1.DomainList](ctx, c, creatorv1.SubjDomains, creatorv1.InstanceRequest{Caller: c.caller, Instance: instance, User: user})
}

func (c *Client) domain(ctx context.Context, subject, user, instance, host string) (creatorv1.Domain, error) {
	req := creatorv1.DomainRequest{Caller: c.caller, User: user, Instance: instance, Host: host}
	if err := req.Validate(); err != nil {
		return creatorv1.Domain{}, err
	}
	return ask[creatorv1.DomainRequest, creatorv1.Domain](ctx, c, subject, req)
}

func (c *Client) DomainAdd(ctx context.Context, user, instance, host string) (creatorv1.Domain, error) {
	return c.domain(ctx, creatorv1.SubjDomainAdd, user, instance, host)
}

func (c *Client) DomainVerify(ctx context.Context, user, instance, host string) (creatorv1.Domain, error) {
	return c.domain(ctx, creatorv1.SubjDomainVerify, user, instance, host)
}

func (c *Client) DomainMain(ctx context.Context, user, instance, host string) (creatorv1.Domain, error) {
	return c.domain(ctx, creatorv1.SubjDomainMain, user, instance, host)
}

func (c *Client) DomainRemove(ctx context.Context, user, instance, host string) (creatorv1.Domain, error) {
	return c.domain(ctx, creatorv1.SubjDomainRemove, user, instance, host)
}

func (c *Client) AdminStats(ctx context.Context) (creatorv1.Stats, error) {
	return ask[creatorv1.AdminRequest, creatorv1.Stats](ctx, c, creatorv1.SubjAdminStats, creatorv1.AdminRequest{Caller: c.caller})
}

func (c *Client) AdminInstances(ctx context.Context, limit, offset int) (creatorv1.InstanceList, error) {
	return ask[creatorv1.Page, creatorv1.InstanceList](ctx, c, creatorv1.SubjAdminInstances, creatorv1.Page{Caller: c.caller, Limit: limit, Offset: offset})
}

func (c *Client) AdminPurchases(ctx context.Context, limit, offset int) (creatorv1.PurchaseList, error) {
	return ask[creatorv1.Page, creatorv1.PurchaseList](ctx, c, creatorv1.SubjAdminPurchases, creatorv1.Page{Caller: c.caller, Limit: limit, Offset: offset})
}

func (c *Client) AdminServers(ctx context.Context) (creatorv1.ServerList, error) {
	return ask[creatorv1.AdminRequest, creatorv1.ServerList](ctx, c, creatorv1.SubjAdminServers, creatorv1.AdminRequest{Caller: c.caller})
}

func (c *Client) AdminTopups(ctx context.Context, pendingOnly bool) (creatorv1.TopupList, error) {
	return ask[creatorv1.TopupsRequest, creatorv1.TopupList](ctx, c, creatorv1.SubjAdminTopups, creatorv1.TopupsRequest{Caller: c.caller, PendingOnly: pendingOnly})
}

func (c *Client) AdminTopupDecide(ctx context.Context, id int64, approve bool, by, note string) (creatorv1.Topup, error) {
	return ask[creatorv1.DecideTopup, creatorv1.Topup](ctx, c, creatorv1.SubjAdminTopupDecide, creatorv1.DecideTopup{Caller: c.caller, ID: id, Approve: approve, By: by, Note: note})
}

func (c *Client) AdminSlots(ctx context.Context, instance string, slots int) (creatorv1.Instance, error) {
	return ask[creatorv1.SetSlots, creatorv1.Instance](ctx, c, creatorv1.SubjAdminSlots, creatorv1.SetSlots{Caller: c.caller, Instance: instance, Slots: slots})
}

func cut(s string) (kind, id string, ok bool) {
	for i := 0; i < len(s); i++ {
		if s[i] == ':' {
			return s[:i], s[i+1:], true
		}
	}
	return "", s, false
}

func (c *Client) AdminServerPlacement(ctx context.Context, req creatorv1.SetServerPlacement) (creatorv1.ServerPlacement, error) {
	req.Caller = c.caller
	return ask[creatorv1.SetServerPlacement, creatorv1.ServerPlacement](ctx, c, creatorv1.SubjAdminServerPlacement, req)
}
