// Package platform is aigate's view of the two services it depends on: creator,
// which knows who owns a bot, and wallet, which holds the money. Each is a
// request over their published contract.
package platform

import (
	"context"
	"errors"
	"strings"
	"time"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
	moneyv1 "github.com/mrjvadi/platform-contracts/money/v1"
	walletv1 "github.com/mrjvadi/platform-contracts/wallet/v1"
	"github.com/mrjvadi/platform-sdk-go/natsx"
)

var (
	// ErrInsufficient — the wallet says the owner cannot cover the amount.
	ErrInsufficient = errors.New("platform: insufficient funds")
	// ErrNotOwned — creator has no such instance for this user.
	ErrNotOwned = errors.New("platform: no such instance")
)

const (
	askTimeout     = 3 * time.Second
	commandTimeout = 5 * time.Second
)

// Instance is what creator says about a bot.
type Instance struct {
	// Owner is "user:<telegram id>".
	Owner   string
	Running bool
}

// Creator asks creator about instances.
type Creator struct {
	Conn   *natsx.Conn
	Caller creatorv1.Caller
}

// Instance reads a bot's owner. With user set, creator answers only if that
// user owns it.
func (c Creator) Instance(ctx context.Context, id, user string) (Instance, error) {
	ctx, cancel := context.WithTimeout(ctx, askTimeout)
	defer cancel()
	res, err := natsx.Request[creatorv1.InstanceRequest, creatorv1.Instance](ctx, c.Conn, creatorv1.SubjInstance,
		creatorv1.InstanceRequest{Caller: c.Caller, Instance: id, User: user})
	if errorsv1.CodeOf(err) == errorsv1.CodeNotFound {
		return Instance{}, ErrNotOwned
	}
	if err != nil {
		return Instance{}, err
	}
	if !strings.HasPrefix(res.User, walletv1.PartyUser+":") || (user != "" && res.User != user) {
		return Instance{}, ErrNotOwned
	}
	return Instance{Owner: res.User, Running: res.Desired == "running"}, nil
}

// Wallet moves a payer's money through holds. Every command is idempotent: the
// keys come from the hold id.
type Wallet struct {
	Conn   *natsx.Conn
	Caller walletv1.Caller
	// Revenue is the party captures go to, "system:revenue".
	Revenue string
}

// party turns "user:42" into the wallet's party.
func party(p string) walletv1.Party {
	kind, id, _ := strings.Cut(p, ":")
	return walletv1.Party{Kind: kind, ID: id}
}

func ton(nano int64) (moneyv1.Positive, error) { return moneyv1.NewPositive(moneyv1.AssetTON, nano) }

// Hold reserves nano-TON of the payer under id.
func (w Wallet) Hold(ctx context.Context, id, payer string, nano int64) error {
	amount, err := ton(nano)
	if err != nil {
		return err
	}
	return w.command(ctx, walletv1.SubjHold, walletv1.HoldRequest{Caller: w.Caller, IdempotencyKey: id + ":hold",
		HoldID: id, Party: party(payer), Amount: amount, Reason: "ai usage"})
}

// Capture takes nano-TON from the hold; the rest returns to the payer.
func (w Wallet) Capture(ctx context.Context, id string, nano int64) error {
	amount, err := ton(nano)
	if err != nil {
		return err
	}
	return w.command(ctx, walletv1.SubjCapture, walletv1.CaptureRequest{Caller: w.Caller, IdempotencyKey: id + ":capture",
		HoldID: id, Destination: party(w.Revenue), Amount: amount})
}

// Release returns a whole hold. A hold the wallet never heard of is fine.
func (w Wallet) Release(ctx context.Context, id string) error {
	err := w.command(ctx, walletv1.SubjRelease, walletv1.ReleaseRequest{Caller: w.Caller,
		IdempotencyKey: id + ":release", HoldID: id})
	if errorsv1.Reason(err) == walletv1.ReasonHoldNotFound {
		return nil
	}
	return err
}

func (w Wallet) command(ctx context.Context, subject string, req any) error {
	ctx, cancel := context.WithTimeout(ctx, commandTimeout)
	defer cancel()
	_, err := natsx.Request[any, walletv1.HoldReply](ctx, w.Conn, subject, req)
	if errorsv1.Reason(err) == walletv1.ReasonInsufficientFunds {
		return ErrInsufficient
	}
	return err
}

// Balance is the payer's TON balance in nano.
func (w Wallet) Balance(ctx context.Context, payer string) (int64, error) {
	ctx, cancel := context.WithTimeout(ctx, askTimeout)
	defer cancel()
	res, err := natsx.Request[walletv1.BalanceRequest, walletv1.BalanceReply](ctx, w.Conn, walletv1.SubjBalance,
		walletv1.BalanceRequest{Caller: w.Caller, Party: party(payer)})
	if err != nil {
		return 0, err
	}
	for _, a := range res.PerAsset {
		if a.Asset() == moneyv1.AssetTON {
			return a.Minor(), nil
		}
	}
	return 0, nil
}
