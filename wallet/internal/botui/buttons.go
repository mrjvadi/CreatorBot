package botui

import (
	_ "embed"
	"encoding/json"

	"github.com/mrjvadi/platform-sdk-go/botkit"
	"github.com/mrjvadi/platform-sdk-go/botkit/pbot"
	"github.com/mrjvadi/products/kit/botbuttons"
)

//go:embed buttons_titles.json
var buttonsTitles []byte

// Buttons declares every keyboard of the bot, so the operator can arrange it.
// buttons_test.go holds it against the keyboards the code builds.
func Buttons() botbuttons.Set {
	var titles map[string]string
	if err := json.Unmarshal(buttonsTitles, &titles); err != nil {
		panic("botui: buttons_titles.json: " + err.Error())
	}
	s := func(id, target string, rows ...[]botbuttons.Button) botbuttons.Screen {
		return botbuttons.S(id, titles[id], target, rows...)
	}
	b, row := botbuttons.B, botbuttons.Row

	home := botkit.Home("m:home")
	toHome := b("home", home.Text, "m:home").Locked(botbuttons.Back)
	back := b("back", botkit.Back("").Text, "m:*").Locked(botbuttons.Back)
	cancel := b("cancel", bCancel, "*").Locked(botbuttons.Flow)

	topup := b("topup", bTopup, "m:topup").Styled(botkit.StylePrimary)
	myTopups := b("my_topups", bTopups, "tp:list")
	statement := b("statement", bStatement, "st:0")
	balance := b("balance", bBalance, "m:bal")
	wdList := b("wd_list", bWdList, "wl:0")
	wdNew := b("wd_new", bWdNew, "wd:new")
	wdPrimary := wdNew.Styled(botkit.StylePrimary)
	send := b("send", bSend, "m:send").Closed("transfer")
	bots, ads := botbuttons.Link("bots", bBots), botbuttons.Link("ads", bAds)
	noMemo := b("no_memo", bNoMemo, "wd:nomemo")
	copyAddr, copyMemo := botbuttons.Link("copy_address", bCopyAddress), botbuttons.Link("copy_comment", bCopyComment)
	next, first := b("next_page", bNextPage, "*"), b("first_page", bFirstPage, "*")
	chip := func(key string, n int64, data string) botbuttons.Button {
		return b(key, FormatTON(n*1_000_000_000), data).Closed("topup")
	}
	confirm := func(key, format, data string) botbuttons.Button {
		return b(key, sprintf(format, botbuttons.Value), data).Locked(botbuttons.Pay).Styled(botkit.StyleSuccess)
	}

	screens := []botbuttons.Screen{
		s("home", "m:home", row(balance, statement), row(topup, myTopups), row(send, b("withdraw", bWd, "m:wd")), row(bots, ads)),
		s("balance", "m:bal", row(topup, myTopups, statement), row(toHome)),
		s("help", "", row(bots, ads), row(toHome)),
		s("statement", "st:0", row(next, first), row(toHome)),
		s("topup_or_home", "", row(topup, myTopups), row(toHome)),
		s("nav", "", row(toHome)),
		s("nav_back", "", row(back, toHome)),
		s("topup", "m:topup", row(chip("chip_1", 1, "tp:q:1"), chip("chip_5", 5, "tp:q:5"), chip("chip_10", 10, "tp:q:10")),
			row(myTopups), row(toHome)),
		s("topup_confirm", "", row(confirm("make_request", bMakeRequest, "tp:ok:*")), row(cancel)),
		s("deposit", "", row(copyAddr, copyMemo), row(botbuttons.Link("copy_amount", bCopyAmount)), row(myTopups, toHome)),
		s("to_topups", "", row(myTopups), row(toHome)),
		s("topup_list", "tp:list", row(botbuttons.Rows("topup_item", sprintf(bOpenTopup, FormatTON(1_000_000_000), "…"))),
			row(topup, myTopups), row(back, toHome)),
		s("wd_menu", "m:wd", row(wdPrimary), row(wdList), row(toHome)),
		s("fix_withdraw", "", row(wdNew), row(toHome)),
		s("wd_list", "wl:0", row(botbuttons.Rows("wd_item", sprintf(bCancelWd, "…"))), row(next, first), row(back, toHome)),
		s("wd_list_empty", "", row(wdPrimary), row(toHome)),
		s("wd_memo", "", row(noMemo), row(cancel)),
		s("wd_confirm", "", row(confirm("confirm_withdraw", bConfirmWd, "wd:ok:*")), row(copyAddr, copyMemo), row(cancel)),
		s("wd_created", "", row(b("cancel_this", bCancelThisWd, "wc:ask:*")), row(wdList, toHome)),
		s("wd_cancel_ask", "", row(b("confirm_cancel", sprintf(bCancelWd, botbuttons.Value), "wc:ok:*").
			Locked(botbuttons.Pay).Styled(botkit.StyleDanger)), row(cancel)),
		s("wd_cancel_done", "", row(balance, wdList), row(toHome)),
		s("send_confirm", "", row(confirm("confirm_send", bConfirmSend, "sd:ok:*")), row(cancel)),
		s("statement_home", "", row(statement, toHome)),
		s("notify_recipient", "", row(b("see_balance", bSeeBalance, "m:bal"))),
		s("fix_topup", "", row(topup), row(toHome)),
		s("fix_wdlist", "", row(wdList), row(toHome)),
		s("fix_send", "", row(b("send_again", bSendAgain, "m:send")), row(toHome)),
		s("uncertain", "", row(b("retry", bRetry, "*").Locked(botbuttons.Pay).Styled(botkit.StyleSuccess)), row(toHome)),
		s("notice_sent", "", row(botbuttons.Link("copy_hash", bCopyHash)), row(wdList)),
		s("notice_wd", "", row(wdList)),
		botbuttons.JoinScreen(titles[pbot.ScreenJoin], pbot.TextJoined, pbot.CbJoined),
	}
	return botbuttons.Set{Screens: screens}
}
