// Package legacy keeps botpay's `pay.*` subjects working while callers move to
// the wallet's own contract.
//
// It lives inside the wallet, not in platform-contracts, and that placement is
// the point: a compatibility layer is something you intend to delete. Putting
// it beside the durable contracts would give it the same standing as them and
// nobody would ever feel the need to leave it behind.
//
// # What it has to carry over
//
// botpay put money on the wire as `float64` TON. That is the wrong type for
// money and the reason for finding B3 in the audit — but six services speak it
// today (botmanager, uploader-bot, ads-bot, revenue-service, community-service,
// and every deployed bot_<id>), and breaking all of them at once to fix a
// serialization choice is not a trade worth making.
//
// So this package translates, and translating is where the care goes.
//
// # The rounding bug, and why this rounds instead
//
// botpay converted with `int64(ton * 1e9)`, a truncation. 2.29 TON is
// 2289999999.9999998 as a float64 times 1e9, so it became 2289999999 nanoton —
// one nano short, every time, silently. Over enough payments that is real money
// going to the wrong side of the ledger.
//
// Rounding to nearest gives the answer the caller meant, and it never differs
// from truncation by more than the float error it is correcting. It is not a
// behaviour change a caller can notice except by being charged correctly.
//
// What rounding cannot fix is that float64 has about 15 significant digits, so
// an amount above ~9,007,199 TON cannot name every nanoton at all. Rather than
// pretend, ToNano refuses anything that large: a caller asking for a number the
// format cannot carry gets an error instead of a wrong figure.
package legacy

import (
	"fmt"
	"math"

	moneyv1 "github.com/mrjvadi/platform-contracts/money/v1"
)

// Subjects botpay answers. They are unversioned, which is itself part of why
// they are being replaced.
const (
	SubjBalance       = "pay.balance"
	SubjAuthorize     = "pay.authorize"
	SubjDeduct        = "pay.deduct"
	SubjCredit        = "pay.credit"
	SubjTransfer      = "pay.transfer"
	SubjCreateInvoice = "pay.invoice.create"
	SubjInvoiceStatus = "pay.invoice.status"
	SubjQueue         = "botpay-workers"

	// EventWalletUpdated is what clients listen to in order to drop a cached
	// balance.
	EventWalletUpdated = "wallet.updated"
)

// PayCompletedSubject is the per-service completion event.
func PayCompletedSubject(serviceID string) string { return "pay.completed." + serviceID }

// MaxTON is the largest amount this wire format can carry without losing
// nanoton to float64's ~15 significant digits. 2^53 nanoton is 9,007,199.25
// TON; the round number below it is the limit, and anything above it is
// refused rather than silently rounded.
const MaxTON = 9_000_000.0

// nanoPerTON is the scale factor. TON has nine decimals.
const nanoPerTON = 1e9

// ToNano converts a legacy float64 TON amount to a positive nanoton amount.
//
// It refuses NaN, infinity, zero, anything negative, and anything too large for
// the format to represent exactly. A negative amount is the one worth calling
// out: botpay's own comment noted that a negative "deduction" adds credit, and
// the only reason that was ever reachable is that the wire type allowed it.
// Here it cannot get past this function.
func ToNano(ton float64) (moneyv1.Positive, error) {
	switch {
	case math.IsNaN(ton):
		return moneyv1.Positive{}, fmt.Errorf("legacy: amount is not a number")
	case math.IsInf(ton, 0):
		return moneyv1.Positive{}, fmt.Errorf("legacy: amount is infinite")
	case ton <= 0:
		return moneyv1.Positive{}, fmt.Errorf("legacy: amount must be greater than zero, got %v", ton)
	case ton > MaxTON:
		return moneyv1.Positive{}, fmt.Errorf(
			"legacy: %v TON is beyond what this wire format can carry exactly (limit %v); use the wallet's own contract",
			ton, MaxTON)
	}
	// Round, do not truncate: see the package comment.
	return moneyv1.NewPositive(moneyv1.AssetTON, int64(math.Round(ton*nanoPerTON)))
}

// ToNanoSigned converts a legacy amount that is allowed to be zero, such as an
// open invoice whose amount means "any". It still refuses negatives: no field
// in this API has a meaningful negative value.
func ToNanoSigned(ton float64) (int64, error) {
	if ton == 0 {
		return 0, nil
	}
	p, err := ToNano(ton)
	if err != nil {
		return 0, err
	}
	return p.Minor(), nil
}

// FromNano converts nanoton back to the legacy float64 TON shape for a reply.
//
// Going out is lossy in the same way going in is, and for the same reason. A
// balance beyond MaxTON would be reported imprecisely, so it is reported as an
// error instead: a caller that cannot be told its balance exactly should know
// that, not be handed a number that is nearly right.
func FromNano(nano int64) (float64, error) {
	if nano > int64(MaxTON*nanoPerTON) || nano < -int64(MaxTON*nanoPerTON) {
		return 0, fmt.Errorf(
			"legacy: %d nanoton is beyond what this wire format can report exactly; the caller must move to the wallet's own contract",
			nano)
	}
	return float64(nano) / nanoPerTON, nil
}

// FromAmount converts a money amount to the legacy shape.
func FromAmount(a moneyv1.Amount) (float64, error) {
	if a.Asset() != moneyv1.AssetTON {
		return 0, fmt.Errorf("legacy: this API only speaks TON, got %s", a.Asset())
	}
	return FromNano(a.Minor())
}

// ── the wire types, as botpay defined them ─────────────────────────────────

// Request is the envelope every legacy pay request carries.
type Request struct {
	ServiceID  string `json:"service_id"`
	ServiceKey string `json:"service_key"`
	TelegramID int64  `json:"telegram_id"`
}

// BalanceRequest asks for a balance.
type BalanceRequest struct {
	Request
}

// BalanceResponse reports one, in TON.
//
// Total is TONBalance + Credit, the sum botpay reported. It is kept because
// callers read it, but it is the figure that hid how much of a balance could
// actually be withdrawn — which is why the wallet's own contract reports
// Spendable and Withdrawable separately instead.
type BalanceResponse struct {
	TelegramID int64   `json:"telegram_id"`
	TONBalance float64 `json:"ton_balance"`
	Credit     float64 `json:"credit"`
	Total      float64 `json:"total"`
	Frozen     float64 `json:"frozen"`
	TONAddress string  `json:"ton_address"`
	Error      string  `json:"error,omitempty"`
}

// DeductRequest charges a user.
type DeductRequest struct {
	Request
	AmountTON      float64 `json:"amount_ton"`
	Reason         string  `json:"reason"`
	Ref            string  `json:"ref"`
	Metadata       string  `json:"metadata"`
	IdempotencyKey string  `json:"idempotency_key"`
}

// ErrorCode is botpay's numeric error classification. Callers switch on it, so
// the numbers are fixed.
type ErrorCode int

const (
	ErrCodeNone                ErrorCode = 0
	ErrCodeUnauthorized        ErrorCode = 1
	ErrCodeInsufficientBalance ErrorCode = 2
	ErrCodeInternal            ErrorCode = 3
)

// DeductResponse reports the outcome.
type DeductResponse struct {
	Success    bool      `json:"success"`
	NewBalance float64   `json:"new_balance"`
	TxID       string    `json:"tx_id,omitempty"`
	Error      string    `json:"error,omitempty"`
	Code       ErrorCode `json:"code,omitempty"`
}

// CreditRequest adds internal credit.
type CreditRequest struct {
	Request
	AmountTON float64 `json:"amount_ton"`
	Ref       string  `json:"ref"`
	Metadata  string  `json:"metadata"`
}

// TransferRequest moves value between two users.
type TransferRequest struct {
	Request
	ToTelegramID int64   `json:"to_telegram_id"`
	AmountTON    float64 `json:"amount_ton"`
	Description  string  `json:"description"`
}

// AuthorizeRequest asks whether a service may act for a user.
type AuthorizeRequest struct {
	Request
}

// AuthorizeResponse answers it.
type AuthorizeResponse struct {
	Authorized bool   `json:"authorized"`
	Error      string `json:"error,omitempty"`
}

// WalletUpdatedEvent tells clients to drop a cached balance.
type WalletUpdatedEvent struct {
	TelegramID int64  `json:"telegram_id"`
	Reason     string `json:"reason"`
}

// ── idempotency ────────────────────────────────────────────────────────────

// IdempotencyKeyFor derives the key a legacy request should be honoured under.
//
// botpay's own responder built this from whichever of Ref, IdempotencyKey or
// Reason happened to be set — so two different services sending the same Reason
// for different work would collide, and a caller that set none at all got no
// protection whatsoever.
//
// Scoping by service and user removes the cross-service collision. What it
// cannot remove is the case where a caller supplies neither a ref nor a key:
// there is nothing stable to key on, so the caller is told to send one rather
// than being given a false promise of safety.
func IdempotencyKeyFor(serviceID string, telegramID int64, ref, key string) (string, error) {
	chosen := key
	if chosen == "" {
		chosen = ref
	}
	if chosen == "" {
		return "", fmt.Errorf(
			"legacy: %s sent neither ref nor idempotency_key; without one a retry would charge twice",
			serviceID)
	}
	return fmt.Sprintf("legacy:%s:%d:%s", serviceID, telegramID, chosen), nil
}
