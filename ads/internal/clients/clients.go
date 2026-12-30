// Package clients is the ads service's view of the other services, over
// NATS: creator (whose bot is this, on what plan), the wallet (pay the
// renter, keep the fee) and the member-bot (is this person still in that
// chat). Each is an interface here so the service can be tested without
// a broker, and a thin NATS implementation.
package clients

import (
	"context"
	"fmt"
	"time"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
	memberv1 "github.com/mrjvadi/platform-contracts/member/v1"
	moneyv1 "github.com/mrjvadi/platform-contracts/money/v1"
	walletv1 "github.com/mrjvadi/platform-contracts/wallet/v1"
	"github.com/mrjvadi/platform-sdk-go/natsx"
)

// Creator answers who owns a bot and what plan it is on.
type Creator interface {
	Instance(ctx context.Context, instance string) (creatorv1.Instance, error)
}

// Wallet moves money, keyed, and says what a party holds.
type Wallet interface {
	Transfer(ctx context.Context, key, from, to string, amount moneyv1.Positive, reason string) error
	Balance(ctx context.Context, party string) (walletv1.BalanceReply, error)
}

// Member says whether a person is in a chat the member-bot watches.
type Member interface {
	IsMember(ctx context.Context, chatID, telegramID int64) (bool, error)
	// IsMemberSince asks for an answer Telegram gave no earlier than since.
	IsMemberSince(ctx context.Context, chatID, telegramID int64, since time.Time) (bool, error)
}

// NATS is all three over one connection.
type NATS struct {
	conn      *natsx.Conn
	serviceID string
	key       string
}

// New builds the clients.
func New(conn *natsx.Conn, serviceID, serviceKey string) (*NATS, error) {
	if conn == nil || serviceID == "" || serviceKey == "" {
		return nil, fmt.Errorf("clients: a connection, service id and key are required")
	}
	return &NATS{conn: conn, serviceID: serviceID, key: serviceKey}, nil
}

// Instance asks creator, as an operator: the ads service must be listed in
// creator's OPERATOR_SERVICES, because it asks about bots it does not own.
func (n *NATS) Instance(ctx context.Context, instance string) (creatorv1.Instance, error) {
	return natsx.Request[creatorv1.InstanceRequest, creatorv1.Instance](ctx, n.conn, creatorv1.SubjInstance,
		creatorv1.InstanceRequest{Caller: creatorv1.Caller{ServiceID: n.serviceID, ServiceKey: n.key}, Instance: instance})
}

// Transfer pays.
func (n *NATS) Transfer(ctx context.Context, key, from, to string, amount moneyv1.Positive, reason string) error {
	fromP, err := party(from)
	if err != nil {
		return err
	}
	toP, err := party(to)
	if err != nil {
		return err
	}
	req := walletv1.TransferRequest{
		Caller: walletv1.Caller{ServiceID: n.serviceID, ServiceKey: n.key}, IdempotencyKey: key,
		From: fromP, To: toP, Amount: amount, Reason: reason,
	}
	if err := req.Validate(); err != nil {
		return fmt.Errorf("clients: transfer: %w", err)
	}
	_, err = natsx.Request[walletv1.TransferRequest, walletv1.PayReply](ctx, n.conn, walletv1.SubjTransfer, req)
	return err
}

// Balance asks the wallet what a party holds.
func (n *NATS) Balance(ctx context.Context, who string) (walletv1.BalanceReply, error) {
	p, err := party(who)
	if err != nil {
		return walletv1.BalanceReply{}, err
	}
	return natsx.Request[walletv1.BalanceRequest, walletv1.BalanceReply](ctx, n.conn, walletv1.SubjBalance,
		walletv1.BalanceRequest{Caller: walletv1.Caller{ServiceID: n.serviceID, ServiceKey: n.key}, Party: p})
}

// IsMember asks the member-bot. An unverifiable answer is an error: the
// caller keeps the last known state rather than guessing.
func (n *NATS) IsMember(ctx context.Context, chatID, telegramID int64) (bool, error) {
	return n.IsMemberSince(ctx, chatID, telegramID, time.Time{})
}

// clockSlack is the difference allowed between the member-bot's clock and ours.
const clockSlack = 30 * time.Second

// IsMemberSince refuses an answer from a cache older than since: a member-bot
// that does not know NotBefore is asked again until its cache has run out.
func (n *NATS) IsMemberSince(ctx context.Context, chatID, telegramID int64, since time.Time) (bool, error) {
	req := memberv1.CheckRequest{Caller: n.serviceID, ChatID: chatID, TelegramID: telegramID}
	if !since.IsZero() {
		req.NotBefore = &since
	}
	reply, err := natsx.Request[memberv1.CheckRequest, memberv1.CheckReply](ctx, n.conn, memberv1.SubjCheck, req)
	if err != nil {
		return false, err
	}
	if reply.Unverifiable {
		return false, fmt.Errorf("clients: membership of %d in %d could not be verified", telegramID, chatID)
	}
	if !since.IsZero() && reply.CheckedAt.Before(since.Add(-clockSlack)) {
		return false, fmt.Errorf("clients: the answer about %d in %d is older than %s", telegramID, chatID, since.Format(time.RFC3339))
	}
	return reply.Member, nil
}

func party(s string) (walletv1.Party, error) {
	for i := 0; i < len(s); i++ {
		if s[i] == ':' {
			p := walletv1.Party{Kind: s[:i], ID: s[i+1:]}
			return p, p.Validate()
		}
	}
	return walletv1.Party{}, fmt.Errorf("clients: party %q must be kind:id", s)
}
