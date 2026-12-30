// Package payclient is creator's wallet, over NATS.
//
// It implements purchase.Wallet — an interface creator declared for itself, in
// creator's vocabulary. Neither module imports the other: both speak
// platform-contracts. That is what keeps the wallet from having to export a
// type shaped around creator's saga, and creator from having to know what a
// ledger entry is (PC-01, CB-02).
//
// # The two things this package is actually for
//
// Turning a refusal into the right kind of error. A buyer who cannot cover a
// price is not a failure of the system — it is one of the normal outcomes of
// asking to buy something, and the saga turns it into a refused purchase and
// tells the buyer. A wallet that is down is a different thing entirely, and the
// saga must leave the purchase alone and try again later. The wallet
// distinguishes them with a stable reason on the error (walletv1.Reason*), and
// this package is where that becomes purchase.ErrInsufficientFunds. Nothing
// here matches on message text.
//
// Naming a party. creator's interface speaks in plain strings because that is
// all the saga knows; the wallet speaks in kind/id pairs so that it is not tied
// to Telegram. The translation happens here, at the boundary, and it refuses
// anything it cannot name rather than guessing.
package payclient

import (
	"context"
	"errors"
	"fmt"
	"strings"

	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
	moneyv1 "github.com/mrjvadi/platform-contracts/money/v1"
	walletv1 "github.com/mrjvadi/platform-contracts/wallet/v1"
	"github.com/mrjvadi/platform-sdk-go/natsx"

	"github.com/mrjvadi/creator/internal/purchase"
)

// ErrHoldSettled reports a hold that was already captured or released.
//
// It is a separate error from a plain failure because it is usually not one: a
// saga re-running a step it already finished will see it, and should carry on.
// It is only alarming when the saga believes it is settling the hold for the
// first time.
var ErrHoldSettled = errors.New("payclient: the hold has already been settled")

// ErrHoldNotFound reports a reservation the wallet does not have.
var ErrHoldNotFound = errors.New("payclient: no such hold")

// Client talks to the wallet.
type Client struct {
	conn   *natsx.Conn
	caller walletv1.Caller
}

// New builds a client.
//
// The service key is required and not defaulted. NATS has no per-subject
// authorization in this deployment (G-31), so this key is the only thing
// standing between a NATS client and the ability to move balances; a client
// that started up without one and discovered it at the first payment would be
// finding out at the worst possible moment (G-32).
func New(conn *natsx.Conn, serviceID, serviceKey string) (*Client, error) {
	caller := walletv1.Caller{ServiceID: serviceID, ServiceKey: serviceKey}
	if err := caller.Validate(); err != nil {
		return nil, fmt.Errorf("payclient: %w", err)
	}
	if conn == nil {
		return nil, fmt.Errorf("payclient: a connection is required")
	}
	return &Client{conn: conn, caller: caller}, nil
}

// Compile-time proof that this is the wallet the saga asked for. If the
// interface and this drift, the build says so rather than a payment path.
var _ purchase.Wallet = (*Client)(nil)

// ── the three commands the saga sends ──────────────────────────────────────

// PlaceHold reserves price against the buyer, moving it out of their spendable
// balance without charging it.
func (c *Client) PlaceHold(ctx context.Context, key, holdID, user string, p moneyv1.Positive) error {
	party, err := Party(user)
	if err != nil {
		return err
	}
	req := walletv1.HoldRequest{
		Caller:         c.caller,
		IdempotencyKey: key,
		HoldID:         holdID,
		Party:          party,
		Amount:         p,
		Reason:         "purchase",
	}
	// Validate before sending. A request the contract already knows is
	// malformed should not cost a round trip, and the error is clearer here
	// than the same complaint arriving back over the wire.
	if err := req.Validate(); err != nil {
		return fmt.Errorf("payclient: hold: %w", err)
	}
	_, err = natsx.Request[walletv1.HoldRequest, walletv1.HoldReply](
		ctx, c.conn, walletv1.SubjHold, req)
	return translate("hold", err)
}

// Capture takes the held amount, or part of it, and moves it to the platform.
// Any remainder returns to the buyer, in the wallet's own transaction.
func (c *Client) Capture(ctx context.Context, key, holdID, destination string, amount moneyv1.Positive) error {
	party, err := Party(destination)
	if err != nil {
		return err
	}
	req := walletv1.CaptureRequest{
		Caller:         c.caller,
		IdempotencyKey: key,
		HoldID:         holdID,
		Destination:    party,
		Amount:         amount,
	}
	if err := req.Validate(); err != nil {
		return fmt.Errorf("payclient: capture: %w", err)
	}
	_, err = natsx.Request[walletv1.CaptureRequest, walletv1.HoldReply](
		ctx, c.conn, walletv1.SubjCapture, req)
	return translate("capture", err)
}

// Release cancels a hold and returns the full amount to the buyer.
func (c *Client) Release(ctx context.Context, key, holdID string) error {
	req := walletv1.ReleaseRequest{
		Caller:         c.caller,
		IdempotencyKey: key,
		HoldID:         holdID,
	}
	if err := req.Validate(); err != nil {
		return fmt.Errorf("payclient: release: %w", err)
	}
	_, err := natsx.Request[walletv1.ReleaseRequest, walletv1.HoldReply](
		ctx, c.conn, walletv1.SubjRelease, req)
	return translate("release", err)
}

// Transfer moves an amount between two parties, keyed.
//
// Creator uses it for exactly one thing: crediting an approved top-up from the
// platform's treasury party to the buyer. The key is derived from the top-up
// id, so an approval retried after a crash credits once (the wallet replays).
func (c *Client) Transfer(ctx context.Context, key, from, to string, amount moneyv1.Positive, reason string) error {
	fromP, err := Party(from)
	if err != nil {
		return err
	}
	toP, err := Party(to)
	if err != nil {
		return err
	}
	req := walletv1.TransferRequest{
		Caller:         c.caller,
		IdempotencyKey: key,
		From:           fromP,
		To:             toP,
		Amount:         amount,
		Reason:         reason,
	}
	if err := req.Validate(); err != nil {
		return fmt.Errorf("payclient: transfer: %w", err)
	}
	_, err = natsx.Request[walletv1.TransferRequest, walletv1.PayReply](
		ctx, c.conn, walletv1.SubjTransfer, req)
	return translate("transfer", err)
}

// Balance reads what a party holds.
//
// It is not part of purchase.Wallet — the saga never asks, because asking and
// then spending is a check-then-act race, and the hold is the answer. This is
// here for the parts of creator that show a buyer their balance before they
// commit to anything.
func (c *Client) Balance(ctx context.Context, user string) (walletv1.BalanceReply, error) {
	party, err := Party(user)
	if err != nil {
		return walletv1.BalanceReply{}, err
	}
	req := walletv1.BalanceRequest{Caller: c.caller, Party: party}
	if err := req.Validate(); err != nil {
		return walletv1.BalanceReply{}, fmt.Errorf("payclient: balance: %w", err)
	}
	reply, err := natsx.Request[walletv1.BalanceRequest, walletv1.BalanceReply](
		ctx, c.conn, walletv1.SubjBalance, req)
	return reply, translate("balance", err)
}

// WithdrawTotals reads how much TON is waiting for an operator to send and how
// much has been approved (svc.v1.wallet.admin.withdraw.totals). Only the
// reconciler uses it, to tell a payout from a loss; it carries no addresses
// and no users.
func (c *Client) WithdrawTotals(ctx context.Context) (walletv1.AdminWithdrawTotals, error) {
	req := walletv1.AdminWithdrawTotalsRequest{Caller: c.caller}
	if err := req.Validate(); err != nil {
		return walletv1.AdminWithdrawTotals{}, fmt.Errorf("payclient: withdraw totals: %w", err)
	}
	reply, err := natsx.Request[walletv1.AdminWithdrawTotalsRequest, walletv1.AdminWithdrawTotals](
		ctx, c.conn, walletv1.SubjAdminWithdrawTotals, req)
	return reply, translate("withdraw totals", err)
}

// ── naming a party ─────────────────────────────────────────────────────────

// Party turns creator's plain string into the wallet's kind/id pair.
//
// A bare string is a user, because that is what creator's saga passes and
// making every call site write "user:" would be noise that eventually gets
// forgotten. Anything else must say its kind, and an unknown kind is refused
// rather than guessed — a capture sent to a party the wallet reads differently
// than creator meant is money going somewhere nobody chose.
func Party(s string) (walletv1.Party, error) {
	if s == "" {
		return walletv1.Party{}, fmt.Errorf("payclient: a party is required")
	}
	kind, id, found := strings.Cut(s, ":")
	if !found {
		return walletv1.Party{Kind: walletv1.PartyUser, ID: s}, nil
	}
	p := walletv1.Party{Kind: kind, ID: id}
	if err := p.Validate(); err != nil {
		return walletv1.Party{}, fmt.Errorf("payclient: %q: %w", s, err)
	}
	return p, nil
}

// ── turning a refusal into the right error ─────────────────────────────────

// translate maps the wallet's stable codes and reasons onto creator's errors.
//
// The mapping is on the reason, never on the message. Text gets reworded,
// translated, or has an id appended to it; a caller matching on it breaks
// silently and at the worst time. Where there is no reason, the code decides,
// and where neither says anything specific the error passes through unchanged
// so the saga can see it was something it does not understand.
func translate(op string, err error) error {
	if err == nil {
		return nil
	}
	switch errorsv1.Reason(err) {
	case walletv1.ReasonInsufficientFunds:
		// Not a malfunction: one of the normal outcomes of asking to buy.
		return fmt.Errorf("%w: %v", purchase.ErrInsufficientFunds, err)
	case walletv1.ReasonHoldSettled:
		return fmt.Errorf("%w: %v", ErrHoldSettled, err)
	case walletv1.ReasonHoldNotFound:
		return fmt.Errorf("%w: %v", ErrHoldNotFound, err)
	}
	if errorsv1.CodeOf(err) == errorsv1.CodeNotFound {
		return fmt.Errorf("%w: %v", ErrHoldNotFound, err)
	}
	return fmt.Errorf("payclient: %s: %w", op, err)
}

// Retryable reports whether a failed call may simply be sent again.
//
// It exists so a saga runner does not have to reason about transport codes. A
// call nobody was listening for certainly did not land; a call that timed out
// may have. The second is still safe to resend here — every command carries a
// key derived from the purchase id, so the wallet replays rather than repeating
// — but that is creator's knowledge about its own keys, not something the
// transport is allowed to assume, which is why it is decided in this package
// and not in natsx.
func Retryable(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, purchase.ErrInsufficientFunds) ||
		errors.Is(err, ErrHoldSettled) ||
		errors.Is(err, ErrHoldNotFound) {
		return false
	}
	switch errorsv1.CodeOf(err) {
	case errorsv1.CodeUnavailable, errorsv1.CodeDeadlineExceeded, errorsv1.CodeResourceExhausted:
		return true
	default:
		return false
	}
}
