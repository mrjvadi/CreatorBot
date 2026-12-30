package botui

import (
	"github.com/mrjvadi/platform-sdk-go/botkit"
	"github.com/mrjvadi/platform-sdk-go/botkit/pbot"
	"github.com/mrjvadi/products/kit/botbuttons"

	"github.com/mrjvadi/creator/internal/lang"
)

// Buttons declares every keyboard of the bot, so the operator can arrange it.
// buttons_test.go holds it against the keyboards the code builds.
func Buttons() botbuttons.Set {
	b, row, link := botbuttons.B, botbuttons.Row, botbuttons.Link
	s := func(id, target string, rows ...[]botbuttons.Button) botbuttons.Screen {
		return botbuttons.S(id, lang.T("screen."+id), target, rows...)
	}
	v := botbuttons.Value
	// word is a button labelled from the catalogue; the key is the message's.
	word := func(key, data string) botbuttons.Button { return b(key, lang.T("btn."+key), data) }
	url := func(key string) botbuttons.Button { return link(key, lang.T("btn."+key)) }

	home := b("home", botkit.Home("").Text, cbHome).Locked(botbuttons.Back)
	back := word("back", "*").Locked(botbuttons.Back)
	cancel := word("cancel", "*").Locked(botbuttons.Flow)
	shop := word("shop", cbShop).Closed("shop")
	shopMain := shop.Styled(botkit.StylePrimary)
	bots := word("bots", cbBots)
	purchases := word("purchases", cbPurchases+"*")
	topup := url("topup").Styled(botkit.StylePrimary)
	wallet, ads := url("wallet"), url("ads")
	pay := func(key, label, data string) botbuttons.Button {
		return b(key, label, data).Locked(botbuttons.Pay).Styled(botkit.StyleSuccess)
	}
	price, plan := lang.V{"price": v}, lang.V{"plan": v, "price": v}
	buys := []botbuttons.Button{
		b("buy_plan", lang.T("btn.buy_plan", plan), cbBuy+"*").Closed("shop"),
		b("buy_free", lang.T("btn.buy_free", plan), cbBuy+"*").Closed("shop"),
	}

	return botbuttons.Set{Screens: []botbuttons.Screen{
		s("home", cbHome, row(shop, bots), row(purchases, word("balance", cbWallet)),
			row(word("packages", cbPackages).Closed("packages")), row(wallet, ads)),
		s("help", "", row(shop, bots), row(wallet, ads), row(home)),
		s("nav", "", row(home)),
		s("shop_home", "", row(shopMain), row(home)),
		s("purchases", cbPurchases+"0", row(botbuttons.Rows("follow", lang.T("btn.follow", lang.V{"who": "…"}))),
			row(word("prev", cbPurchases+"*"), word("next", cbPurchases+"*")), row(home)),
		s("balance", cbWallet, row(topup), row(url("open_wallet")), row(url("wallet_web")), row(home)),
		s("packages", cbPackages, row(url("packages_panel").Styled(botkit.StylePrimary)), row(home)),
		s("shop", cbShop, row(botbuttons.Rows("product", "…")), row(word("refresh", cbShop)), row(home)),
		s("product", "", row(buys[0]), row(buys[1]), row(back, home)),
		s("plan", "", row(buys[0].Styled(botkit.StylePrimary)), row(buys[1].Styled(botkit.StylePrimary)), row(back, home)),
		s("prompt", "", row(cancel)),
		s("confirm_buy", "", row(pay("pay_build", lang.T("btn.pay_build", price), cbBuyOK+"*")),
			row(pay("build_free", lang.T("btn.build_free"), cbBuyOK+"*")), row(cancel)),
		s("short", "", row(topup), row(shop, home)),
		s("after_refusal", "", row(shop, bots), row(home)),
		s("running", "", row(word("refresh", cbStatus+"*").Styled(botkit.StylePrimary)), row(purchases, home)),
		s("done_renew", "", row(word("to_bot", cbBot+"*")), row(home)),
		s("done_build", "", row(url("open_bot").Styled(botkit.StylePrimary)), row(bots), row(home)),
		s("refused_funds", "", row(topup), row(home)),
		s("failed_renew", "", row(word("renew_again", cbRenew+"*")), row(home)),
		s("status_missing", "", row(purchases, home)),
		s("ask_again", "", row(b("again", pbot.TextAgain, "*").Locked(botbuttons.Pay).Styled(botkit.StylePrimary)), row(home)),
		s("panel_link", "", row(url("login")), row(url("enroll"))),
		s("panel_manage", "", row(url("manage"))),
		s("panel_enter", "", row(url("enter_panel"))),
		s("bots_list", cbBots, row(botbuttons.Rows("bot_row", "…")), row(home)),
		s("bot", "", row(word("renew", cbRenew+"*").Styled(botkit.StylePrimary)),
			row(word("auto_on", cbResume+"*").Closed("bot_settings"), word("auto_off", cbCancel+"*")),
			row(url("copy_web"), url("manage")), row(word("refresh", cbBot+"*"), word("back", "*").Locked(botbuttons.Back))),
		s("renew", "", row(topup), row(pay("pay_renew", lang.T("btn.pay_renew", price), cbRenewOK+"*")),
			row(pay("renew_free", lang.T("btn.renew_free"), cbRenewOK+"*")), row(back)),
		s("bots_home", "", row(bots, home)),
		s("auto_confirm", "", row(pay("do_auto_off", lang.T("btn.do_auto_off"), cbCancelOK+"*").Styled("")),
			row(pay("do_auto_on", lang.T("btn.do_auto_on"), cbResumeOK+"*").Styled("")), row(cancel)),
		botbuttons.JoinScreen(lang.T("screen.join"), pbot.TextJoined, pbot.CbJoined),
	}}
}
