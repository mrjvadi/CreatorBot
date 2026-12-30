package botui

import (
	"strings"
	"time"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
	walletv1 "github.com/mrjvadi/platform-contracts/wallet/v1"
	"github.com/mrjvadi/platform-sdk-go/botkit"
	"github.com/mrjvadi/platform-sdk-go/botkit/fa"

	"github.com/mrjvadi/creator/internal/lang"
)

// ── money ──────────────────────────────────────────────────────────────────

// assetDecimals and assetSymbol are the money/v1 defaults (TON and credit both
// carry 9 decimals). An asset this bot does not know is shown as its raw minor
// units with its name, never guessed.
var assetDecimals = map[string]int{"TON": 9, "CREDIT": 9}
var assetSymbol = map[string]string{"TON": "TON", "CREDIT": lang.T("money.credit")}

// FormatMoney is the one place an amount becomes text: "," between
// thousands, "." as the decimal mark, trailing zeros dropped.
func FormatMoney(asset string, minor int64) string {
	up := strings.ToUpper(asset)
	dec, ok := assetDecimals[up]
	if !ok {
		return fa.Int(minor) + " " + asset
	}
	return fa.Amount(minor, dec, assetSymbol[up])
}

func money(m creatorv1.Money) string { return FormatMoney(m.Asset, m.Minor) }

func priceText(p creatorv1.Plan) string {
	return cost(p.Free, p.Price)
}

// cost is what something costs, «رایگان» for a free one.
func cost(free bool, price creatorv1.Money) string {
	if free {
		return lang.T("price.free")
	}
	return money(price)
}

// enough reports whether a balance covers a price. ok is false when the two
// are not in the same asset: the daemon then decides, the bot does not guess.
func enough(bal walletv1.BalanceReply, price creatorv1.Money) (covers, ok bool) {
	if string(bal.Spendable.Asset()) != price.Asset {
		return false, false
	}
	return bal.Spendable.Minor() >= price.Minor, true
}

func balanceText(bal walletv1.BalanceReply) string {
	return FormatMoney(string(bal.Spendable.Asset()), bal.Spendable.Minor())
}

// afterText is the balance once a price is paid; ok is false when the assets
// differ (then the screen shows the current balance only).
func afterText(bal walletv1.BalanceReply, price creatorv1.Money, free bool) (string, bool) {
	if free {
		return balanceText(bal), true
	}
	if string(bal.Spendable.Asset()) != price.Asset {
		return "", false
	}
	return FormatMoney(price.Asset, bal.Spendable.Minor()-price.Minor), true
}

// missingText is how much a balance lacks for a price.
func missingText(bal walletv1.BalanceReply, price creatorv1.Money) string {
	return FormatMoney(price.Asset, price.Minor-bal.Spendable.Minor())
}

// ── dates ──────────────────────────────────────────────────────────────────

func hasDate(t time.Time) bool { return !t.IsZero() && t.Year() >= 1971 }

// termWords is a plan's term in words: «1 ماه», «7 روز», «1 سال».
func termWords(days int) string {
	switch {
	case days <= 0:
		return lang.T("term.none")
	case days%365 == 0:
		return lang.T("term.years", lang.V{"n": days / 365})
	case days%30 == 0:
		return lang.T("term.months", lang.V{"n": days / 30})
	}
	return lang.T("term.days", lang.V{"n": days})
}

// ── status words ───────────────────────────────────────────────────────────

func healthText(i creatorv1.Instance) string {
	switch i.Health {
	case "healthy", "starting", "unhealthy", "stopped":
		return lang.T("health." + i.Health)
	}
	return lang.T("health.unknown")
}

type phase int

const (
	phaseNone phase = iota
	phaseOK
	phaseSoon
	phaseGrace
	phaseExpired
)

const soonDays = 7

func daysLeft(now, t time.Time) int {
	return int((t.Sub(now) + 24*time.Hour - 1) / (24 * time.Hour))
}

func termOf(i creatorv1.Instance, now time.Time) (phase, int) {
	if !hasDate(i.ExpiresAt) {
		return phaseNone, 0
	}
	if now.Before(i.ExpiresAt) {
		d := daysLeft(now, i.ExpiresAt)
		if d <= soonDays {
			return phaseSoon, d
		}
		return phaseOK, d
	}
	if now.Before(i.GraceUntil) {
		return phaseGrace, 0
	}
	return phaseExpired, 0
}

// dotOf is the coloured dot of a bot: grace is orange, ended or broken red,
// starting yellow, running green.
func dotOf(i creatorv1.Instance, now time.Time) string {
	ph, _ := termOf(i, now)
	switch {
	case ph == phaseExpired:
		return fa.DotStopped
	case ph == phaseGrace:
		return fa.DotGrace
	}
	switch i.Health {
	case "unhealthy", "stopped":
		return fa.DotStopped
	case "starting":
		return fa.DotPending
	}
	return fa.DotActive
}

// leftText is how long a bot still has: «25 روز مانده».
func leftText(i creatorv1.Instance, now time.Time) string {
	switch ph, days := termOf(i, now); {
	case ph == phaseNone:
		return lang.T("left.none")
	case ph == phaseGrace:
		return lang.T("left.grace", lang.V{"when": fa.Relative(i.GraceUntil, now)})
	case ph == phaseExpired:
		return lang.T("left.expired")
	case days > 30:
		return lang.T("left.until", lang.V{"date": fa.Date(i.ExpiresAt)})
	}
	left := fa.Relative(i.ExpiresAt, now)
	if t, ok := strings.CutSuffix(left, lang.T("left.ago_suffix")); ok {
		return lang.T("left.left", lang.V{"time": t})
	}
	return lang.T("left.ends", lang.V{"when": left})
}

// stateLine is a bot's state in one line: what it does now and for how long.
func stateLine(i creatorv1.Instance, now time.Time) string {
	switch ph, _ := termOf(i, now); ph {
	case phaseGrace:
		return leftText(i, now)
	case phaseExpired:
		return lang.T("state.stopped", lang.V{"left": leftText(i, now)})
	}
	return lang.T("state.running", lang.V{"health": healthText(i), "left": leftText(i, now)})
}

// needsCare says the owner has something to do about this bot.
func needsCare(i creatorv1.Instance, now time.Time) bool {
	ph, _ := termOf(i, now)
	return ph == phaseSoon || ph == phaseGrace || ph == phaseExpired || i.Failure != "" ||
		i.Health == "unhealthy" || i.Health == "stopped"
}

func productText(i creatorv1.Instance) string {
	return lang.ProductName(i.Product, i.ProductTitle)
}

// planText is the plan's name without the product's, which stands right above
// it: «ربات محافظ 30 روزه» → «30 روزه».
func planText(i creatorv1.Instance) string { return lang.PlanName(i.ProductTitle, i.PlanTitle) }

// purchaseName is what was bought: «ربات آپلودر، ماهانه».
func purchaseName(p creatorv1.Purchase) string {
	return lang.ProductName(p.Product, p.ProductTitle) + "، " + lang.PlanName(p.ProductTitle, p.PlanTitle)
}

// termText is the detail line: the date, and what is left or what to do.
func termText(i creatorv1.Instance, now time.Time) string {
	switch ph, _ := termOf(i, now); ph {
	case phaseNone:
		return lang.T("left.none")
	case phaseOK, phaseSoon:
		return lang.T("term.text_date", lang.V{"date": fa.Date(i.ExpiresAt), "when": fa.Relative(i.ExpiresAt, now)})
	case phaseGrace:
		return lang.T("term.text_grace", lang.V{"date": fa.Date(i.GraceUntil)})
	}
	return lang.T("term.text_over")
}

// autoRenewText is honest: while creatord does not renew by itself the screen
// says so, whatever the customer's switch is (creator/REVIEW.md 3.1).
func autoRenewText(i creatorv1.Instance, active bool) string {
	switch {
	case !i.Renewable:
		return lang.T("auto.none")
	case i.Cancelled:
		return lang.T("auto.off")
	case !active:
		return lang.T("auto.unavailable")
	}
	return lang.T("auto.on")
}

func purchaseDot(p creatorv1.Purchase) string {
	switch p.State {
	case "requested", "held", "provisioning":
		return fa.DotPending
	case "completed":
		return fa.DotActive
	}
	return fa.DotStopped
}

func purchaseStateText(p creatorv1.Purchase) string {
	kind := lang.T("kind.buy")
	if p.Kind == "renewal" {
		kind = lang.T("kind.renew")
	}
	v := lang.V{"kind": kind}
	switch {
	case inProgress(p):
		return lang.T("state.pending", v)
	case p.State == "completed":
		return lang.T("state.done", v)
	case p.State == "refused" && insufficient(p.Failure):
		return lang.T("state.no_funds", v)
	case p.State == "refused":
		return lang.T("state.failed", v)
	case p.State == "failed" && p.Free: // a free plan has no money to give back
		return lang.T("state.failed", v)
	case p.State == "failed":
		return lang.T("state.refunded", v)
	}
	return kind
}

// insufficient mirrors the console: a failure text about the balance.
func insufficient(failure string) bool {
	f := strings.ToLower(failure)
	for _, k := range []string{"fund", "balance", "cover", "insufficient"} {
		if strings.Contains(f, k) {
			return true
		}
	}
	return false
}

func inProgress(p creatorv1.Purchase) bool {
	return p.State == "requested" || p.State == "held" || p.State == "provisioning"
}

// ── error table ────────────────────────────────────────────────────────────

// errTable covers every reason and code the customer subjects of creator and
// the wallet's balance can return. Reasons are tried first, then codes. Each
// says what happened and what to do next; its first line is the title.
func errTable() botkit.ErrTable {
	t := botkit.ErrTable{}
	for _, k := range []string{"not_for_sale", "purchase_in_flight", "bot_already_active", "not_renewable", "term_over",
		"invalid_argument", "not_found", "unauthenticated", "permission_denied", "failed_precondition", "conflict",
		"resource_exhausted", "unavailable", "deadline_exceeded", "internal"} {
		t[k] = lang.T("err." + k)
	}
	t[""] = t["internal"]
	return t
}
