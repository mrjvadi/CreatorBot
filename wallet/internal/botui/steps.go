package botui

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/mrjvadi/platform-sdk-go/botkit"
	"github.com/mrjvadi/platform-sdk-go/botkit/fa"
	"github.com/mrjvadi/platform-sdk-go/botkit/page"

	"github.com/mrjvadi/wallet/internal/tonaddr"
)

// step routes a typed message to the flow it continues.
func (u *UI) step(c *botkit.Ctx, f botkit.Flow) error {
	if t := strings.TrimSpace(c.Text()); t == cancelWord || t == oldCancelWord {
		return u.cancel(c)
	}
	switch f.Name {
	case flowTopup:
		return u.stepTopup(c)
	case flowSendAmt:
		return u.stepSendAmount(c)
	case flowSendTo:
		return u.stepSendTo(c, f)
	case flowWdAmt:
		return u.stepWdAmount(c)
	case flowWdAddr:
		return u.stepWdAddr(c, f)
	case flowWdMemo:
		return u.stepWdMemo(c, f)
	}
	_ = c.ClearFlow()
	return botkit.ErrExpired
}

func (u *UI) stepTopup(c *botkit.Ctx) error {
	p, err := ParseTON(c.Text())
	if err != nil {
		return retype(c, eBadAmount, navKb("m:topup"))
	}
	return u.topupAsk(c, p)
}

// sendRefusal is why walletd would turn this amount away, "" when it would not
// or the limits cannot be read.
func (u *UI) sendRefusal(c *botkit.Ctx, minor int64) string {
	l := u.limits(c, true)
	switch {
	case l == nil:
		return ""
	case minor > l.P2PMaxPerTransfer.Minor():
		return sprintf(eOverMax, FormatAmount(l.P2PMaxPerTransfer))
	case l.P2PDailyRemaining != nil && minor > l.P2PDailyRemaining.Minor():
		return sprintf(eOverLeft, FormatAmount(*l.P2PDailyRemaining))
	}
	return ""
}

func (u *UI) stepSendAmount(c *botkit.Ctx) error {
	p, err := ParseTON(c.Text())
	if err != nil {
		return retype(c, eBadAmount, navKb(""))
	}
	if why := u.sendRefusal(c, p.Minor()); why != "" {
		return retype(c, why, navKb(""))
	}
	if err := c.SetFlow(flowSendTo, sendFlow{Minor: p.Minor()}); err != nil {
		return err
	}
	kb := botkit.NewReplyKb().
		Row(botkit.PickUserBtn(bPickUser, pickRequestID)).
		Row(botkit.TextBtn(cancelWord)).
		Placeholder(sIDHint)
	return c.ReplyScreen(page.New("🔁", sprintf(tSendAmount, FormatAmount(p.Amount()))).Text(sChoose), kb)
}

func (u *UI) stepSendTo(c *botkit.Ctx, f botkit.Flow) error {
	var d sendFlow
	if err := f.Decode(&d); err != nil || d.Minor <= 0 {
		_ = c.ClearFlow()
		return botkit.ErrExpired
	}
	var (
		to   int64
		name string
	)
	if su, ok := botkit.SharedUser(c.Message, pickRequestID); ok {
		to, name = su.UserID, displayName(su.FirstName, su.LastName)
	} else if id, ok := ParseUserID(c.Text()); ok {
		to = id
	} else {
		return retype(c, eBadRecipient, nil)
	}
	if to == c.UserID {
		return retype(c, eSelf, nil)
	}
	_ = c.ClearFlow()
	return u.sendConfirmScreen(c, d.Minor, to, name)
}

func (u *UI) stepWdAmount(c *botkit.Ctx) error {
	p, err := ParseTON(c.Text())
	if err != nil {
		return retype(c, eBadAmount, navKb("m:wd"))
	}
	if l := u.limits(c, false); l != nil && p.Minor() < l.WithdrawMin.Minor() {
		return retype(c, sprintf(eBelowMin, FormatAmount(l.WithdrawMin)), navKb("m:wd"))
	}
	if err := c.SetFlow(flowWdAddr, wdFlow{Minor: p.Minor()}); err != nil {
		return err
	}
	return c.ReplyScreen(page.New("📤", sprintf(tWdAmount, FormatAmount(p.Amount()))).Text(sWdAskAddress), navKb("m:wd"))
}

func (u *UI) stepWdAddr(c *botkit.Ctx, f botkit.Flow) error {
	var d wdFlow
	if err := f.Decode(&d); err != nil || d.Minor <= 0 {
		_ = c.ClearFlow()
		return botkit.ErrExpired
	}
	addr := strings.TrimSpace(c.Text())
	if _, err := tonaddr.Parse(addr); err != nil {
		return retype(c, eBadAddress, navKb("m:wd"))
	}
	if err := c.SetFlow(flowWdMemo, wdFlow{Minor: d.Minor, Addr: addr}); err != nil {
		return err
	}
	return c.ReplyScreen(page.New("📤", tWdMemo).Text(sWdAskMemo).Warn(sWdMemoWarn),
		botkit.NewKb().Screen("wd_memo").Row(botkit.Btn(bNoMemo, "wd:nomemo")).Row(botkit.Btn(bCancel, "m:home")))
}

func validMemo(s string) bool {
	if len(s) > maxMemoBytes || !utf8.ValidString(s) {
		return false
	}
	for _, r := range s {
		if unicode.IsControl(r) {
			return false
		}
	}
	return true
}

func (u *UI) stepWdMemo(c *botkit.Ctx, f botkit.Flow) error {
	var d wdFlow
	if err := f.Decode(&d); err != nil || d.Minor <= 0 || d.Addr == "" {
		_ = c.ClearFlow()
		return botkit.ErrExpired
	}
	memo := strings.TrimSpace(c.Text())
	again := botkit.NewKb().Screen("wd_memo").Row(botkit.Btn(bNoMemo, "wd:nomemo")).Row(botkit.Btn(bCancel, "m:home"))
	if memo == "" {
		return retype(c, eMemoNotText, again)
	}
	if !validMemo(memo) {
		// A Persian letter takes two bytes of the limit, a Latin one takes one.
		return retype(c, sprintf(eBadMemo, fa.Int(maxMemoBytes/2), fa.Int(maxMemoBytes)), again)
	}
	_ = c.ClearFlow()
	return u.wdConfirmScreen(c, wdPayload{Minor: d.Minor, Addr: d.Addr, Memo: memo})
}
