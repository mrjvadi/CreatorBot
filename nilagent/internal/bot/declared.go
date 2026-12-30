package bot

import (
	"strconv"

	"github.com/mrjvadi/products/kit/botbuttons"
	"github.com/mrjvadi/products/kit/lang"

	"github.com/mrjvadi/nilagent/internal/settings"
)

// Buttons declares every fixed menu and screen of the bot and the buttons each
// builds, for the panel's editor. The coverage test holds it to the code; the
// buttons under answers are not part of it.
func Buttons(words *lang.Bundle) botbuttons.Set {
	title := words.Printer(lang.Default)
	screen := func(id, target string, rows ...[]botbuttons.Button) botbuttons.Screen {
		return botbuttons.S(id, title.T("screen."+id), target, rows...)
	}
	screens := append(personScreens(screen), groupScreens(screen)...)
	return botbuttons.Set{Screens: append(screens, wishScreens(screen)...)}
}

type screenFunc func(id, target string, rows ...[]botbuttons.Button) botbuttons.Screen

// msg is a button whose label is a catalogue entry; its key is per screen, so
// renaming it changes that screen only.
func msg(key, entry, data string) botbuttons.Button {
	return botbuttons.Button{Key: key, Msg: entry, Data: data}
}

func back(key, entry, data string) botbuttons.Button {
	return msg(key, entry, data).Locked(botbuttons.Back)
}

func flow(key, entry, data string) botbuttons.Button {
	return msg(key, entry, data).Locked(botbuttons.Flow)
}

func row(b ...botbuttons.Button) []botbuttons.Button { return b }

func personScreens(screen screenFunc) []botbuttons.Screen {
	var examples []botbuttons.Button
	for _, e := range []string{"news", "page", "calc", "remind", "idea"} {
		examples = append(examples, msg("start."+e, "example."+e, "ex:"+e))
	}
	var hours []botbuttons.Button
	for _, h := range briefHours() {
		s := strconv.Itoa(h)
		hours = append(hours, botbuttons.B("settings.hour_"+s, s+":00", "brief:"+s))
	}
	return []botbuttons.Screen{
		screen("start", "home",
			examples[:2], examples[2:4], examples[4:],
			row(msg("start.memory", "button.memory", "mem:0"), msg("start.reminders", "button.reminders", "rem")),
			row(msg("start.settings", "button.settings", "set"), msg("start.help", "button.help", "help"))),
		screen("help", "help", row(back("help.home", "button.home", "home"))),
		screen("memory", "mem:0",
			row(botbuttons.Rows("memory.items", "🗑 1")),
			row(msg("memory.prev", "button.prev", "mem:*"), msg("memory.next", "button.next", "mem:*")),
			row(msg("memory.pause", "memory.pause", "learn:off"), msg("memory.resume", "memory.resume", "learn:on")),
			row(msg("memory.clear", "memory.clear", "mclear")),
			row(back("memory.home", "button.home", "home"))),
		screen("forget", "",
			row(flow("forget.yes", "memory.confirm.yes", "mclear!").Styled("danger")),
			row(flow("forget.no", "memory.confirm.no", "mem:0"))),
		screen("correcting", "", row(flow("correcting.cancel", "confirm.no", "mem:0"))),
		screen("know", "", row(msg("know.open", "know.button", ""))),
		screen("reminders", "rem",
			row(botbuttons.Rows("reminders.items", "🗑 1")),
			row(back("reminders.home", "button.home", "home"))),
		screen("settings", "set",
			row(msg("settings.short", "length.short", "len:short"), msg("settings.normal", "length.normal", "len:normal"), msg("settings.long", "length.long", "len:long")),
			row(msg("settings.auto", "language.auto", "lng:auto"), msg("settings.fa", "language.fa", "lng:fa"), msg("settings.en", "language.en", "lng:en")),
			hours,
			row(msg("settings.brief_off", "brief.stop", "brief:off")),
			row(msg("settings.requests", "button.requests", "rq")),
			row(back("settings.home", "button.home", "home"))),
		screen("requests", "",
			row(botbuttons.Rows("requests.items", "1")),
			row(back("requests.back", "button.back", "set"))),
		screen("kept", "", row(msg("kept.ok", "request.ok", "rqok:*"), msg("kept.drop", "request.drop", "rqdel:*"))),
		screen("confirm", "", row(flow("confirm.yes", "confirm.yes", "ok:*").Styled("primary"), flow("confirm.no", "confirm.no", "no:*"))),
		screen("retry", "", row(msg("retry.again", "button.retry", "retry").Styled("primary"))),
		screen("stop", "", row(flow("stop.job", "button.stop", "jstop"))),
		screen("manage", "",
			row(msg("manage.status", "manage.button.status", "op:status"), msg("manage.errors", "manage.button.errors", "op:errors")),
			row(msg("manage.today", "manage.button.today", "op:today"), msg("manage.latest", "manage.button.latest", "op:latest"))),
		screen("manageconfirm", "", row(flow("manage.yes", "manage.yes", "opy:*").Styled("primary"), flow("manage.no", "manage.no", "opn:*"))),
		screen("private", "", row(msg("private.open", "manage.private.button", ""))),
	}
}

func groupScreens(screen screenFunc) []botbuttons.Screen {
	rows := [][]botbuttons.Button{
		row(msg("group.tone", "group.tone", "g:tone"), msg("group.language", "group.language", "g:lang")),
		row(msg("group.context", "group.context", "g:ctx"), msg("group.adapt", "group.adapt", "g:adapt")),
	}
	for _, name := range settings.ToolNames() {
		rows = append(rows, row(msg("group.tool_"+name, "tool."+name, "g:tool:"+name)))
	}
	rows = append(rows,
		row(msg("group.limit", "group.limit", "g:limit")),
		row(msg("group.rudeness", "group.rudeness", "g:rude")),
		row(msg("group.requests", "button.requests.group", "g:rq")),
		row(msg("group.forget", "group.forget", "g:reset")))
	return []botbuttons.Screen{
		screen("group", "", rows...),
		screen("grouprequests", "",
			row(botbuttons.Rows("grouprequests.items", "1")),
			row(back("grouprequests.back", "button.back", "g:home"))),
	}
}

func wishScreens(screen screenFunc) []botbuttons.Screen {
	return []botbuttons.Screen{
		screen("wishplace", "", row(msg("wish.here", "button.here", "wh:*"), msg("wish.private", "button.private", "wp:*"))),
		screen("wishtime", "",
			row(msg("wish.half", "button.half", "wt:*"), msg("wish.hour", "button.hour", "wt:*")),
			row(msg("wish.morning", "button.morning", "wt:*"))),
		screen("wishcancel", "", row(flow("wish.cancel", "button.cancel", "wcancel:*"))),
		screen("wishstart", "", row(msg("wish.start", "button.start", ""))),
	}
}
