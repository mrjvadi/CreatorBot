package botui

import (
	"github.com/mrjvadi/platform-sdk-go/botkit"
	"github.com/mrjvadi/platform-sdk-go/botkit/fa"
	"github.com/mrjvadi/platform-sdk-go/botkit/page"

	adsv1 "github.com/mrjvadi/platform-contracts/ads/v1"
)

// The campaign as a card: its status first, then the figures, then what is
// wrong or what comes next. The campaign's own page and every page that
// reports a change to it use this one body.

func kindIcon(c adsv1.Campaign) string {
	if c.Kind == adsv1.KindView {
		return "🖼"
	}
	return "📣"
}

// campaignPage is the campaign's own page.
func campaignPage(c adsv1.Campaign) *page.Page {
	return campaignBody(page.New(kindIcon(c), c.Title), c, false)
}

// campaignBody adds the campaign to p; named puts its title into the card,
// for a page whose own title is something else.
func campaignBody(p *page.Page, c adsv1.Campaign, named bool) *page.Page {
	p.Text(statusLine(c))
	var rows []page.Row
	if named {
		rows = append(rows, page.KV(t("ads.card.campaign"), c.Title))
	}
	rows = append(rows, figureRows(c)...)
	rows = append(rows, termRows(c)...)
	p.Card(rows...)
	// a chat that is not covered is said by the page itself (AddReadiness), and
	// no next step may promise members meanwhile.
	if !warnings(p, c) && !needsMemberBot(c) && c.LinkState == "" {
		if next := nextStep(c); next != "" {
			p.Note(next)
		}
	}
	return p
}

// statusLine is the dot and the words of where the campaign stands.
func statusLine(c adsv1.Campaign) string {
	if waiting(c) {
		return fa.Status(fa.DotGrace, statusWords(c))
	}
	return fa.Status(stateDot(c.State), statusWords(c))
}

// waiting is an active campaign that cannot be placed yet: it does not claim
// to be running.
func waiting(c adsv1.Campaign) bool {
	return c.State == adsv1.StateActive && (needsMemberBot(c) || c.LinkState != "")
}

func statusWords(c adsv1.Campaign) string {
	switch {
	case !waiting(c):
		return stateWords(c.State)
	case needsMemberBot(c):
		return t("ads.state.waitingBot")
	}
	return t("ads.state.waitingLink")
}

// started reports whether there is anything to count yet.
func started(c adsv1.Campaign) bool { return c.Spent.Minor > 0 || c.Joined > 0 || c.Views > 0 }

func figureRows(c adsv1.Campaign) []page.Row {
	if !started(c) {
		if left := remaining(c); left > 0 {
			return []page.Row{page.KV(t("ads.card.ready"), Format(left, assetOf(c)))}
		}
		return nil
	}
	var rows []page.Row
	if c.Kind == adsv1.KindView {
		rows = append(rows, page.Strong(t("ads.card.viewers"), people(c.Views)))
	} else {
		rows = append(rows, page.Strong(t("ads.card.joined"), people(c.Joined)), page.KV(t("ads.card.inside"), people(c.Members)))
	}
	rows = append(rows, page.KV(t("ads.card.spent"), spentOf(c)))
	if bar := progressBar(c.Spent.Minor, c.Budget.Minor); bar != "" {
		rows = append(rows, page.KV(t("ads.card.progress"), bar))
	}
	return append(rows, page.KV(t("ads.card.left"), Format(remaining(c), assetOf(c))))
}

func termRows(c adsv1.Campaign) []page.Row {
	price := "ads.card.price"
	if c.Kind == adsv1.KindView {
		price = "ads.card.priceViews"
	}
	var rows []page.Row
	if c.State == adsv1.StateRejected && c.Note != "" {
		rows = append(rows, page.KV(t("ads.card.reason"), c.Note))
	}
	rows = append(rows, page.KV(t(price), Format(c.PricePer100.Minor, assetOf(c))))
	if c.Refunded.Minor > 0 {
		rows = append(rows, page.KV(t("ads.card.refunded"), Format(c.Refunded.Minor, assetOf(c))))
	}
	if !c.CreatedAt.IsZero() {
		rows = append(rows, page.KV(t("ads.card.created"), fa.Date(c.CreatedAt)))
	}
	return rows
}

func people(n int) string { return t("ads.menu.people", v{"n": fa.Int(int64(n))}) }

// warnings adds what stands in the campaign's way and reports whether there
// was anything: the numbers that stop when the member bot left, and a join
// link that is not there yet.
func warnings(p *page.Page, c adsv1.Campaign) bool {
	found := false
	if g := c.Gap; g != nil {
		found = true
		if g.ReturnedAt == nil {
			p.Warn(t("ads.gap.gone", v{"until": fa.DateTime(g.ValidUntil)}))
		} else {
			p.Text(t("ads.gap.checking", v{"done": fa.Int(int64(g.Checked)), "total": fa.Int(int64(g.ToCheck))}))
		}
	}
	switch c.LinkState {
	case adsv1.LinkStatePending:
		p.Text(t("ads.link.pending"))
		found = true
	case adsv1.LinkStateFailed:
		p.Warn(t("ads.link.failed"))
		found = true
	}
	return found
}

// nextStep is the one line about what happens now or what to do.
func nextStep(c adsv1.Campaign) string {
	switch c.State {
	case adsv1.StatePending:
		return t("ads.next.pending")
	case adsv1.StateActive:
		if c.Kind == adsv1.KindView {
			return t("ads.next.activeView")
		}
		return t("ads.next.activeJoin")
	case adsv1.StatePaused:
		return t("ads.next.paused")
	case adsv1.StateExhausted:
		if c.Budget.Minor == 0 {
			return t("ads.next.noBudget")
		}
		return t("ads.next.exhausted")
	case adsv1.StateRejected:
		if c.Refunded.Minor > 0 {
			return t("ads.next.rejectedRefunded")
		}
		return t("ads.next.rejected")
	}
	return ""
}

// errPage is a failure: what happened, under a short title. text may carry
// the support code's markup.
func errPage(title, html string) *page.Page {
	return page.New("⚠️", title).TextHTML(html)
}

// show sends a screen in place of the pressed message, or as a new one when
// the update is a message (a command or a deep link).
func show(c *botkit.Ctx, s botkit.Screen, kb *botkit.Kb) error {
	if c.Callback != nil {
		return c.EditScreen(s, kb)
	}
	return c.ReplyScreen(s, kb)
}
