package botui

import (
	"context"
	"fmt"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
	moneyv1 "github.com/mrjvadi/platform-contracts/money/v1"
	walletv1 "github.com/mrjvadi/platform-contracts/wallet/v1"
	"github.com/mrjvadi/platform-sdk-go/natsx"
)

// Backend is everything the bot asks of the platform. It is the whole
// capability surface of walletbot: the subjects in platform-nats/roles.go
// walletbot() and nothing else. Every method acts for one Telegram user, whom
// the caller (the UI) takes from the authenticated update, never from input.
type Backend interface {
	RecordStart(ctx context.Context, user int64, profile creatorv1.TelegramProfile) error
	Balance(ctx context.Context, user int64) (walletv1.BalanceReply, error)
	Statement(ctx context.Context, user, before int64, limit int) (walletv1.StatementReply, error)
	Limits(ctx context.Context, user int64) (walletv1.LimitsReply, error)
	NoticesClaim(ctx context.Context, limit int) (walletv1.NoticesClaimReply, error)
	NoticeAck(ctx context.Context, id int64, outcome string) (walletv1.NoticeAckReply, error)
	P2P(ctx context.Context, key string, from, to int64, amount moneyv1.Positive) (walletv1.P2PReply, error)
	WithdrawRequest(ctx context.Context, key string, user int64, amount moneyv1.Positive, address, memo string) (walletv1.WithdrawReply, error)
	Withdrawals(ctx context.Context, user, before int64, limit int) (walletv1.WithdrawalList, error)
	WithdrawCancel(ctx context.Context, key string, user, id int64) (walletv1.WithdrawReply, error)
	Topup(ctx context.Context, user int64, amount moneyv1.Positive) (creatorv1.Topup, error)
	Topups(ctx context.Context, user int64) (creatorv1.TopupList, error)
}

// NATS is the Backend over the bus.
type NATS struct {
	conn    *natsx.Conn
	wallet  walletv1.Caller
	creator creatorv1.Caller
}

// NewNATS builds the client. serviceKey is derived from the platform master
// identity by the caller (LAW-SECCLOSE-01); no secret is held here.
func NewNATS(conn *natsx.Conn, serviceID string) (*NATS, error) {
	if conn == nil {
		return nil, fmt.Errorf("botui: a NATS connection is required")
	}
	n := &NATS{conn: conn,
		wallet:  walletv1.Caller{ServiceID: serviceID},
		creator: creatorv1.Caller{ServiceID: serviceID}}
	if err := n.wallet.Validate(); err != nil {
		return nil, err
	}
	return n, nil
}

var _ Backend = (*NATS)(nil)

func userParty(id int64) walletv1.Party {
	return walletv1.Party{Kind: walletv1.PartyUser, ID: fmt.Sprintf("%d", id)}
}

func (n *NATS) RecordStart(ctx context.Context, user int64, profile creatorv1.TelegramProfile) error {
	party := userParty(user)
	if _, err := natsx.Request[walletv1.BalanceRequest, struct{}](ctx, n.conn, walletv1.SubjOpen,
		walletv1.BalanceRequest{Caller: n.wallet, Party: party}); err != nil {
		return err
	}
	_, err := natsx.Request[creatorv1.UserStartRequest, creatorv1.UserStarted](ctx, n.conn, creatorv1.SubjUserStart,
		creatorv1.UserStartRequest{Caller: n.creator, User: "user:" + party.ID, TelegramProfile: profile})
	return err
}

func (n *NATS) Balance(ctx context.Context, user int64) (walletv1.BalanceReply, error) {
	return natsx.Request[walletv1.BalanceRequest, walletv1.BalanceReply](ctx, n.conn, walletv1.SubjBalance,
		walletv1.BalanceRequest{Caller: n.wallet, Party: userParty(user)})
}

func (n *NATS) Statement(ctx context.Context, user, before int64, limit int) (walletv1.StatementReply, error) {
	return natsx.Request[walletv1.StatementRequest, walletv1.StatementReply](ctx, n.conn, walletv1.SubjStatement,
		walletv1.StatementRequest{Caller: n.wallet, TelegramID: user, Limit: limit, Before: before})
}

// Limits asks walletd what it enforces; with a user it also returns that
// user's remaining daily transfer allowance.
func (n *NATS) Limits(ctx context.Context, user int64) (walletv1.LimitsReply, error) {
	return natsx.Request[walletv1.LimitsRequest, walletv1.LimitsReply](ctx, n.conn, walletv1.SubjLimits,
		walletv1.LimitsRequest{Caller: n.wallet, TelegramID: user})
}

func (n *NATS) P2P(ctx context.Context, key string, from, to int64, amount moneyv1.Positive) (walletv1.P2PReply, error) {
	return natsx.Request[walletv1.P2PRequest, walletv1.P2PReply](ctx, n.conn, walletv1.SubjP2P,
		walletv1.P2PRequest{Caller: n.wallet, IdempotencyKey: key, FromTelegramID: from, ToTelegramID: to,
			Asset: amount.Asset(), Amount: amount})
}

func (n *NATS) WithdrawRequest(ctx context.Context, key string, user int64, amount moneyv1.Positive, address, memo string) (walletv1.WithdrawReply, error) {
	return natsx.Request[walletv1.WithdrawRequest, walletv1.WithdrawReply](ctx, n.conn, walletv1.SubjWithdrawRequest,
		walletv1.WithdrawRequest{Caller: n.wallet, IdempotencyKey: key, TelegramID: user, Amount: amount, Address: address, Memo: memo})
}

func (n *NATS) Withdrawals(ctx context.Context, user, before int64, limit int) (walletv1.WithdrawalList, error) {
	return natsx.Request[walletv1.WithdrawalsRequest, walletv1.WithdrawalList](ctx, n.conn, walletv1.SubjWithdrawals,
		walletv1.WithdrawalsRequest{Caller: n.wallet, TelegramID: user, Limit: limit, Before: before})
}

func (n *NATS) WithdrawCancel(ctx context.Context, key string, user, id int64) (walletv1.WithdrawReply, error) {
	return natsx.Request[walletv1.WithdrawCancelRequest, walletv1.WithdrawReply](ctx, n.conn, walletv1.SubjWithdrawCancel,
		walletv1.WithdrawCancelRequest{Caller: n.wallet, IdempotencyKey: key, TelegramID: user, ID: id})
}

func (n *NATS) Topup(ctx context.Context, user int64, amount moneyv1.Positive) (creatorv1.Topup, error) {
	req := creatorv1.TopupRequest{Caller: n.creator, User: fmt.Sprintf("user:%d", user),
		Amount: creatorv1.Money{Asset: string(amount.Asset()), Minor: amount.Minor()}, Method: "crypto"}
	if err := req.Validate(); err != nil {
		return creatorv1.Topup{}, err
	}
	return natsx.Request[creatorv1.TopupRequest, creatorv1.Topup](ctx, n.conn, creatorv1.SubjTopup, req)
}

func (n *NATS) Topups(ctx context.Context, user int64) (creatorv1.TopupList, error) {
	return natsx.Request[creatorv1.ForUser, creatorv1.TopupList](ctx, n.conn, creatorv1.SubjTopups,
		creatorv1.ForUser{Caller: n.creator, User: fmt.Sprintf("user:%d", user)})
}

// NoticesClaim leases the user notices walletd owes (a withdrawal was sent or
// rejected). Delivery is at-least-once.
func (n *NATS) NoticesClaim(ctx context.Context, limit int) (walletv1.NoticesClaimReply, error) {
	return natsx.Request[walletv1.NoticesClaimRequest, walletv1.NoticesClaimReply](ctx, n.conn, walletv1.SubjNoticesClaim,
		walletv1.NoticesClaimRequest{Caller: n.wallet, Limit: limit})
}

// NoticeAck settles one notice: delivered, retry or dead.
func (n *NATS) NoticeAck(ctx context.Context, id int64, outcome string) (walletv1.NoticeAckReply, error) {
	return natsx.Request[walletv1.NoticeAckRequest, walletv1.NoticeAckReply](ctx, n.conn, walletv1.SubjNoticesAck,
		walletv1.NoticeAckRequest{Caller: n.wallet, ID: id, Outcome: outcome})
}
