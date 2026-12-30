package botui

import (
	"math/big"
	"strings"

	adsv1 "github.com/mrjvadi/platform-contracts/ads/v1"
	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
	"github.com/mrjvadi/platform-sdk-go/botkit"
	"github.com/mrjvadi/platform-sdk-go/botkit/fa"

	"github.com/mrjvadi/ads/internal/texts"
)

// t is the bot's catalogue; the words themselves are in internal/texts.
var t = texts.T //nolint:gochecknoglobals // a shorthand for the catalogue

type v = texts.V

// errorKeys maps every code and reason the five advertiser subjects (and the
// wallet balance) can answer, plus the transport's, to a message.
func errorKeys() map[string]string {
	return map[string]string{
		"": "internal",
		// reasons (ads service)
		"insufficient_funds": "funds",
		"wrong_state":        "wrongState",
		"not_pending":        "notPending",
		"unknown_bot":        "internal",
		// codes
		string(errorsv1.CodeInvalidArgument):    "invalid",
		string(errorsv1.CodeNotFound):           "notFound",
		string(errorsv1.CodeAlreadyExists):      "exists",
		string(errorsv1.CodeConflict):           "exists",
		string(errorsv1.CodeFailedPrecondition): "precondition",
		string(errorsv1.CodePermissionDenied):   "denied",
		string(errorsv1.CodeUnauthenticated):    "denied",
		string(errorsv1.CodeResourceExhausted):  "busy",
		string(errorsv1.CodeUnavailable):        "unavailable",
		string(errorsv1.CodeDeadlineExceeded):   "timeout",
		string(errorsv1.CodeInternal):           "internal",
	}
}

// ErrTable is the bot's text for every failure, never the service's.
func ErrTable() botkit.ErrTable {
	out := botkit.ErrTable{}
	for code, key := range errorKeys() {
		out[code] = t("ads.error." + key)
	}
	return out
}

// expected reports whether err is a refusal the person can act on (so no
// support code is shown) rather than an internal failure.
func expected(err error) bool {
	if r := errorsv1.Reason(err); r != "" {
		_, ok := errorKeys()[r]
		return ok && r != "unknown_bot"
	}
	switch errorsv1.CodeOf(err) {
	case "", errorsv1.CodeInternal:
		return false
	}
	_, ok := errorKeys()[string(errorsv1.CodeOf(err))]
	return ok
}

// retryable reports whether the command's outcome is unknown or it never
// reached the service, so the same button may be pressed again with the
// same key. A definite refusal is never retried.
func retryable(err error) bool {
	switch errorsv1.CodeOf(err) {
	case errorsv1.CodeDeadlineExceeded, errorsv1.CodeUnavailable:
		return true
	}
	return false
}

func stateWords(s string) string {
	switch s {
	case adsv1.StatePending, adsv1.StateActive, adsv1.StatePaused,
		adsv1.StateExhausted, adsv1.StateRejected, adsv1.StateDeleted:
		return t("ads.state." + s)
	}
	return t("ads.state.other")
}

// stateDot is the shared status dot (guide §4).
func stateDot(s string) string {
	switch s {
	case adsv1.StateActive:
		return fa.DotActive
	case adsv1.StatePending:
		return fa.DotPending
	case adsv1.StateExhausted:
		return fa.DotGrace
	case adsv1.StateRejected:
		return fa.DotStopped
	case adsv1.StatePaused:
		return "⏸"
	}
	return fa.DotCancelled
}

// progressBar is a small text bar of spent/budget: eight cells and a percent,
// "▰▰▰▱▱▱▱▱ 40%". Empty when there is no budget.
func progressBar(spent, budget int64) string {
	if budget <= 0 || spent < 0 {
		return ""
	}
	p := new(big.Int).Mul(big.NewInt(spent), big.NewInt(100))
	p.Div(p, big.NewInt(budget))
	pct := 100
	if p.IsInt64() && p.Int64() < 100 {
		pct = int(p.Int64())
	}
	n := pct * 8 / 100
	return strings.Repeat("▰", n) + strings.Repeat("▱", 8-n) + " " + fa.Int(int64(pct)) + "%"
}

// spentOf is «1.2 از 5 TON».
func spentOf(c adsv1.Campaign) string {
	return t("ads.spent.of", v{"spent": fa.Amount(c.Spent.Minor, decimals, ""), "budget": Format(c.Budget.Minor, assetOf(c))})
}

func remaining(c adsv1.Campaign) int64 {
	left := c.Budget.Minor - c.Spent.Minor - c.Refunded.Minor
	if left < 0 {
		return 0
	}
	return left
}

// assetOf is the campaign's unit: its budget's, else its price's.
func assetOf(c adsv1.Campaign) string {
	if c.Budget.Asset != "" {
		return c.Budget.Asset
	}
	return c.PricePer100.Asset
}
