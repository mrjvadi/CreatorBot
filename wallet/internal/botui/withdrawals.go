package botui

import (
	"slices"
	"strconv"
	"time"

	walletv1 "github.com/mrjvadi/platform-contracts/wallet/v1"
	"github.com/mrjvadi/platform-sdk-go/botkit"
	"github.com/mrjvadi/platform-sdk-go/botkit/fa"
	"github.com/mrjvadi/platform-sdk-go/botkit/page"
)

// short keeps the two ends of a long address or hash, which is how people
// tell them apart; the copy button carries the whole value.
func short(s string) string {
	if len(s) <= 14 {
		return s
	}
	return s[:6] + "…" + s[len(s)-6:]
}

// withdrawalCard is one request, named by its amount and date.
func withdrawalCard(p *page.Page, w walletv1.Withdrawal, now time.Time) {
	rows := []page.Row{
		page.Strong(lAmount, FormatAmount(w.Amount)),
		page.KV(lDate, fa.Relative(w.CreatedAt, now)),
		page.KV(lStatus, withdrawalStatus(w)),
		page.Code(lTo, short(w.Address)),
	}
	if w.Status != walletv1.WithdrawRejected && w.Status != walletv1.WithdrawCancelled {
		rows = slices.Insert(rows, 1, page.KV(lArrives, FormatAmount(w.Payout)))
	}
	if w.Status == walletv1.WithdrawSent && w.TxHash != "" {
		rows = append(rows, page.Code(lHash, short(w.TxHash)))
	}
	p.Card(rows...)
}

// withdrawalButtons adds a request's own buttons: its hash when sent, the
// cancel while it still waits.
func withdrawalButtons(kb *botkit.Kb, w walletv1.Withdrawal) {
	amount := FormatAmount(w.Amount)
	if w.Status == walletv1.WithdrawSent && w.TxHash != "" {
		kb.Pack(botkit.CopyBtn(sprintf(bCopyHashOf, amount), w.TxHash))
	}
	if w.Status == walletv1.WithdrawPending {
		kb.Pack(botkit.Btn(sprintf(bCancelWd, amount), "wc:ask:"+strconv.FormatInt(w.ID, 10)))
	}
}

func (u *UI) wdList(c *botkit.Ctx) error {
	before, pageNo := cursor(c.Data)
	l, err := u.be.Withdrawals(c.Context(), c.UserID, before, wdPage)
	if err != nil {
		return u.refuse(c, err)
	}
	if len(l.Items) == 0 {
		return show(c, page.New("📤", tMyWithdrawals).Text(sNoWithdrawals),
			botkit.NewKb().Screen("wd_list_empty").Row(botkit.BtnPrimary(bWdNew, "wd:new")).Row(botkit.Home("m:home")))
	}
	p, kb, now := page.New("📤", tMyWithdrawals), botkit.NewKb().Screen("wd_list"), u.now()
	for _, w := range l.Items {
		withdrawalCard(p, w, now)
		withdrawalButtons(kb, w)
	}
	pageNote(p, pageNo)
	kb.Row(pagerRow("wl:", before, l.NextBefore, pageNo)...)
	kb.Row(botkit.Back("m:wd"), botkit.Home("m:home"))
	return show(c, p, kb)
}

type cancelPayload struct {
	ID int64 `json:"id"`
	// Minor is only for naming the request on the screens; 0 when unread.
	Minor int64 `json:"a,omitempty"`
}

// name is how a request is called on the cancel screens.
func (p cancelPayload) name() string {
	if p.Minor <= 0 {
		return sThisWd
	}
	return FormatTON(p.Minor)
}

// findWithdrawal reads one of the person's own requests, to name it.
func (u *UI) findWithdrawal(c *botkit.Ctx, id int64) (walletv1.Withdrawal, bool) {
	l, err := u.be.Withdrawals(c.Context(), c.UserID, id+1, 1)
	if err != nil {
		c.Log.Warn("could not read the withdrawal to name it", "err", err)
		return walletv1.Withdrawal{}, false
	}
	if len(l.Items) == 0 || l.Items[0].ID != id {
		return walletv1.Withdrawal{}, false
	}
	return l.Items[0], true
}

func (u *UI) wdCancelAsk(c *botkit.Ctx) error {
	id, err := strconv.ParseInt(c.Data, 10, 64)
	if err != nil || id <= 0 {
		return botkit.ErrExpired
	}
	pl := cancelPayload{ID: id}
	w, found := u.findWithdrawal(c, id)
	if found {
		pl.Minor = w.Amount.Minor()
	}
	data, err := c.IssueToken("wc:ok:", "withdraw.cancel", pl)
	if err != nil {
		return err
	}
	p := page.New("📤", sprintf(tCancelTitle, pl.name())).Text(sCancelBack)
	if found {
		p.Card(page.KV(lDate, fa.Relative(w.CreatedAt, u.now())), page.Code(lTo, short(w.Address)))
	}
	return show(c, p.Note(sCancelLate),
		botkit.NewKb().Screen("wd_cancel_ask").Row(botkit.BtnDanger(sprintf(bCancelWd, pl.name()), data)).Row(botkit.Btn(bCancel, "wl:0")))
}

func (u *UI) wdCancelConfirmed(c *botkit.Ctx) error {
	red, err := c.RedeemToken()
	if err != nil {
		return err
	}
	confirming(c)
	var pl cancelPayload
	if err := red.Decode(&pl); err != nil || pl.ID <= 0 {
		return botkit.ErrExpired
	}
	if _, err := u.be.WithdrawCancel(c.Context(), red.Key, c.UserID, pl.ID); err != nil {
		if retryable(err) {
			return u.uncertain(c, red, "wc:ok:", sprintf(wCancel, pl.name()))
		}
		return u.refuseResult(c, err, tCancelFailed)
	}
	return result(c, page.New("📤", sprintf(tCancelDone, pl.name())).Text(sCancelDone),
		botkit.NewKb().Screen("wd_cancel_done").Row(botkit.Btn(bBalance, "m:bal"), botkit.Btn(bWdList, "wl:0")).Row(botkit.Home("m:home")))
}
