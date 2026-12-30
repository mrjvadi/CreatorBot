package notify

// The notices of the term of a bot or a package. Every word is in
// creator/internal/lang; botkit/page builds the message and escapes what a
// customer wrote.

import (
	"context"
	"strings"
	"time"

	"github.com/mrjvadi/platform-sdk-go/botkit"
	"github.com/mrjvadi/platform-sdk-go/botkit/fa"
	"github.com/mrjvadi/platform-sdk-go/botkit/page"
	"github.com/mrjvadi/platform-sdk-go/tg"

	"github.com/mrjvadi/creator/internal/lang"

	"github.com/mrjvadi/products/kit/bottoken"
)

// Compose builds the message and its one button for a candidate. It follows
// the bot guide (rules/22-bot-ux.md §8): a title with a status dot, the facts,
// what to do, one button. It asks the wallet for the balance only where it
// adds something, and sends the plain notice when that call fails.
func (s *Sweeper) Compose(ctx context.Context, c Candidate) (*page.Page, *tg.InlineKeyboardMarkup) {
	if c.Package != "" {
		return s.composePackage(ctx, c), s.packageButton(c)
	}
	who := page.KV(lang.T("notice.bot"), botLine(c))
	switch c.Kind {
	case KindD7, KindD3, KindD1:
		sc := page.New(fa.DotPending, lang.T("notice.ending")).
			Card(who, page.Strong(lang.T("label.end_short"), s.endLine(c)))
		return s.whatNext(ctx, sc, c), s.button(c)
	case KindGrace:
		sc := page.New(fa.DotGrace, lang.T("notice.grace")).
			Card(who, page.Strong(lang.T("label.grace_until"), fa.Date(c.GraceUntil))).
			Text(lang.T("notice.grace_text")).
			Text(s.renewLine(c))
		return warnShort(sc, s.shortfall(ctx, c, s.needsRenewal(c))), s.button(c)
	default:
		return page.New(fa.DotStopped, lang.T("notice.stopped")).Card(who).Text(lang.T("notice.stopped_text")), s.button(c)
	}
}

// botLine is how a notice names the bot.
func botLine(c Candidate) string {
	switch {
	case c.Title != "" && c.Username != "":
		return lang.T("notice.bot_named", lang.V{"title": c.Title, "username": c.Username})
	case c.Username != "":
		return "@" + c.Username
	case c.Title != "":
		return lang.T("notice.bot_quoted", lang.V{"title": c.Title})
	}
	return lang.T("notice.bot_yours")
}

// endLine is the end date and how close it is.
func (s *Sweeper) endLine(c Candidate) string {
	left := daysLeft(s.now(), c.ExpiresAt)
	when := lang.T("notice.when_days", lang.V{"days": left})
	if c.Kind == KindD1 || left <= 1 {
		when = lang.T("notice.when_today")
	}
	return lang.T("term.text_date", lang.V{"date": fa.Date(c.ExpiresAt), "when": when})
}

// whatNext says what happens at the end of the term.
func (s *Sweeper) whatNext(ctx context.Context, sc *page.Page, c Candidate) *page.Page {
	auto := !c.Cancelled && s.cfg.AutoRenewActive
	var short string
	switch {
	case c.Free:
		sc.Text(lang.T("notice.free_next"))
	case !c.Renewable:
		sc.Text(lang.T("notice.once_next"))
	case auto:
		sc.Text(lang.T("notice.auto_next", lang.V{"price": money(c.PriceAsset, c.PriceMinor)}))
		short = s.shortfall(ctx, c, lang.T("notice.no_auto"))
	default:
		sc.Text(s.renewLine(c))
		short = s.shortfall(ctx, c, lang.T("notice.no_renew"))
	}
	warnShort(sc, short)
	if c.Free || !c.Renewable {
		return sc
	}
	if grace := graceDays(c); grace > 0 {
		return sc.Note(lang.T("notice.grace_days", lang.V{"days": grace}))
	}
	return sc.Note(lang.T("notice.no_grace"))
}

func graceDays(c Candidate) int { return int(c.GraceUntil.Sub(c.ExpiresAt).Hours() / 24) }

func warnShort(sc *page.Page, short string) *page.Page {
	if short != "" {
		sc.Warn(short)
	}
	return sc
}

// renewLine asks the customer to renew by hand. It never says renewal is
// automatic unless creatord really does it.
func (s *Sweeper) renewLine(c Candidate) string {
	price := lang.V{"price": money(c.PriceAsset, c.PriceMinor)}
	switch {
	case c.Free:
		return lang.T("notice.free_renew")
	case !c.Renewable:
		return lang.T("notice.once_renew")
	case c.Cancelled:
		return lang.T("notice.auto_is_off", price)
	case !s.cfg.AutoRenewActive:
		return lang.T("notice.auto_not_yet", price)
	}
	return lang.T("notice.renew", price)
}

// needsRenewal is the consequence of not topping up in grace; empty where
// there is nothing to pay for.
func (s *Sweeper) needsRenewal(c Candidate) string {
	if c.Free || !c.Renewable {
		return ""
	}
	return lang.T("notice.no_renew")
}

// shortfall says how much is missing when the balance does not cover the
// renewal. A failed or foreign-asset balance adds nothing: the plain notice
// goes out.
func (s *Sweeper) shortfall(ctx context.Context, c Candidate, consequence string) string {
	if s.bal == nil || c.PriceMinor <= 0 || consequence == "" {
		return ""
	}
	r, err := s.bal.Balance(ctx, c.User)
	if err != nil {
		s.log.Warn("balance unavailable; notice sent without it", "instance", c.Instance, "err", err)
		return ""
	}
	if string(r.Spendable.Asset()) != c.PriceAsset || r.Spendable.Minor() >= c.PriceMinor {
		return ""
	}
	return lang.T("notice.short", lang.V{"balance": money(c.PriceAsset, r.Spendable.Minor()),
		"missing": money(c.PriceAsset, c.PriceMinor-r.Spendable.Minor()), "result": consequence})
}

// button is the notice's one button: renew where renewing is possible (it
// opens the bot's own page, where renewing is the main button), the shop where
// it is not (a stopped bot, a plan that cannot be renewed).
func (s *Sweeper) button(c Candidate) *tg.InlineKeyboardMarkup {
	payload, text := "", lang.T("notice.btn_buy_bot")
	if c.Kind != KindStopped && (c.Free || c.Renewable) {
		text = lang.T("notice.btn_renew_bot")
		if rest, ok := strings.CutPrefix(c.Instance, "inst:"); ok && botkit.ValidPayload("bot_"+rest) {
			payload = "bot_" + rest
		}
	}
	return linkButton(bottoken.Read(s.cfg.BotName, s.cfg.BotUsername), payload, text)
}

// linkButton is a notice's coloured button into a bot; nil without its name.
func linkButton(username, payload, text string) *tg.InlineKeyboardMarkup {
	if username == "" {
		return nil
	}
	link, err := botkit.DeepLink(username, payload)
	if err != nil {
		return nil
	}
	b := botkit.URLBtn(text, link)
	b.Style = botkit.StylePrimary
	return botkit.NewKb().Row(b).Markup()
}

// money is the same one-place formatter as creatorbot's: Latin digits,
// TON or the internal credit.
func money(asset string, minor int64) string {
	switch strings.ToUpper(asset) {
	case "TON":
		return fa.Amount(minor, 9, "TON")
	case "CREDIT":
		return fa.Amount(minor, 9, lang.T("money.credit"))
	}
	return fa.Int(minor) + " " + asset
}

func daysLeft(now, t time.Time) int { return int((t.Sub(now) + 24*time.Hour - 1) / (24 * time.Hour)) }

// ── a package's notice ─────────────────────────────────────────────────────

// composePackage is the one notice a package gets per stage, in place of one
// per bot. It names the package and how many bots it holds.
func (s *Sweeper) composePackage(ctx context.Context, c Candidate) *page.Page {
	who := page.KV(lang.T("label.package"), lang.T("package.name", lang.V{"title": lang.ProductName("", c.Title), "bots": c.Bots}))
	switch c.Kind {
	case KindD7, KindD3, KindD1:
		sc := page.New(fa.DotPending, lang.T("package.ending")).
			Card(who, page.Strong(lang.T("label.end_short"), s.endLine(c))).
			Text(packageRenewLine(c))
		warnShort(sc, s.shortfall(ctx, c, packageConsequence(c)))
		if c.Free || !c.Renewable {
			return sc
		}
		if grace := graceDays(c); grace > 0 {
			return sc.Note(lang.T("package.grace_days", lang.V{"days": grace}))
		}
		return sc.Note(lang.T("package.no_grace"))
	case KindGrace:
		sc := page.New(fa.DotGrace, lang.T("package.grace")).
			Card(who, page.Strong(lang.T("label.grace_until"), fa.Date(c.GraceUntil))).
			Text(lang.T("package.grace_text")).
			Text(packageRenewLine(c))
		return warnShort(sc, s.shortfall(ctx, c, packageConsequence(c)))
	default:
		return page.New(fa.DotStopped, lang.T("package.stopped")).Card(who).Text(lang.T("package.stopped_text"))
	}
}

// packageRenewLine asks for a manual renewal of the whole package. It never
// promises an automatic one.
func packageRenewLine(c Candidate) string {
	switch {
	case c.Free:
		return lang.T("package.free_renew")
	case !c.Renewable:
		return lang.T("package.once_renew")
	}
	return lang.T("package.renew", lang.V{"price": money(c.PriceAsset, c.PriceMinor)})
}

func packageConsequence(c Candidate) string {
	if c.Free || !c.Renewable {
		return ""
	}
	return lang.T("notice.no_renew")
}

// packageButton opens creatorbot's packages screen (start payload "packages"),
// which links on to the panel page where the package is renewed. A bot's own
// page would refuse: its bots renew together.
func (s *Sweeper) packageButton(c Candidate) *tg.InlineKeyboardMarkup {
	text := lang.T("package.btn_buy")
	if c.Kind != KindStopped && (c.Free || c.Renewable) {
		text = lang.T("package.btn_renew")
	}
	return linkButton(bottoken.Read(s.cfg.BotName, s.cfg.BotUsername), "packages", text)
}
