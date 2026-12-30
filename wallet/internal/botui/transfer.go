package botui

import (
	"strconv"
	"strings"

	moneyv1 "github.com/mrjvadi/platform-contracts/money/v1"
	walletv1 "github.com/mrjvadi/platform-contracts/wallet/v1"
	"github.com/mrjvadi/platform-sdk-go/botkit"
	"github.com/mrjvadi/platform-sdk-go/botkit/page"
)

func (u *UI) sendStart(c *botkit.Ctx) error {
	if err := c.SetFlow(flowSendAmt, struct{}{}); err != nil {
		return err
	}
	p := page.New("🔁", tSendTitle).Text(sSendAsk)
	if l := u.limits(c, true); l == nil {
		p.Text(sTermsUnread)
	} else {
		left := page.KV(lDailyCap, FormatAmount(l.P2PDailyCap))
		if l.P2PDailyRemaining != nil {
			left = page.KV(lDailyLeft, FormatAmount(*l.P2PDailyRemaining))
		}
		p.Card(page.KV(lPerTransfer, FormatAmount(l.P2PMaxPerTransfer)), left)
	}
	return show(c, p.Note(sSendRules), navKb(""))
}

type sendFlow struct {
	Minor int64 `json:"m"`
}

type sendPayload struct {
	Minor int64  `json:"m"`
	To    int64  `json:"to"`
	Name  string `json:"n,omitempty"`
}

func displayName(f, l string) string {
	return strings.TrimSpace(f + " " + l)
}

// recipientLabel is the name when known, then the id in <code>.
func recipientLabel(name string, id int64) string {
	s := "<code>" + strconv.FormatInt(id, 10) + "</code>"
	if name != "" {
		s = botkit.Esc(name) + " · " + s
	}
	return s
}

// termsAfter is the limits as they stand once minor has been sent.
func termsAfter(l walletv1.LimitsReply, minor int64) []page.Row {
	perTransfer := page.KV(lPerTransfer, FormatAmount(l.P2PMaxPerTransfer))
	if l.P2PDailyRemaining == nil {
		return []page.Row{perTransfer, page.KV(lDailyCap, FormatAmount(l.P2PDailyCap))}
	}
	return []page.Row{perTransfer, page.KV(lLeftAfter, FormatTON(max(l.P2PDailyRemaining.Minor()-minor, 0)))}
}

func (u *UI) sendConfirmScreen(c *botkit.Ctx, minor, to int64, name string) error {
	// the reply keyboard (picker) goes away before the inline confirm appears
	if err := c.ReplyScreen(page.New("👤", sChosen), botkit.RemoveKb()); err != nil {
		c.Log.Debug("removing the reply keyboard failed", "err", err)
	}
	data, err := c.IssueToken("sd:ok:", "p2p", sendPayload{Minor: minor, To: to, Name: name})
	if err != nil {
		return err
	}
	amount := FormatTON(minor)
	rows := []page.Row{page.Strong(lAmount, amount), page.KVHTML(lRecipient, recipientLabel(name, to))}
	l := u.limits(c, true)
	if l != nil {
		rows = append(rows, termsAfter(*l, minor)...)
	}
	p := page.New("🔁", sprintf(tSendAmount, amount)).Card(rows...)
	if l == nil {
		p.Text(sTermsUnread)
	}
	return c.ReplyScreen(p.Warn(sSendWarn),
		botkit.NewKb().Screen("send_confirm").Row(botkit.BtnSuccess(sprintf(bConfirmSend, amount), data)).Row(botkit.Btn(bCancel, "m:home")))
}

func (u *UI) sendConfirmed(c *botkit.Ctx) error {
	red, err := c.RedeemToken()
	if err != nil {
		return err
	}
	confirming(c)
	var pl sendPayload
	if err := red.Decode(&pl); err != nil {
		return botkit.ErrExpired
	}
	p, err := moneyv1.NewPositive(moneyv1.AssetTON, pl.Minor)
	if err != nil || pl.To <= 0 {
		return botkit.ErrExpired
	}
	// The sender is the authenticated Telegram user, never anything stored.
	reply, err := u.be.P2P(c.Context(), red.Key, c.UserID, pl.To, p)
	if err != nil {
		if retryable(err) {
			return u.uncertain(c, red, retrySend, sprintf(wTransfer, FormatTON(pl.Minor)))
		}
		return u.refuseResult(c, err, tSendFailed)
	}
	err = result(c, sentPage(pl, reply), botkit.NewKb().Screen("statement_home").Row(botkit.Btn(bStatement, "st:0"), botkit.Home("m:home")))
	// Once per transfer: the redeemed token is given back only while the
	// outcome is unknown, so this line is reached once. reply.Replayed says
	// that the retry after a timeout found the transfer done, and then nobody
	// has told the recipient yet.
	u.notifyRecipient(c, pl.To, pl.Minor)
	return err
}

func sentPage(pl sendPayload, reply walletv1.P2PReply) *page.Page {
	rows := []page.Row{page.Strong(lAmount, FormatTON(pl.Minor)), page.KVHTML(lRecipient, recipientLabel(pl.Name, pl.To))}
	if reply.DailyRemaining.Asset() != "" {
		rows = append(rows, page.KV(lDailyLeft, FormatAmount(reply.DailyRemaining)))
	}
	return page.New("✅", tSendDone).Card(rows...)
}

// notifyRecipient is best effort: the transfer already happened, and a user
// who never opened this bot cannot be messaged. Failure is a log line.
func (u *UI) notifyRecipient(c *botkit.Ctx, to, minor int64) {
	who := displayName(c.Callback.From.FirstName, "")
	if who == "" {
		who = sSomeone
	}
	p := page.New("💰", sprintf(tReceived, FormatTON(minor))).
		Card(page.KVHTML(lSender, recipientLabel(who, c.UserID))).
		Note(sAddedToBalance)
	if _, err := c.Bot.Sender().SendScreen(c.Context(), to, p, botkit.NewKb().Screen("notify_recipient").Row(botkit.Btn(bSeeBalance, "m:bal"))); err != nil {
		c.Log.Warn("could not notify the recipient of a transfer", "recipient", to, "err", err)
	}
}
