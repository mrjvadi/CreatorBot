package botui

import (
	"strconv"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
	"github.com/mrjvadi/platform-sdk-go/botkit"
	"github.com/mrjvadi/platform-sdk-go/botkit/fa"
	"github.com/mrjvadi/platform-sdk-go/botkit/page"
	"github.com/mrjvadi/platform-sdk-go/tg"

	"github.com/mrjvadi/creator/internal/lang"
)

const purchasesPerPage = 5

func (u *UI) onPurchases(c *botkit.Ctx) error {
	n, err := strconv.Atoi(c.Data)
	if err != nil || n < 0 {
		n = 0
	}
	l, err := u.be.Purchases(c.Context(), UserRef(c.UserID))
	if err != nil {
		return err
	}
	items := l.Items
	if len(items) == 0 {
		kb := botkit.NewKb().Screen("shop_home").Row(botkit.BtnPrimary(lang.T("btn.shop"), cbShop))
		navHome(kb)
		return c.EditScreen(page.New("🧾", lang.T("purchases.title")).Text(lang.T("purchases.empty")).Note(lang.T("purchases.empty_note")), kb)
	}
	last := (len(items) - 1) / purchasesPerPage
	n = min(n, last)
	from := n * purchasesPerPage
	to := min(from+purchasesPerPage, len(items))
	title := lang.T("purchases.title")
	if last > 0 {
		title = lang.T("purchases.paged", lang.V{"page": n + 1, "pages": last + 1})
	}
	kb := botkit.NewKb().Screen("purchases")
	var listed []page.Item
	for _, p := range items[from:to] {
		who := p.Title
		if p.Username != "" {
			who = "@" + p.Username
		}
		listed = append(listed, purchaseItem(p, who))
		if inProgress(p) {
			if btn, ok := idBtn(lang.T("btn.follow", lang.V{"who": who}), cbStatus, p.ID); ok {
				kb.Pack(btn)
			}
		}
	}
	pageKeys(kb, n, last)
	navHome(kb)
	return c.EditScreen(page.New("🧾", title).List(listed...), kb)
}

func purchaseItem(p creatorv1.Purchase, who string) page.Item {
	price := cost(p.Free, p.Price)
	if hasDate(p.CreatedAt) {
		price = lang.T("purchases.price_date", lang.V{"price": price, "date": fa.Date(p.CreatedAt)})
	}
	return page.Item{Mark: purchaseDot(p), Name: purchaseName(p), Facts: []string{who, price, purchaseStateText(p)}}
}

func pageKeys(kb *botkit.Kb, n, last int) {
	var row []tg.InlineKeyboardButton
	if n > 0 {
		row = append(row, botkit.Btn(lang.T("btn.prev"), cbPurchases+strconv.Itoa(n-1)))
	}
	if n < last {
		row = append(row, botkit.Btn(lang.T("btn.next"), cbPurchases+strconv.Itoa(n+1)))
	}
	kb.Row(row...)
}

func (u *UI) onWallet(c *botkit.Ctx) error {
	bal, err := u.be.Balance(c.Context(), UserRef(c.UserID))
	if err != nil {
		return err
	}
	rows := []page.Row{page.Strong(lang.T("label.spendable"), balanceText(bal))}
	if len(bal.PerAsset) > 1 {
		for _, a := range bal.PerAsset {
			rows = append(rows, page.KV(assetName(string(a.Asset())), FormatMoney(string(a.Asset()), a.Minor())))
		}
	}
	sc := page.New("💰", lang.T("balance.title")).Card(rows...)
	kb := botkit.NewKb().Screen("balance")
	if t, ok := u.topupBtn(); ok {
		kb.Row(t)
		if w, ok := u.walletBtn(lang.T("btn.open_wallet")); ok {
			kb.Row(w)
		}
		sc.Note(lang.T("balance.note"))
	} else if pb, ok := u.panelBtn(lang.T("btn.wallet_web"), "/wallet"); ok {
		kb.Row(pb)
	}
	navHome(kb)
	return c.EditScreen(sc, kb)
}

func assetName(asset string) string {
	if name := assetSymbol[asset]; name != "" {
		return name
	}
	return asset
}
