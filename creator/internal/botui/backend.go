// Package botui is creatorbot's Telegram front end: what a customer sees and
// presses to buy, renew and look after the bots they rent. It holds no state
// of its own beyond short-lived conversation state in the botkit store and
// asks the creator daemon (and the wallet, for a balance) for everything else.
package botui

import (
	"context"
	"fmt"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
	walletv1 "github.com/mrjvadi/platform-contracts/wallet/v1"
	"github.com/mrjvadi/platform-sdk-go/natsx"
)

// Backend is what the bot asks of the platform. User is always the platform
// spelling "user:<telegram id>", built from the Telegram-authenticated sender.
type Backend interface {
	RecordStart(ctx context.Context, user string, profile creatorv1.TelegramProfile) error
	Catalog(ctx context.Context) (creatorv1.Catalog, error)
	Purchase(ctx context.Context, req creatorv1.PurchaseRequest) (creatorv1.Purchase, error)
	Purchases(ctx context.Context, user string) (creatorv1.PurchaseList, error)
	Instances(ctx context.Context, user string) (creatorv1.InstanceList, error)
	Instance(ctx context.Context, instance, user string) (creatorv1.Instance, error)
	Renew(ctx context.Context, req creatorv1.RenewRequest) (creatorv1.Purchase, error)
	RenewalCancel(ctx context.Context, user, instance string) (creatorv1.Instance, error)
	RenewalResume(ctx context.Context, user, instance string) (creatorv1.Instance, error)
	Balance(ctx context.Context, user string) (walletv1.BalanceReply, error)
}

// UserRef is the platform spelling of a Telegram id.
func UserRef(telegramID int64) string { return fmt.Sprintf("user:%d", telegramID) }

// NATSBackend is the Backend over NATS: one request per call, with this bot's
// service identity attached. creatorbot's NATS role may publish exactly the
// customer subjects of creator and wallet.balance (platform-nats/roles.go).
type NATSBackend struct {
	conn   *natsx.Conn
	caller creatorv1.Caller
	wallet walletv1.Caller
}

// NewNATSBackend builds the client; the connection signs with this service's own key (LAW-SECCLOSE-01).
func NewNATSBackend(conn *natsx.Conn, serviceID string) (*NATSBackend, error) {
	b := &NATSBackend{conn: conn,
		caller: creatorv1.Caller{ServiceID: serviceID},
		wallet: walletv1.Caller{ServiceID: serviceID}}
	if err := b.caller.Validate(); err != nil {
		return nil, err
	}
	if conn == nil {
		return nil, fmt.Errorf("botui: a NATS connection is required")
	}
	return b, nil
}

var _ Backend = (*NATSBackend)(nil)

func ask[Req, Res any](ctx context.Context, b *NATSBackend, subject string, req Req) (Res, error) {
	return natsx.Request[Req, Res](ctx, b.conn, subject, req)
}

func (b *NATSBackend) Catalog(ctx context.Context) (creatorv1.Catalog, error) {
	return ask[creatorv1.CatalogRequest, creatorv1.Catalog](ctx, b, creatorv1.SubjCatalog, creatorv1.CatalogRequest{Caller: b.caller})
}

func (b *NATSBackend) Purchase(ctx context.Context, req creatorv1.PurchaseRequest) (creatorv1.Purchase, error) {
	req.Caller = b.caller
	if err := req.Validate(); err != nil {
		return creatorv1.Purchase{}, err
	}
	return ask[creatorv1.PurchaseRequest, creatorv1.Purchase](ctx, b, creatorv1.SubjPurchase, req)
}

func (b *NATSBackend) Purchases(ctx context.Context, user string) (creatorv1.PurchaseList, error) {
	return ask[creatorv1.ForUser, creatorv1.PurchaseList](ctx, b, creatorv1.SubjPurchases, creatorv1.ForUser{Caller: b.caller, User: user})
}

func (b *NATSBackend) Instances(ctx context.Context, user string) (creatorv1.InstanceList, error) {
	return ask[creatorv1.ForUser, creatorv1.InstanceList](ctx, b, creatorv1.SubjInstances, creatorv1.ForUser{Caller: b.caller, User: user})
}

func (b *NATSBackend) Instance(ctx context.Context, instance, user string) (creatorv1.Instance, error) {
	if user == "" {
		// An empty user is the operator's form of this request: the daemon
		// then answers for any owner. This bot never asks that way.
		return creatorv1.Instance{}, fmt.Errorf("botui: user is required")
	}
	return ask[creatorv1.InstanceRequest, creatorv1.Instance](ctx, b, creatorv1.SubjInstance,
		creatorv1.InstanceRequest{Caller: b.caller, Instance: instance, User: user})
}

func (b *NATSBackend) Renew(ctx context.Context, req creatorv1.RenewRequest) (creatorv1.Purchase, error) {
	req.Caller = b.caller
	if err := req.Validate(); err != nil {
		return creatorv1.Purchase{}, err
	}
	return ask[creatorv1.RenewRequest, creatorv1.Purchase](ctx, b, creatorv1.SubjRenew, req)
}

func (b *NATSBackend) renewal(ctx context.Context, subject, user, instance string) (creatorv1.Instance, error) {
	req := creatorv1.RenewalRequest{Caller: b.caller, User: user, Instance: instance}
	if err := req.Validate(); err != nil {
		return creatorv1.Instance{}, err
	}
	return ask[creatorv1.RenewalRequest, creatorv1.Instance](ctx, b, subject, req)
}

func (b *NATSBackend) RenewalCancel(ctx context.Context, user, instance string) (creatorv1.Instance, error) {
	return b.renewal(ctx, creatorv1.SubjRenewalCancel, user, instance)
}

func (b *NATSBackend) RenewalResume(ctx context.Context, user, instance string) (creatorv1.Instance, error) {
	return b.renewal(ctx, creatorv1.SubjRenewalResume, user, instance)
}

func (b *NATSBackend) Balance(ctx context.Context, user string) (walletv1.BalanceReply, error) {
	id := ""
	for i := 0; i < len(user); i++ {
		if user[i] == ':' {
			id = user[i+1:]
			break
		}
	}
	req := walletv1.BalanceRequest{Caller: b.wallet, Party: walletv1.Party{Kind: walletv1.PartyUser, ID: id}}
	if err := req.Validate(); err != nil {
		return walletv1.BalanceReply{}, err
	}
	return natsx.Request[walletv1.BalanceRequest, walletv1.BalanceReply](ctx, b.conn, walletv1.SubjBalance, req)
}

func (b *NATSBackend) RecordStart(ctx context.Context, user string, profile creatorv1.TelegramProfile) error {
	_, err := ask[creatorv1.UserStartRequest, creatorv1.UserStarted](ctx, b, creatorv1.SubjUserStart,
		creatorv1.UserStartRequest{Caller: b.caller, User: user, TelegramProfile: profile})
	return err
}
