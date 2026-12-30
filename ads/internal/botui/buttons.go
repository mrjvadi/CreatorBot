package botui

import (
	"strings"

	"github.com/mrjvadi/platform-sdk-go/botkit"
	"github.com/mrjvadi/platform-sdk-go/botkit/pbot"
	"github.com/mrjvadi/products/kit/botbuttons"
)

// Buttons declares every keyboard of the bot, so the operator can arrange it.
// buttons_test.go holds it against the keyboards the code builds.
func Buttons() botbuttons.Set {
	b, row, link := botbuttons.B, botbuttons.Row, botbuttons.Link
	s := func(id, target string, rows ...[]botbuttons.Button) botbuttons.Screen {
		return botbuttons.S(id, t("ads.screen."+id), target, rows...)
	}
	val := botbuttons.Value
	// word is a button labelled "ads.btn.<name>"; its key is the name in small
	// letters.
	word := func(name, data string) botbuttons.Button {
		return b(strings.ToLower(name), t("ads.btn."+name), data)
	}
	url := func(key string) botbuttons.Button { return link(key, t("ads.btn."+key)) }
	confirm := func(btn botbuttons.Button, style string) botbuttons.Button {
		return btn.Locked(botbuttons.Pay).Styled(style)
	}

	menu := b("menu", botkit.Home("").Text, "menu").Locked(botbuttons.Back)
	back := b("back", botkit.Back("").Text, "*").Locked(botbuttons.Back)
	cancel := word("cancel", "*").Locked(botbuttons.Flow)
	list := word("list", "list:*")
	help := word("help", "help")
	newOne := word("new", "nw").Styled(botkit.StylePrimary).Closed("new_campaign")
	topup := url("topup").Styled(botkit.StylePrimary)
	wallet, creator := url("wallet"), url("creator")

	return botbuttons.Set{Screens: []botbuttons.Screen{
		s("menu", "menu", row(list, newOne), row(word("balance", "bal"), help), row(wallet, creator)),
		s("home", "", row(menu)),
		s("cancel", "", row(cancel)),
		s("fail", "", row(topup), row(list, menu)),
		s("campaign", "", row(botbuttons.Rows("member_bot", t("ads.btn.bot", v{"name": "member_bot"}))),
			row(word("recheck", "rc:*")),
			row(word("fund", "fd:*").Styled(botkit.StylePrimary).Closed("fund_campaign"), word("pause", "ps:*"), word("resume", "ps:*")),
			row(word("report", "rp:*").Closed("reports"), word("delete", "dl:*")), row(back, menu)),
		s("back_menu", "", row(back, menu)),
		s("list_empty", "", row(newOne), row(menu)),
		s("list", "list:0", row(botbuttons.Rows("campaign_row", "…")), row(word("prev", "list:*"), word("next", "list:*")),
			row(newOne), row(menu)),
		s("balance", "bal", row(topup), row(wallet, creator), row(menu)),
		s("use_name", "", row(word("useName", "nt").Styled(botkit.StylePrimary)), row(cancel)),
		s("submit", "", row(confirm(word("submit", "*"), botkit.StyleSuccess), cancel)),
		s("kind", "", row(word("kindJoin", "nj"), word("kindView", "nvw")), row(cancel)),
		s("no_buttons", "", row(word("noButtons", "nb0")), row(cancel)),
		s("ask_again", "", row(confirm(b("again", pbot.TextAgain, "*"), botkit.StylePrimary)), row(menu)),
		s("short", "", row(topup), row(back, menu)),
		s("confirm_fund", "", row(confirm(b("pay", t("ads.btn.pay", v{"amount": val}), "fok:*"), botkit.StyleSuccess)), row(cancel)),
		s("short_menu", "", row(topup), row(menu)),
		s("confirm_pause", "", row(confirm(word("doPause", "pok:*"), botkit.StylePrimary)),
			row(confirm(word("doResume", "pok:*"), botkit.StylePrimary)), row(cancel)),
		s("confirm_delete", "", row(confirm(b("do_delete", t("ads.btn.delete"), "dok:*"), botkit.StyleDanger)),
			row(confirm(b("delete_refund", t("ads.btn.deleteRefund", v{"amount": val}), "dok:*"), botkit.StyleDanger)), row(cancel)),
		s("deleted", "", row(list), row(wallet, creator), row(menu)),
		s("help", "help", row(wallet, creator), row(menu)),
		botbuttons.JoinScreen(t("ads.screen.join"), pbot.TextJoined, pbot.CbJoined),
	}}
}
