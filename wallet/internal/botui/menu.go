package botui

import (
	"context"
	"time"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
	moneyv1 "github.com/mrjvadi/platform-contracts/money/v1"
	walletv1 "github.com/mrjvadi/platform-contracts/wallet/v1"
	"github.com/mrjvadi/platform-sdk-go/botkit"
	"github.com/mrjvadi/platform-sdk-go/botkit/fa"
	"github.com/mrjvadi/platform-sdk-go/botkit/page"
	"github.com/mrjvadi/platform-sdk-go/tg"
)

// menuBalanceWait is how long the menu waits for the balance before it comes
// without one: the menu is the way to everything and must not stall.
const menuBalanceWait = 1500 * time.Millisecond

func (u *UI) linksRow() []tg.InlineKeyboardButton {
	var links []tg.InlineKeyboardButton
	if l := siblingURL(u.cfg.CreatorURL, u.cfg.CreatorName); l != "" {
		links = append(links, botkit.URLBtn(bBots, l))
	}
	if l := siblingURL(u.cfg.AdsURL, u.cfg.AdsName); l != "" {
		links = append(links, botkit.URLBtn(bAds, l))
	}
	return links
}

// siblingURL is the link to the bot name names now, else url.
func siblingURL(url string, name func() string) string {
	if name != nil && name() != "" {
		if l, err := botkit.DeepLink(name(), ""); err == nil {
			return l
		}
	}
	return url
}

func (u *UI) topupBtn() tg.InlineKeyboardButton {
	if !u.open("cb:m:topup") {
		return botkit.Btn(bTopups, "tp:list")
	}
	return botkit.BtnPrimary(bTopup, "m:topup")
}

func (u *UI) menuKb() *botkit.Kb {
	money := []tg.InlineKeyboardButton{botkit.Btn(bWd, "m:wd")}
	if u.open("cb:m:send") {
		money = append([]tg.InlineKeyboardButton{botkit.Btn(bSend, "m:send")}, money...)
	}
	kb := botkit.NewKb().Screen("home").
		Row(botkit.Btn(bBalance, "m:bal"), botkit.Btn(bStatement, "st:0")).
		Row(u.topupBtn()).
		Row(money...)
	return kb.Row(u.linksRow()...)
}

func balanceOf(r walletv1.BalanceReply, a moneyv1.Asset) moneyv1.Amount {
	for _, x := range r.PerAsset {
		if x.Asset() == a {
			return x
		}
	}
	return moneyv1.Zero(a)
}

func creditText(a moneyv1.Amount) string { return fa.Amount(a.Minor(), decimalsOf(a.Asset()), "") }

// menuPage shows the person's own money. It never shows a zero it did not
// read: without an answer there is no number. welcome adds the one line about
// the bot for someone whose wallet is still empty.
func (u *UI) menuPage(c *botkit.Ctx, welcome bool) *page.Page {
	p := page.New("💰", tMenuTitle)
	ctx, cancel := context.WithTimeout(c.Context(), menuBalanceWait)
	defer cancel()
	r, err := u.be.Balance(ctx, c.UserID)
	if err != nil {
		c.Log.Warn("menu without a balance", "err", err)
		return p.Text(sBalanceUnread)
	}
	ton, credit := balanceOf(r, moneyv1.AssetTON), balanceOf(r, moneyv1.AssetCredit)
	if welcome && ton.Minor() == 0 && credit.Minor() == 0 {
		p.Text(sFirstStart)
	}
	rows := []page.Row{page.Strong(lBalance, FormatAmount(ton))}
	if credit.Minor() != 0 {
		rows = append(rows, page.KV(lCredit, creditText(credit)))
	}
	return p.Card(rows...)
}

func (u *UI) start(c *botkit.Ctx) error {
	ctx, cancel := context.WithTimeout(c.Context(), 4*time.Second)
	sender := c.Sender()
	err := u.be.RecordStart(ctx, c.UserID, creatorv1.TelegramProfile{
		FirstName: sender.FirstName, LastName: sender.LastName, Username: sender.Username})
	cancel()
	if err != nil {
		c.Log.Warn("wallet start registration failed", "err", err)
		return c.ReplyScreen(page.New("⚠️", tStartFailed).TextHTML(sStartFailed), nil)
	}
	// A deep link payload is untrusted text: only the one value we know is
	// acted on; anything else is the plain menu.
	if p, ok := botkit.StartPayload(c.Text()); ok && p == PayloadTopup && u.open("cmd:topup") {
		if walled, err := u.cfg.Switches.Wall(c, Switches, "cmd:topup"); walled || err != nil {
			return err
		}
		return u.topupStart(c)
	}
	return c.ReplyScreen(u.menuPage(c, true), u.menuKb())
}

func (u *UI) home(c *botkit.Ctx) error {
	_ = c.ClearFlow()
	return show(c, u.menuPage(c, false), u.menuKb())
}

func (u *UI) help(c *botkit.Ctx) error {
	kb := botkit.NewKb().Screen("help")
	if l := u.linksRow(); len(l) > 0 {
		kb.Row(l...)
	}
	kb.Row(botkit.Home("m:home"))
	return show(c, page.New("❓", tHelpTitle).TextHTML(sHelp).TextHTML("<i>"+sHelpCancel+"</i>"), kb)
}

// cancel is /cancel: drop the current flow, take the reply keyboard away, and
// show the menu.
func (u *UI) cancel(c *botkit.Ctx) error {
	_ = c.ClearFlow()
	if err := c.ReplyScreen(page.New("↩️", tCancelled), botkit.RemoveKb()); err != nil {
		return err
	}
	return c.ReplyScreen(u.menuPage(c, false), u.menuKb())
}

func (u *UI) balance(c *botkit.Ctx) error {
	r, err := u.be.Balance(c.Context(), c.UserID)
	if err != nil {
		return u.refuse(c, err)
	}
	credit := balanceOf(r, moneyv1.AssetCredit)
	rows := []page.Row{page.Strong(lBalance, FormatAmount(balanceOf(r, moneyv1.AssetTON)))}
	if r.Withdrawable.Asset() != "" {
		rows = append(rows, page.KV(lAvailable, FormatAmount(r.Withdrawable)))
	}
	if credit.Minor() != 0 {
		rows = append(rows, page.KV(lCredit, creditText(credit)))
	}
	p := page.New("💰", tBalanceTitle).Card(rows...)
	if credit.Minor() != 0 {
		p.Note(sCreditNote)
	}
	return show(c, p, botkit.NewKb().Screen("balance").
		Row(u.topupBtn(), botkit.Btn(bStatement, "st:0")).
		Row(botkit.Home("m:home")))
}
