package botui

import (
	"strings"

	pbotv1 "github.com/mrjvadi/platform-contracts/pbot/v1"
	"github.com/mrjvadi/platform-sdk-go/botkit"
	"github.com/mrjvadi/platform-sdk-go/botkit/pbot"
	"github.com/mrjvadi/products/kit/botbuttons"
)

// flows are the conversation steps, for the coverage test.
var flows = []string{flowChat, flowTitle, flowPrice, flowFund,
	flowViewTitle, flowViewCreative, flowViewButtons, flowViewPrice}

// The retry buttons of a confirmation whose answer never came. They run the
// same handler as the first press, with the same key, and no switch closes
// them: the person has already confirmed.
const (
	retrySuffix = "re:"
	retryCreate = "nok:" + retrySuffix
	retryView   = "nvok:" + retrySuffix
	retryFund   = "fok:" + retrySuffix
	retryPause  = "pok:" + retrySuffix
)

const (
	whyMine      = "the person's own campaigns and balance are never closed"
	whyStopSpend = "stopping spend and returning unspent budget stays open"
	whyConfirmed = "already confirmed by the user; the same idempotency key"
	whyJoin      = "asking the join wall again"
	whyNav       = "navigation and help"
)

// Switches is which switch closes which route of the ads bot. Resuming a
// paused campaign shares its buttons with pausing, so it is closed inside the
// pause handlers, by the funding switch. Running campaigns and adsd's notices
// are not reached by any switch.
var Switches = pbot.Gate{
	Keys: map[string]string{
		"cmd:new": pbotv1.KeyNewCampaign, "cb:nw": pbotv1.KeyNewCampaign, "cb:nj": pbotv1.KeyNewCampaign,
		"cb:nvw": pbotv1.KeyNewCampaign, "cb:nb0": pbotv1.KeyNewCampaign, "cb:nt": pbotv1.KeyNewCampaign,
		"cb:nok:": pbotv1.KeyNewCampaign, "cb:nvok:": pbotv1.KeyNewCampaign,
		"step:" + flowChat: pbotv1.KeyNewCampaign, "step:" + flowTitle: pbotv1.KeyNewCampaign,
		"step:" + flowPrice: pbotv1.KeyNewCampaign, "step:" + flowViewTitle: pbotv1.KeyNewCampaign,
		"step:" + flowViewCreative: pbotv1.KeyNewCampaign, "step:" + flowViewButtons: pbotv1.KeyNewCampaign,
		"step:" + flowViewPrice: pbotv1.KeyNewCampaign,

		"cb:fd:": pbotv1.KeyFundCampaign, "cb:fok:": pbotv1.KeyFundCampaign,
		"step:" + flowFund: pbotv1.KeyFundCampaign,

		"cb:rp:": pbotv1.KeyReports,
	},
	Exempt: map[string]string{
		"cmd:start": whyNav, "cmd:menu": whyNav, "cmd:help": whyNav, "cmd:cancel": whyNav, "cmd:*": whyNav,
		"cb:menu": whyNav, "cb:x": whyNav, "cb:": whyNav, "cb:help": whyNav, "text": whyNav,
		"cmd:campaigns": whyMine, "cmd:balance": whyMine, "cb:bal": whyMine, "cb:list:": whyMine,
		"cb:c:": whyMine, "cb:rc:": whyMine,
		"cb:ps:": whyStopSpend, "cb:pok:": whyStopSpend, "cb:dl:": whyStopSpend, "cb:dok:": whyStopSpend,
		"cb:" + pbot.CbJoined:    whyJoin,
		"cb:" + botbuttons.Route: "the operator's own button, which only shows their message",
		"cb:" + retryCreate:      whyConfirmed, "cb:" + retryView: whyConfirmed,
		"cb:" + retryFund: whyConfirmed, "cb:" + retryPause: whyConfirmed,
	},
}

// closed is the text for a route that is closed now, or "".
func (u *UI) closed(route string) string { return u.cfg.Switches.Closed(Switches, route) }

// open reports whether a route is open now, for the buttons that lead to it.
func (u *UI) open(route string) bool { return u.closed(route) == "" }

// unless runs h when the route is open, for the /start links that lead to the
// same place as a gated button.
func (u *UI) unless(c *botkit.Ctx, route string, h botkit.Handler) error {
	if text := u.closed(route); text != "" {
		return c.Reply(text, kbHome())
	}
	if walled, err := u.cfg.Switches.Wall(c, Switches, route); walled || err != nil {
		return err
	}
	return h(c)
}

// retryData is the retry button for the confirm button being handled, or "".
func retryData(c *botkit.Ctx, token string) string {
	if c.Callback == nil {
		return ""
	}
	prefix, _, ok := strings.Cut(c.Callback.Data, ":")
	switch prefix += ":" + retrySuffix; prefix {
	case retryCreate, retryView, retryFund, retryPause:
		if d, err := botkit.Data(prefix, token); ok && err == nil {
			return d
		}
	}
	return ""
}
