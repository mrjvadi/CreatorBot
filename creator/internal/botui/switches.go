package botui

import (
	pbotv1 "github.com/mrjvadi/platform-contracts/pbot/v1"
	"github.com/mrjvadi/platform-sdk-go/botkit"
	"github.com/mrjvadi/platform-sdk-go/botkit/pbot"
	"github.com/mrjvadi/products/kit/botbuttons"
)

// flows are the conversation steps, for the coverage test.
var flows = []string{flowBuy}

// The retry buttons of a confirmation whose answer never came. They run the
// same handler as the first press and no switch closes them: the person has
// already confirmed.
const (
	retryBuy   = cbBuyOK + "re:"
	retryRenew = cbRenewOK + "re:"
)

const (
	whyMine      = "the person's own bots, purchases and balance are never closed"
	whyStopBill  = "switching auto renewal off stops future charges"
	whyConfirmed = "already confirmed by the user; the same idempotency key"
	whyJoin      = "asking the join wall again"
	whyNav       = "navigation and help"
)

// Switches is which switch closes which route of the creator bot. Renewing a
// bot keeps it from expiring, so only "bot stopped" closes it, never "no new
// sales". creatord's auto renewal and provisioning are not reached at all.
var Switches = pbot.Gate{
	Keys: map[string]string{
		"cb:" + cbShop: pbotv1.KeyShop, "cb:" + cbProduct: pbotv1.KeyShop, "cb:" + cbPlan: pbotv1.KeyShop,
		"cb:" + cbBuy: pbotv1.KeyShop, "cb:" + cbBuyOK: pbotv1.KeyShop, "step:" + flowBuy: pbotv1.KeyShop,

		"cb:" + cbRenew: pbotv1.KeyActive, "cb:" + cbRenewOK: pbotv1.KeyActive,

		"cb:" + cbPackages: pbotv1.KeyPackages,

		"cb:" + cbResume: pbotv1.KeyBotSettings, "cb:" + cbResumeOK: pbotv1.KeyBotSettings,

		"cmd:panel_login": pbotv1.KeyPanelLink, "cmd:panel_password": pbotv1.KeyPanelLink,
		"cb:" + cbPanelEnter: pbotv1.KeyPanelLink,
	},
	Exempt: map[string]string{
		"cmd:start": whyNav, "cmd:menu": whyNav, "cmd:help": whyNav, "cmd:cancel": whyNav,
		"cb:" + cbHome: whyNav, "cb:" + cbNoop: whyNav, "cb:": whyNav, "text": whyNav,
		"cb:" + cbStatus: whyMine, "cb:" + cbBots: whyMine, "cb:" + cbBot: whyMine,
		"cb:" + cbPurchases: whyMine, "cb:" + cbWallet: whyMine,
		"cb:" + cbCancel: whyStopBill, "cb:" + cbCancelOK: whyStopBill,
		"cb:" + pbot.CbJoined:    whyJoin,
		"cb:" + botbuttons.Route: "the operator's own button, which only shows their message",
		"cb:" + retryBuy:         whyConfirmed, "cb:" + retryRenew: whyConfirmed,
	},
}

// open reports whether a route is open now, for the buttons that lead to it.
func (u *UI) open(route string) bool { return u.switches.Closed(Switches, route) == "" }

// unless runs h when the route is open, for the /start links that lead to the
// same place as a gated command or button.
func (u *UI) unless(c *botkit.Ctx, route string, h botkit.Handler) error {
	if text := u.switches.Closed(Switches, route); text != "" {
		return c.Reply(text, botkit.NewKb().Screen("nav").Row(botkit.Home(cbHome)))
	}
	if walled, err := u.switches.Wall(c, Switches, route); walled || err != nil {
		return err
	}
	return h(c)
}

// guard is the switches' gate, plus this bot's own rule: a message refused in
// the middle of a purchase may be the rented bot's token and must not stay.
func (u *UI) guard() func(*botkit.Ctx, string) (bool, error) {
	gate := u.switches.Guard(Switches)
	return func(c *botkit.Ctx, route string) (bool, error) {
		handled, err := gate(c, route)
		if handled && route == "step:"+flowBuy && c.Message != nil {
			u.deleteMessage(c)
		}
		return handled, err
	}
}

// askAgain answers a confirmed payment whose outcome is unknown: the token is
// given back under the same key, on a button no switch closes.
func (u *UI) askAgain(c *botkit.Ctx, red botkit.Redemption, prefix string, cause error) error {
	if err := c.Bot.Tokens().Restore(c.Context(), red); err != nil {
		c.Log.Warn("could not give the confirm token back")
		return cause
	}
	data, err := botkit.Data(prefix, red.Token)
	if err != nil {
		return cause
	}
	return c.ReplyScreen(errPage(u.humanize(c, cause)), botkit.NewKb().Screen("ask_again").
		Row(botkit.BtnPrimary(pbot.TextAgain, data)).Row(botkit.Home(cbHome)))
}
