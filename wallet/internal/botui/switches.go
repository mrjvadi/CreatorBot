package botui

import (
	pbotv1 "github.com/mrjvadi/platform-contracts/pbot/v1"
	"github.com/mrjvadi/platform-sdk-go/botkit/pbot"
	"github.com/mrjvadi/products/kit/botbuttons"
)

// flows are the conversation steps, for the coverage test.
var flows = []string{flowTopup, flowSendAmt, flowSendTo, flowWdAmt, flowWdAddr, flowWdMemo}

// The retry buttons of a confirmation whose answer never came. They run the
// same handler as the first press and no switch closes them: the person has
// already confirmed.
const (
	retrySend     = "sd:re:"
	retryWithdraw = "wd:re:"
)

const (
	whyMoneyOut  = "seeing the balance and history of one's own money is never closed"
	whyRequests  = "earlier requests and their results stay visible"
	whyCancel    = "cancelling a withdrawal returns the money"
	whyConfirmed = "already confirmed by the user; the same idempotency key"
	whyJoin      = "asking the join wall again"
	whyNav       = "navigation and help"
	whyOwn       = "the operator's own button, which only shows their message"
)

// Switches is which switch closes which route of the wallet bot. Nothing here
// stops money that was already accepted: holds, payouts and their notices are
// walletd's and the notice loop's, which no switch reaches.
var Switches = pbot.Gate{
	Keys: map[string]string{
		"cmd:topup": pbotv1.KeyTopup, "cb:m:topup": pbotv1.KeyTopup, "cb:tp:q:": pbotv1.KeyTopup,
		"cb:tp:ok:": pbotv1.KeyTopup, "step:" + flowTopup: pbotv1.KeyTopup,

		"cb:m:send": pbotv1.KeyTransfer, "cb:sd:ok:": pbotv1.KeyTransfer,
		"step:" + flowSendAmt: pbotv1.KeyTransfer, "step:" + flowSendTo: pbotv1.KeyTransfer,

		"cb:wd:new": pbotv1.KeyWithdraw, "cb:wd:nomemo": pbotv1.KeyWithdraw, "cb:wd:ok:": pbotv1.KeyWithdraw,
		"step:" + flowWdAmt: pbotv1.KeyWithdraw, "step:" + flowWdAddr: pbotv1.KeyWithdraw, "step:" + flowWdMemo: pbotv1.KeyWithdraw,
	},
	Exempt: map[string]string{
		"cmd:start": whyNav, "cmd:menu": whyNav, "cmd:help": whyNav, "cmd:cancel": whyNav,
		"cb:m:home": whyNav, "cb:x:": whyNav, "cb:noop": whyNav, "cb:": whyNav, "text": whyNav,
		"cmd:balance": whyMoneyOut, "cb:m:bal": whyMoneyOut, "cb:st:": whyMoneyOut,
		"cb:tp:list": whyRequests, "cb:tp:show:": whyRequests, "cb:m:wd": whyRequests, "cb:wl:": whyRequests,
		"cb:wc:ask:": whyCancel, "cb:wc:ok:": whyCancel,
		"cb:" + pbot.CbJoined:    whyJoin,
		"cb:" + botbuttons.Route: whyOwn,
		"cb:" + retrySend:        whyConfirmed, "cb:" + retryWithdraw: whyConfirmed,
	},
}

// open reports whether a route is open now, for the buttons that lead to it.
func (u *UI) open(route string) bool { return u.cfg.Switches.Closed(Switches, route) == "" }
