// Package natspayclient is the legacy managers' wallet client. It speaks
// only svc.v1.wallet.* (LAW-SECCLOSE-05): the legacy pay.* subjects, their
// float amounts on the bus and their events are removed. Amounts cross the
// bus as integer nano-TON; the float64 in this package's own API is converted
// exactly or refused, never rounded.
//
// Authentication is the signed per-service identity on the transport
// (LAW-SECCLOSE-01): the connection signs with this service's own key and
// verifies replies against the public registry. No shared secret.
package natspayclient

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
	moneyv1 "github.com/mrjvadi/platform-contracts/money/v1"
	walletv1 "github.com/mrjvadi/platform-contracts/wallet/v1"

	natsclient "github.com/mrjvadi/creatorbot/shared/pkg/adapters/nats"
	"github.com/mrjvadi/creatorbot/shared/pkg/ports"
)

// ErrInsufficientBalance is returned when the wallet refuses for funds.
var ErrInsufficientBalance = errors.New("insufficient balance")

// ErrUnsupported is returned for the invoice calls: the legacy invoice
// subjects were never served, and charging happens through the wallet bot.
var ErrUnsupported = errors.New("pay: invoices are not served here; charge through the wallet bot")

// IsInsufficientBalance reports whether err is a funds refusal.
func IsInsufficientBalance(err error) bool {
	return errors.Is(err, ErrInsufficientBalance)
}

// Config is the client's identity and timing. ServiceID must be the identity
// this process signs as; the wallet checks it against the verified signer.
type Config struct {
	ServiceID string
	Timeout   time.Duration
	CacheTTL  time.Duration
}

// Client talks to the wallet over the signed bus.
type Client struct {
	nc    *natsclient.Client
	cache ports.Cache
	cfg   Config
}

// BalanceResp is the managers' balance shape, in TON.
type BalanceResp struct {
	TelegramID int64   `json:"telegram_id"`
	TONBalance float64 `json:"ton_balance"`
	Credit     float64 `json:"credit"`
	Total      float64 `json:"total"`
	Frozen     float64 `json:"frozen"`
	TONAddress string  `json:"ton_address"`
}

func New(nc *natsclient.Client, cache ports.Cache, cfg Config) *Client {
	if cfg.Timeout <= 0 {
		cfg.Timeout = 3 * time.Second
	}
	if cfg.CacheTTL <= 0 {
		cfg.CacheTTL = 30 * time.Second
	}
	return &Client{nc: nc, cache: cache, cfg: cfg}
}

// ask sends one wallet request and unwraps the error envelope: a refused
// charge is an error here, never a zero reply mistaken for success.
func ask[Req, Res any](c *Client, ctx context.Context, subject string, req Req) (Res, error) {
	var reply errorsv1.Reply[Res]
	var zero Res
	if err := c.nc.Request(ctx, subject, req, &reply, c.cfg.Timeout); err != nil {
		return zero, err
	}
	if reply.Error != nil {
		return zero, reply.Error
	}
	if reply.Result == nil {
		return zero, fmt.Errorf("pay: empty reply from %s", subject)
	}
	return *reply.Result, nil
}

func (c *Client) caller() walletv1.Caller {
	return walletv1.Caller{ServiceID: c.cfg.ServiceID}
}

func userParty(tgID int64) walletv1.Party {
	return walletv1.Party{Kind: walletv1.PartyUser, ID: strconv.FormatInt(tgID, 10)}
}

func cacheKey(tgID int64) string { return fmt.Sprintf("wallet:%d", tgID) }

// nano converts a TON float to integer nano-TON exactly or refuses: a value
// that cannot be written with at most 9 decimals is an error, not a rounding.
func nano(amountTON float64) (moneyv1.Positive, error) {
	if math.IsNaN(amountTON) || math.IsInf(amountTON, 0) || amountTON <= 0 {
		return moneyv1.Positive{}, fmt.Errorf("pay: amount %v is not a positive TON value", amountTON)
	}
	s := strconv.FormatFloat(amountTON, 'f', -1, 64)
	p, err := moneyv1.ParsePositive(moneyv1.NewRegistry(), moneyv1.AssetTON, s)
	if err != nil {
		return moneyv1.Positive{}, fmt.Errorf("pay: amount %s TON is not exact in nano-TON: %w", s, err)
	}
	return p, nil
}

func ton(minor int64) float64 { return float64(minor) / 1e9 }

// Balance reads svc.v1.wallet.balance, with the short Redis cache in front.
// The cache is invalidated by every write this client makes and expires on
// its own; there is no wallet.updated event any more.
func (c *Client) Balance(ctx context.Context, telegramID int64) (*BalanceResp, error) {
	if c.cache != nil {
		if raw, err := c.cache.Get(ctx, cacheKey(telegramID)); err == nil && raw != "" {
			var b BalanceResp
			if json.Unmarshal([]byte(raw), &b) == nil {
				return &b, nil
			}
		}
	}
	reply, err := ask[walletv1.BalanceRequest, walletv1.BalanceReply](c, ctx, walletv1.SubjBalance, walletv1.BalanceRequest{
		Caller: c.caller(), Party: userParty(telegramID),
	})
	if err != nil {
		return nil, err
	}
	b := &BalanceResp{TelegramID: telegramID, Total: ton(reply.Spendable.Minor())}
	for _, a := range reply.PerAsset {
		switch a.Asset() {
		case moneyv1.AssetTON:
			b.TONBalance = ton(a.Minor())
		default:
			b.Credit += ton(a.Minor())
		}
	}
	if c.cache != nil {
		if data, e := json.Marshal(b); e == nil {
			_ = c.cache.Set(ctx, cacheKey(telegramID), string(data), c.cfg.CacheTTL)
		}
	}
	return b, nil
}

// Authorize reports whether this service may read the user's balance. There
// is no separate authorize subject any more; the balance read is the check.
func (c *Client) Authorize(ctx context.Context, telegramID int64) (bool, error) {
	_, err := c.Balance(ctx, telegramID)
	if err != nil {
		return false, err
	}
	return true, nil
}

// Invoice is kept for the managers' call sites; see CreateInvoice.
type Invoice struct {
	Code          string
	MasterAddress string
	AmountTON     float64
	ExpiresAt     int64
}

// CreateInvoice refuses explicitly: the legacy invoice subject was defined
// but never served, so this call never worked; charging is the wallet bot's.
func (c *Client) CreateInvoice(ctx context.Context, telegramID int64, amountTON float64, ref string) (*Invoice, error) {
	return nil, ErrUnsupported
}

// InvoiceStatusResult is kept for the managers' call sites.
type InvoiceStatusResult struct {
	Status    string
	AmountTON float64
	PaidTON   float64
	ExpiresAt int64
}

// InvoiceStatus refuses explicitly, like CreateInvoice.
func (c *Client) InvoiceStatus(ctx context.Context, telegramID int64, code string) (*InvoiceStatusResult, error) {
	return nil, ErrUnsupported
}

// Deduct charges the user through svc.v1.wallet.pay to platform revenue.
func (c *Client) Deduct(ctx context.Context, telegramID int64, amountTON float64, reason, idempotencyKey string) (float64, error) {
	return c.DeductWithMeta(ctx, telegramID, amountTON, reason, idempotencyKey, "", "")
}

// DeductWithMeta is Deduct with a reference folded into the reason label.
func (c *Client) DeductWithMeta(ctx context.Context, telegramID int64, amountTON float64, reason, idempotencyKey, ref, metadata string) (float64, error) {
	price, err := nano(amountTON)
	if err != nil {
		return 0, err
	}
	if idempotencyKey == "" {
		return 0, fmt.Errorf("pay: an idempotency key is required")
	}
	label := reason
	if ref != "" && ref != reason {
		label = reason + ":" + ref
	}
	_, err = ask[walletv1.PayRequest, walletv1.PayReply](c, ctx, walletv1.SubjPay, walletv1.PayRequest{
		Caller:         c.caller(),
		IdempotencyKey: idempotencyKey,
		Payer:          userParty(telegramID),
		Payee:          walletv1.Party{Kind: walletv1.PartySystem, ID: "revenue"},
		Price:          price,
		Reason:         label,
	})
	if err != nil {
		return 0, classify(err)
	}
	if c.cache != nil {
		_ = c.cache.Del(ctx, cacheKey(telegramID))
	}
	b, err := c.Balance(ctx, telegramID)
	if err != nil {
		return 0, nil // charged; the balance read is best-effort for display
	}
	return b.Total, nil
}

func classify(err error) error {
	if err != nil && (strings.Contains(err.Error(), "insufficient") || strings.Contains(err.Error(), "failed_precondition")) {
		return ErrInsufficientBalance
	}
	return err
}

// SubscribeWalletUpdates is gone with the legacy event: the balance cache
// expires by TTL and is invalidated by this client's own writes. It remains
// as a no-op so startup wiring does not silently subscribe to a dead subject.
func (c *Client) SubscribeWalletUpdates() error { return nil }

// DeductForService charges a plan purchase, idempotent per attempt.
func (c *Client) DeductForService(ctx context.Context, telegramID int64, amountTON float64, planID, attemptID string) (string, error) {
	if attemptID == "" {
		return "", fmt.Errorf("pay: attempt_id is required")
	}
	reason := "plan:" + planID + ":attempt:" + attemptID
	meta := fmt.Sprintf(`{"plan_id":%q,"attempt_id":%q}`, planID, attemptID)
	_, err := c.DeductWithMeta(ctx, telegramID, amountTON, reason, reason, reason, meta)
	if err != nil {
		return "", err
	}
	return reason, nil
}

// Credit pays the user from platform revenue through svc.v1.wallet.transfer,
// idempotent on the reference.
func (c *Client) Credit(ctx context.Context, telegramID int64, amountTON float64, ref, metadata string) error {
	amount, err := nano(amountTON)
	if err != nil {
		return err
	}
	if ref == "" {
		return fmt.Errorf("pay: a reference is required to credit")
	}
	_, err = ask[walletv1.TransferRequest, walletv1.PayReply](c, ctx, walletv1.SubjTransfer, walletv1.TransferRequest{
		Caller:         c.caller(),
		IdempotencyKey: "credit:" + ref,
		From:           walletv1.Party{Kind: walletv1.PartySystem, ID: "revenue"},
		To:             userParty(telegramID),
		Amount:         amount,
		Reason:         ref,
	})
	if err != nil {
		return err
	}
	if c.cache != nil {
		_ = c.cache.Del(ctx, cacheKey(telegramID))
	}
	return nil
}

// RefundService credits the user back after a failed provisioning.
func (c *Client) RefundService(ctx context.Context, telegramID int64, amountTON float64, ref string) error {
	return c.Credit(ctx, telegramID, amountTON, "refund:"+ref, "")
}
