// Package notify tells an advertiser, in Telegram, what happened to their
// campaign. It only sends: no polling, no getUpdates. Any process may send
// with a bot token while another one polls it, so adsd can use the token
// adsbot polls with.
package notify

import (
	"context"
	"errors"
	"log/slog"
	"strconv"
	"strings"

	adsv1 "github.com/mrjvadi/platform-contracts/ads/v1"
	"github.com/mrjvadi/platform-sdk-go/botkit"
	"github.com/mrjvadi/platform-sdk-go/botkit/fa"
	"github.com/mrjvadi/platform-sdk-go/botkit/page"
	"github.com/mrjvadi/platform-sdk-go/tg"

	"github.com/mrjvadi/ads/internal/service"
	"github.com/mrjvadi/ads/internal/texts"
)

var t = texts.T //nolint:gochecknoglobals // a shorthand for the catalogue

type v = texts.V

// Sender sends a screen; botkit.Sender is one.
type Sender interface {
	SendScreen(ctx context.Context, chatID int64, sc botkit.Screen, markup any) (tg.Message, error)
}

// Notifier sends decision notices.
type Notifier struct {
	api     Sender
	botName string // adsbot's username, for the pointer; may be empty
	// Live, when set, gives adsbot's username as it is now.
	Live func() string
	log  *slog.Logger
}

// New builds a notifier. A nil api makes Decided a no-op.
func New(api Sender, botUsername string, log *slog.Logger) *Notifier {
	if log == nil {
		log = slog.Default()
	}
	return &Notifier{api: api, botName: strings.TrimPrefix(strings.TrimSpace(botUsername), "@"), log: log}
}

// Decided is service.OnDecision's callback. A failed send is logged and
// never fails the decision.
func (n *Notifier) Decided(ctx context.Context, c adsv1.Campaign) {
	if n == nil || n.api == nil {
		return
	}
	uid, ok := userID(c.Advertiser)
	name := n.botName
	if n.Live != nil && n.Live() != "" {
		name = n.Live()
	}
	p, kb := Message(c, name)
	if !ok || p == nil {
		return
	}
	if _, err := n.api.SendScreen(ctx, uid, p, kb); err != nil {
		n.log.Warn("advertiser not notified", "campaign", c.ID, "err", err)
	}
}

// Readiness is service.OnReadiness's callback: the advertiser is told once
// that their channel needs a member bot (with the bots to add), and once more
// when it is covered. A failed send is logged and changes nothing.
func (n *Notifier) Readiness(ctx context.Context, c adsv1.Campaign, r adsv1.Readiness) {
	if n == nil || n.api == nil {
		return
	}
	uid, ok := userID(c.Advertiser)
	if !ok {
		return
	}
	p, kb := ReadinessMessage(c, r)
	if _, err := n.api.SendScreen(ctx, uid, p, kb); err != nil {
		n.log.Warn("advertiser not told about readiness", "campaign", c.ID, "err", err)
	}
}

// Gap tells the operators that a chat's member-bot is out, once per outage.
func (n *Notifier) Gap(ctx context.Context, admins []int64, g service.Gap) {
	n.operators(ctx, admins, GapMessage(g))
}

// LinkLimit tells the operators that a chat ran out of invite links.
func (n *Notifier) LinkLimit(ctx context.Context, admins []int64, chat int64, revoked int) {
	n.operators(ctx, admins, LinkLimitMessage(chat, revoked))
}

func (n *Notifier) operators(ctx context.Context, admins []int64, p *page.Page) {
	if n == nil || n.api == nil {
		return
	}
	for _, id := range admins {
		if _, err := n.api.SendScreen(ctx, id, p, nil); err != nil {
			n.log.Warn("operator not told", "err", err)
		}
	}
}

// LinkLimitMessage is the operator's notice of a chat out of invite links.
func LinkLimitMessage(chat int64, revoked int) *page.Page {
	return page.New("⚠️", t("ads.ops.linkLimit")).Text(t("ads.ops.linkLimitBody")).
		Card(page.Code(t("ads.ops.channel"), strconv.FormatInt(chat, 10)),
			page.KV(t("ads.ops.revoking"), fa.Int(int64(revoked))))
}

// GapMessage is the operator's notice of an outage.
func GapMessage(g service.Gap) *page.Page {
	rows := []page.Row{
		page.Code(t("ads.ops.channel"), strconv.FormatInt(g.ChatID, 10)),
		page.Strong(t("ads.ops.until"), fa.DateTime(g.ValidUntil)),
		page.KV(t("ads.ops.inside"), fa.Int(int64(g.Members))),
	}
	if g.RemovedBy != 0 {
		rows = append(rows, page.KVHTML(t("ads.ops.by"), botkit.Esc(g.RemovedByName)+" (<code>"+strconv.FormatInt(g.RemovedBy, 10)+"</code>)"))
	}
	if len(g.Campaigns) > 0 {
		rows = append(rows, page.KV(t("ads.ops.campaigns"), strings.Join(g.Campaigns, "، ")))
	}
	return page.New("⚠️", t("ads.ops.gap")).Card(rows...)
}

// AddReadiness adds to p what an advertiser does for a chat that is not
// covered: the warning and the numbered steps, or a line saying the list of
// bots is unavailable right now.
func AddReadiness(p *page.Page, r adsv1.Readiness) {
	addSteps(p.Warn(t("ads.ready.title")), r)
}

func addSteps(p *page.Page, r adsv1.Readiness) {
	if len(r.Bots) == 0 {
		p.Text(t("ads.ready.unavailable"))
		return
	}
	p.Text(t("ads.ready.steps"))
}

// ReadinessRows are the buttons under AddReadiness: one URL button per bot
// (least loaded first) and «بررسی دوباره» (callback rc:<id>, handled by adsbot).
func ReadinessRows(campaignID int64, r adsv1.Readiness) [][]tg.InlineKeyboardButton {
	rows := make([][]tg.InlineKeyboardButton, 0, len(r.Bots)+1)
	for _, b := range r.Bots {
		rows = append(rows, []tg.InlineKeyboardButton{botkit.URLBtn(t("ads.btn.bot", v{"name": b.Username}), b.AddURL)})
	}
	return append(rows, []tg.InlineKeyboardButton{botkit.Btn(t("ads.btn.recheck"), "rc:"+strconv.FormatInt(campaignID, 10))})
}

func readinessKb(campaignID int64, r adsv1.Readiness) *tg.InlineKeyboardMarkup {
	kb := botkit.NewKb()
	for _, row := range ReadinessRows(campaignID, r) {
		kb.Row(row...)
	}
	return kb.Markup()
}

// ReadinessMessage is the push notice on a transition: while the chat is not
// covered, the warning, that nothing is spent, and the bots to add; once it
// is, «کمپین فعال شد».
func ReadinessMessage(c adsv1.Campaign, r adsv1.Readiness) (*page.Page, *tg.InlineKeyboardMarkup) {
	named := v{"title": c.Title}
	if r.State == adsv1.ReadinessCovered {
		if c.LinkState != "" {
			return page.New("⌛", t("ads.notice.botAdded")).Text(t("ads.notice.botAddedBody", named)), nil
		}
		return page.New("✅", t("ads.notice.covered")).Text(t("ads.notice.coveredBody", named)), nil
	}
	if g := c.Gap; g != nil && g.ReturnedAt == nil {
		p := page.New("⚠️", t("ads.notice.botLeft")).Text(t("ads.notice.botLeftBody", named)).
			Card(page.Strong(t("ads.notice.validUntil"), fa.DateTime(g.ValidUntil)),
				page.KV(t("ads.notice.membersThen"), fa.Int(int64(g.Members)))).
			Text(t("ads.notice.afterNote"))
		addSteps(p, r)
		return p, readinessKb(c.ID, r)
	}
	p := page.New("⚠️", t("ads.ready.title")).Text(t("ads.notice.needBot", named))
	addSteps(p, r)
	return p, readinessKb(c.ID, r)
}

// Message is the notice of a decision, nil for states that are not one: what
// happened, the details, and exactly one button to where the person goes next
// (the campaign page in adsbot; the top-up when it has no budget). The button
// is left out when adsbot's username is unknown.
func Message(c adsv1.Campaign, botUsername string) (*page.Page, *tg.InlineKeyboardMarkup) {
	var p *page.Page
	button, payload, primary := t("ads.btn.seeCampaign"), "c", false
	switch c.State {
	case adsv1.StateRejected:
		p = rejected(c)
	case adsv1.StateActive:
		p = approved(c)
	case adsv1.StateExhausted:
		p = page.New("✅", t("ads.notice.approved")).Text(t("ads.notice.noBudget", v{"title": c.Title}))
		button, payload, primary = t("ads.btn.fundNow"), "f", true
	default:
		return nil, nil
	}
	if botUsername == "" {
		return p, nil
	}
	l, err := botkit.DeepLink(botUsername, payload+strconv.FormatInt(c.ID, 10))
	if err != nil {
		return p, nil
	}
	b := botkit.URLBtn(button, l)
	if primary {
		b.Style = botkit.StylePrimary
	}
	return p, botkit.NewKb().Row(b).Markup()
}

func rejected(c adsv1.Campaign) *page.Page {
	p := page.New("🔴", t("ads.notice.rejected")).Text(t("ads.notice.rejectedBody", v{"title": c.Title}))
	var rows []page.Row
	if note := strings.TrimSpace(c.Note); note != "" {
		rows = append(rows, page.KV(t("ads.notice.why"), note))
	}
	if c.Refunded.Minor > 0 {
		rows = append(rows, page.Strong(t("ads.card.refunded"), fa.Amount(c.Refunded.Minor, 9, c.Refunded.Asset)))
	}
	p.Card(rows...)
	if c.Refunded.Minor > 0 {
		p.Note(t("ads.next.rejectedRefunded"))
	}
	return p
}

func approved(c adsv1.Campaign) *page.Page {
	named := v{"title": c.Title}
	p := page.New("✅", t("ads.notice.approved"))
	switch {
	case c.Kind == adsv1.KindView:
		return p.Text(t("ads.notice.running", named)).Note(t("ads.notice.viewNext"))
	case c.Readiness != adsv1.ReadinessCovered:
		return p.Text(t("ads.notice.waitBot", named))
	}
	return p.Text(t("ads.notice.running", named)).Note(t("ads.notice.runningNext"))
}

func userID(party string) (int64, bool) {
	s, ok := strings.CutPrefix(party, "user:")
	if !ok {
		return 0, false
	}
	var n int64
	for _, r := range s {
		if r < '0' || r > '9' {
			return 0, false
		}
		n = n*10 + int64(r-'0')
	}
	return n, n != 0
}

// EndedMessage is the notice that a limit ended a campaign.
func EndedMessage(title, reason string) (*page.Page, *tg.InlineKeyboardMarkup) {
	why := map[string]string{
		adsv1.EndMembers: "ads.notice.endMembers", adsv1.EndViewers: "ads.notice.endViewers", adsv1.EndTime: "ads.notice.endTime",
	}[reason]
	if why != "" {
		why = t(why)
	}
	p := page.New("📣", t("ads.notice.ended")).
		Text(t("ads.notice.endedBody", v{"title": title, "why": why})).
		Text(t("ads.notice.endMoney")).
		Note(t("ads.notice.endNext"))
	return p, botkit.NewKb().Row(botkit.Btn(t("ads.btn.list"), "list:0")).Markup()
}

// Ended is service.OnEnded's callback: a limit ended the campaign. Nothing is
// taken back by itself; the advertiser is told how to get the rest. An error
// means the notice is to be tried again; a person who blocked the bot is not.
func (n *Notifier) Ended(ctx context.Context, advertiser, title, reason string) error {
	if n == nil || n.api == nil {
		return nil
	}
	uid, ok := userID(advertiser)
	if !ok {
		return nil // the platform's own campaign
	}
	p, kb := EndedMessage(title, reason)
	_, err := n.api.SendScreen(ctx, uid, p, kb)
	var api *tg.APIError
	if errors.As(err, &api) && api.IsBlocked() {
		n.log.Warn("advertiser blocked the bot", "err", err)
		return nil
	}
	return err
}
