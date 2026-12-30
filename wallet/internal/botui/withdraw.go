package botui

import (
	"strconv"

	moneyv1 "github.com/mrjvadi/platform-contracts/money/v1"
	walletv1 "github.com/mrjvadi/platform-contracts/wallet/v1"
	"github.com/mrjvadi/platform-sdk-go/botkit"
	"github.com/mrjvadi/platform-sdk-go/botkit/page"
	"github.com/mrjvadi/platform-sdk-go/tg"
)

// withdrawTerms is the minimum and the fee as walletd reports them.
func withdrawTerms(l *walletv1.LimitsReply) []page.Row {
	if l == nil {
		return nil
	}
	return []page.Row{
		page.KV(lMin, FormatAmount(l.WithdrawMin)),
		page.KV(lFeePerWd, FormatAmount(l.WithdrawFee)),
	}
}

func (u *UI) wdMenu(c *botkit.Ctx) error {
	_ = c.ClearFlow()
	l := u.limits(c, false)
	p := page.New("📤", tWdTitle).Text(sWdIntro).Card(withdrawTerms(l)...)
	if l == nil {
		p.Text(sTermsWdUnread)
	}
	kb := botkit.NewKb().Screen("wd_menu")
	if u.open("cb:wd:new") {
		kb.Row(botkit.BtnPrimary(bWdNew, "wd:new"))
	}
	return show(c, p.Note(sWdCancelable), kb.Row(botkit.Btn(bWdList, "wl:0")).Row(botkit.Home("m:home")))
}

func (u *UI) wdNew(c *botkit.Ctx) error {
	if err := c.SetFlow(flowWdAmt, struct{}{}); err != nil {
		return err
	}
	var rows []page.Row
	if r, err := u.be.Balance(c.Context(), c.UserID); err == nil && r.Withdrawable.Asset() != "" {
		rows = append(rows, page.Strong(lAvailable, FormatAmount(r.Withdrawable)))
	}
	l := u.limits(c, false)
	p := page.New("📤", tWdNew).Text(sWdAskAmount).Card(append(rows, withdrawTerms(l)...)...)
	if l == nil {
		p.Text(sTermsWdUnread)
	}
	return show(c, p, navKb("m:wd"))
}

type wdFlow struct {
	Minor int64  `json:"m"`
	Addr  string `json:"a,omitempty"`
}

type wdPayload struct {
	Minor int64  `json:"m"`
	Addr  string `json:"a"`
	Memo  string `json:"memo,omitempty"`
}

func (u *UI) wdConfirmScreen(c *botkit.Ctx, pl wdPayload) error {
	data, err := c.IssueToken("wd:ok:", "withdraw", pl)
	if err != nil {
		return err
	}
	amount := FormatTON(pl.Minor)
	l := u.limits(c, false)
	feeKnown := l != nil && pl.Minor > l.WithdrawFee.Minor()
	var rows []page.Row
	if feeKnown {
		rows = append(rows, page.KV(lFee, FormatAmount(l.WithdrawFee)), page.Strong(lArrives, FormatTON(pl.Minor-l.WithdrawFee.Minor())))
	}
	rows = append(rows, page.KVHTML(lAddress, "\n<code>"+botkit.Esc(pl.Addr)+"</code>"))
	copies := []tg.InlineKeyboardButton{botkit.CopyBtn(bCopyAddress, pl.Addr)}
	if pl.Memo == "" {
		rows = append(rows, page.KV(lComment, vNoComment))
	} else {
		rows = append(rows, page.Code(lComment, pl.Memo))
		copies = append(copies, botkit.CopyBtn(bCopyComment, pl.Memo))
	}
	p := page.New("📤", sprintf(tWdAmount, amount)).Card(rows...)
	if !feeKnown {
		p.Text(sWdFeeUnread)
	}
	return show(c, p.Warn(sWdWarn).Note(sWdManual), botkit.NewKb().Screen("wd_confirm").
		Row(botkit.BtnSuccess(sprintf(bConfirmWd, amount), data)).
		Row(copies...).
		Row(botkit.Btn(bCancel, "m:home")))
}

func (u *UI) wdNoMemo(c *botkit.Ctx) error {
	f, err := c.Flow()
	if err != nil {
		return err
	}
	var d wdFlow
	if f.Name != flowWdMemo || f.Decode(&d) != nil || d.Addr == "" {
		return botkit.ErrExpired
	}
	_ = c.ClearFlow()
	return u.wdConfirmScreen(c, wdPayload{Minor: d.Minor, Addr: d.Addr})
}

func (u *UI) wdConfirmed(c *botkit.Ctx) error {
	red, err := c.RedeemToken()
	if err != nil {
		return err
	}
	confirming(c)
	var pl wdPayload
	if err := red.Decode(&pl); err != nil {
		return botkit.ErrExpired
	}
	p, err := moneyv1.NewPositive(moneyv1.AssetTON, pl.Minor)
	if err != nil {
		return botkit.ErrExpired
	}
	r, err := u.be.WithdrawRequest(c.Context(), red.Key, c.UserID, p, pl.Addr, pl.Memo)
	if err != nil {
		if retryable(err) {
			return u.uncertain(c, red, retryWithdraw, sprintf(wWithdraw, FormatTON(pl.Minor)))
		}
		return u.refuseResult(c, err, tWdFailed)
	}
	return result(c, createdPage(r.Withdrawal), createdKb(r.Withdrawal))
}

func createdPage(w walletv1.Withdrawal) *page.Page {
	return page.New("📤", sprintf(tWdCreated, FormatAmount(w.Amount))).
		Card(
			page.KV(lFee, FormatAmount(w.Fee)),
			page.Strong(lArrives, FormatAmount(w.Payout)),
			page.KV(lStatus, withdrawalStatus(w)),
		).
		Note(sWdHeld)
}

func createdKb(w walletv1.Withdrawal) *botkit.Kb {
	kb := botkit.NewKb().Screen("wd_created")
	if w.Status == walletv1.WithdrawPending && w.ID > 0 {
		kb.Row(botkit.Btn(bCancelThisWd, "wc:ask:"+strconv.FormatInt(w.ID, 10)))
	}
	return kb.Row(botkit.Btn(bWdList, "wl:0"), botkit.Home("m:home"))
}
