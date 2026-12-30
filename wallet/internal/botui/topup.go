package botui

import (
	"slices"
	"strconv"
	"strings"
	"time"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
	moneyv1 "github.com/mrjvadi/platform-contracts/money/v1"
	"github.com/mrjvadi/platform-sdk-go/botkit"
	"github.com/mrjvadi/platform-sdk-go/botkit/fa"
	"github.com/mrjvadi/platform-sdk-go/botkit/page"
)

// topupListSize is how many requests the list shows.
const topupListSize = 5

func (u *UI) topupStart(c *botkit.Ctx) error {
	if u.cfg.TopupAddress == "" {
		return show(c, page.New("💳", tTopupTitle).Text(sTopupOff), navKb(""))
	}
	if err := c.SetFlow(flowTopup, struct{}{}); err != nil {
		return err
	}
	chip := func(n int64) string { return FormatTON(n * 1_000_000_000) }
	return show(c, page.New("💳", tTopupTitle).Text(sTopupAsk),
		botkit.NewKb().Screen("topup").
			Row(botkit.Btn(chip(1), "tp:q:1"), botkit.Btn(chip(5), "tp:q:5"), botkit.Btn(chip(10), "tp:q:10")).
			Row(botkit.Btn(bTopups, "tp:list")).
			Row(botkit.Home("m:home")))
}

func (u *UI) topupQuick(c *botkit.Ctx) error {
	p, err := ParseTON(c.Data)
	if err != nil {
		return botkit.ErrExpired
	}
	return u.topupAsk(c, p)
}

type topupPayload struct {
	Minor int64 `json:"m"`
}

// topupAsk shows the confirm screen. Creating a request is not a money move,
// but a double press would still make two requests, so it is token-guarded.
func (u *UI) topupAsk(c *botkit.Ctx, p moneyv1.Positive) error {
	_ = c.ClearFlow()
	data, err := c.IssueToken("tp:ok:", "topup", topupPayload{Minor: p.Minor()})
	if err != nil {
		return err
	}
	amount := FormatAmount(p.Amount())
	return show(c, page.New("💳", sprintf(tTopupAsk, amount)).Text(sTopupConfirm),
		botkit.NewKb().Screen("topup_confirm").Row(botkit.BtnSuccess(sprintf(bMakeRequest, amount), data)).Row(botkit.Btn(bCancel, "m:home")))
}

func (u *UI) topupConfirmed(c *botkit.Ctx) error {
	red, err := c.RedeemToken()
	if err != nil {
		return err
	}
	confirming(c)
	var pl topupPayload
	if err := red.Decode(&pl); err != nil {
		return botkit.ErrExpired
	}
	p, err := moneyv1.NewPositive(moneyv1.AssetTON, pl.Minor)
	if err != nil {
		return botkit.ErrExpired
	}
	t, err := u.be.Topup(c.Context(), c.UserID, p)
	switch {
	case err == nil:
		return result(c, u.depositPage(t), u.depositKb(t))
	case retryable(err):
		// creator.topup has no idempotency key, so a retry could make a
		// second request; say so and send the person to the list first.
		screen := page.New("⚠️", tUnknownResult).Text(sprintf(sTopupUnknown, FormatAmount(p.Amount()))).Note(sTopupSeeList)
		return result(c, screen, botkit.NewKb().Screen("to_topups").Row(botkit.Btn(bTopups, "tp:list")).Row(botkit.Home("m:home")))
	}
	return u.refuseResult(c, err, tTopupFailed)
}

func topupAmount(t creatorv1.Topup) moneyv1.Amount {
	return moneyv1.MustNew(moneyv1.Asset(t.Amount.Asset), t.Amount.Minor)
}

// depositPage is the payment screen: the exact amount, the address and the
// comment each on its own line in <code> (Latin, so it can be copied), and the
// warning that decides whether the deposit is ever matched.
func (u *UI) depositPage(t creatorv1.Topup) *page.Page {
	a := topupAmount(t)
	own := func(v string) string { return "\n<code>" + botkit.Esc(v) + "</code>" }
	return page.New("💳", sprintf(tDeposit, FormatAmount(a))).
		Text(sDeposit).
		Card(
			page.KVHTML(lAmount, "<code>"+botkit.Esc(codeNumber(a))+"</code> "+assetLabel(a.Asset())),
			page.KVHTML(lAddress, own(u.cfg.TopupAddress)),
			page.KVHTML(lComment, own(t.Memo)),
		).
		Warn(sDepositWarn).
		More(sDepositHowHead, sDepositHow1, sDepositHow2, sDepositHow3, sDepositHow4)
}

// depositKb is the copy buttons of the payment screen, then the way on.
func (u *UI) depositKb(t creatorv1.Topup) *botkit.Kb {
	return botkit.NewKb().Screen("deposit").
		Row(botkit.CopyBtn(bCopyAddress, u.cfg.TopupAddress), botkit.CopyBtn(bCopyComment, t.Memo)).
		Row(botkit.CopyBtn(bCopyAmount, codeNumber(topupAmount(t)))).
		Row(botkit.Btn(bTopups, "tp:list"), botkit.Home("m:home"))
}

// mark splits a status into its coloured dot and its words.
func mark(status string) (dot, words string) {
	dot, words, _ = strings.Cut(status, " ")
	return dot, words
}

func (u *UI) topupList(c *botkit.Ctx) error {
	l, err := u.be.Topups(c.Context(), c.UserID)
	if err != nil {
		return u.refuse(c, err)
	}
	items := l.Items
	slices.SortStableFunc(items, func(a, b creatorv1.Topup) int { return b.CreatedAt.Compare(a.CreatedAt) })
	items = items[:min(len(items), topupListSize)]
	if len(items) == 0 {
		return show(c, page.New("💳", tMyTopups).Text(sNoTopups),
			botkit.NewKb().Screen("topup_or_home").Row(u.topupBtn()).Row(botkit.Home("m:home")))
	}
	p, kb := topupItems(items, u.now())
	kb.Row(u.topupBtn())
	kb.Row(botkit.Back("m:topup"), botkit.Home("m:home"))
	return show(c, p, kb)
}

// topupItems is each request by its amount and date; a waiting one has a
// button back to its payment screen.
func topupItems(items []creatorv1.Topup, now time.Time) (*page.Page, *botkit.Kb) {
	p, kb := page.New("💳", tMyTopups), botkit.NewKb().Screen("topup_list")
	for _, t := range items {
		amount, when := FormatAmount(topupAmount(t)), fa.Relative(t.CreatedAt, now)
		dot, words := mark(topupStatus(t))
		p.List(page.Item{Mark: dot, Name: amount, Facts: []string{words + " · " + when}})
		if t.State == "pending" {
			kb.Pack(botkit.Btn(sprintf(bOpenTopup, amount, when), "tp:show:"+strconv.FormatInt(t.ID, 10)))
		}
	}
	return p, kb
}

func (u *UI) topupShow(c *botkit.Ctx) error {
	id, err := strconv.ParseInt(c.Data, 10, 64)
	if err != nil {
		return botkit.ErrExpired
	}
	l, err := u.be.Topups(c.Context(), c.UserID) // only this user's own are returned
	if err != nil {
		return u.refuse(c, err)
	}
	i := slices.IndexFunc(l.Items, func(t creatorv1.Topup) bool { return t.ID == id })
	back := botkit.NewKb().Screen("to_topups").Row(botkit.Btn(bTopups, "tp:list")).Row(botkit.Home("m:home"))
	if i < 0 {
		return show(c, page.New("⚠️", tMyTopups).Text(sTopupGone), back)
	}
	t := l.Items[i]
	if t.State == "pending" {
		return show(c, u.depositPage(t), u.depositKb(t))
	}
	// A closed request must not ask for money again.
	p := page.New("💳", sprintf(tTopupAsk, FormatAmount(topupAmount(t)))).
		Card(page.KV(lStatus, topupStatus(t))).Note(sTopupClosed)
	return show(c, p, back)
}
