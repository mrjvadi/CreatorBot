package botui

import (
	"context"
	"sort"
	"strings"

	adsv1 "github.com/mrjvadi/platform-contracts/ads/v1"
	"github.com/mrjvadi/platform-sdk-go/botkit"
	"github.com/mrjvadi/platform-sdk-go/botkit/fa"
	"github.com/mrjvadi/platform-sdk-go/botkit/page"
	"github.com/mrjvadi/platform-sdk-go/tg"
)

// The main menu (the person's own state), help, and the bot's profile texts.

// Commands are the bot's own parameterless commands for the command menu.
func Commands() []tg.BotCommand {
	return []tg.BotCommand{
		{Command: "new", Description: t("ads.cmd.new")},
		{Command: "campaigns", Description: t("ads.cmd.list")},
		{Command: "balance", Description: t("ads.cmd.balance")},
	}
}

// Profile is the slice of the Bot API the bot's profile texts go through.
type Profile interface {
	GetMyDescription(ctx context.Context, languageCode string) (string, error)
	SetMyDescription(ctx context.Context, languageCode, text string) error
	GetMyShortDescription(ctx context.Context, languageCode string) (string, error)
	SetMyShortDescription(ctx context.Context, languageCode, text string) error
}

// Describe sets the description and the short description, each only when it
// differs from what Telegram has.
func Describe(ctx context.Context, api Profile) error {
	if err := syncText(ctx, t("ads.profile.description"), api.GetMyDescription, api.SetMyDescription); err != nil {
		return err
	}
	return syncText(ctx, t("ads.profile.short"), api.GetMyShortDescription, api.SetMyShortDescription)
}

func syncText(ctx context.Context, want string, get func(context.Context, string) (string, error), set func(context.Context, string, string) error) error {
	have, err := get(ctx, "")
	if err != nil {
		return err
	}
	if have == want {
		return nil
	}
	return set(ctx, "", want)
}

func (u *UI) menuKb() *botkit.Kb {
	first := []tg.InlineKeyboardButton{botkit.Btn(t("ads.btn.list"), "list:0")}
	if u.open("cb:nw") {
		first = append(first, botkit.BtnPrimary(t("ads.btn.new"), "nw"))
	}
	return botkit.NewKb().Screen("menu").
		Row(first...).
		Row(botkit.Btn(t("ads.btn.balance"), "bal"), botkit.Btn(t("ads.btn.help"), "help")).
		Row(u.crossRow()...)
}

func (u *UI) menu(c *botkit.Ctx) error {
	_ = c.ClearFlow()
	p := page.New("📣", t("ads.menu.title"))
	items, err := u.ads.MyCampaigns(c.Context(), party(c.UserID))
	if err != nil {
		// no state rather than a false zero
		c.Log.Warn("menu without state", "err", err)
	} else {
		menuState(p, items)
	}
	return show(c, p, u.menuKb())
}

type summary struct {
	all, running, joined, views, exhausted, needsBot, pending int
}

func summarise(items []adsv1.Campaign) summary {
	var s summary
	for _, c := range items {
		if c.State == adsv1.StateDeleted {
			continue
		}
		s.all++
		s.joined += c.Joined
		s.views += c.Views
		switch {
		case needsMemberBot(c) && c.State != adsv1.StatePending && c.Kind != adsv1.KindView:
			s.needsBot++
		case c.State == adsv1.StateActive && c.LinkState == "" && c.Gap == nil:
			s.running++
		}
		switch c.State {
		case adsv1.StateExhausted:
			s.exhausted++
		case adsv1.StatePending:
			s.pending++
		}
	}
	return s
}

// menuState is what the person has now: the figures, then what needs them.
func menuState(p *page.Page, items []adsv1.Campaign) {
	s := summarise(items)
	if s.all == 0 {
		p.Text(t("ads.menu.first"))
		return
	}
	var rows []page.Row
	if s.running > 0 {
		rows = append(rows, page.Strong(t("ads.menu.running"), t("ads.menu.campaigns", v{"n": fa.Int(int64(s.running))})))
	}
	if s.joined > 0 {
		rows = append(rows, page.KV(t("ads.menu.joined"), people(s.joined)))
	}
	if s.views > 0 {
		rows = append(rows, page.KV(t("ads.menu.views"), people(s.views)))
	}
	if s.running == 0 {
		p.Text(t("ads.menu.idle"))
	}
	p.Card(rows...)
	var waits []string
	for _, a := range []struct {
		n   int
		key string
	}{{s.exhausted, "ads.menu.exhausted"}, {s.needsBot, "ads.menu.needsBot"}, {s.pending, "ads.menu.pending"}} {
		if a.n > 0 {
			waits = append(waits, t(a.key, v{"n": fa.Int(int64(a.n))}))
		}
	}
	if len(waits) > 0 {
		p.Text(strings.Join(waits, "\n"))
	}
}

// urgency orders the list: what waits for the person first.
func urgency(c adsv1.Campaign) int {
	switch {
	case c.State == adsv1.StateExhausted,
		c.State != adsv1.StatePending && needsMemberBot(c) && c.Kind != adsv1.KindView,
		c.LinkState == adsv1.LinkStateFailed && c.State == adsv1.StateActive:
		return 0
	case c.State == adsv1.StateActive:
		return 1
	case c.State == adsv1.StatePending:
		return 2
	case c.State == adsv1.StatePaused:
		return 3
	}
	return 4
}

func byUrgency(items []adsv1.Campaign) {
	sort.SliceStable(items, func(i, j int) bool { return urgency(items[i]) < urgency(items[j]) })
}

func (u *UI) help(c *botkit.Ctx) error {
	p := page.New("❓", t("ads.help.title")).
		Text(t("ads.help.steps")).
		Text(t("ads.help.safe")).
		More(t("ads.help.priceTitle"), t("ads.help.priceRule"), t("ads.help.priceExample"), t("ads.help.priceBots")).
		More(t("ads.help.viewTitle"), t("ads.help.view"))
	return show(c, p, botkit.NewKb().Screen("help").Row(u.crossRow()...).Row(btnMenu()))
}

func (u *UI) cancelledPage() *page.Page {
	return page.New("↩️", t("ads.cancelled.title")).Text(t("ads.cancelled.body"))
}

func (u *UI) cancelCmd(c *botkit.Ctx) error {
	_ = c.ClearFlow()
	return c.ReplyScreen(u.cancelledPage(), u.menuKb())
}

func (u *UI) cancelBtn(c *botkit.Ctx) error {
	_ = c.ClearFlow()
	return c.EditScreen(u.cancelledPage(), u.menuKb())
}

// oldButton answers a button from a message sent by an older version of the
// bot (or one that no longer exists): never silence.
func (u *UI) oldButton(c *botkit.Ctx) error {
	_ = c.ClearFlow()
	return c.EditScreen(page.New("⚠️", t("ads.old.title")).Text(t("ads.old.body")), u.menuKb())
}
