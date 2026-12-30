package botcopy

import (
	"slices"

	"github.com/mrjvadi/products/kit/bottext"
	"github.com/mrjvadi/products/kit/lang"
)

// toastMax is what the answer to a button press can hold.
const toastMax = 200

// Globals are the values a text with no person behind it (a notice) may use.
func Globals() []bottext.Var { return userVars("bot_name", "date", "time") }

// PersonVars are the values that say who a text is for.
func PersonVars() []bottext.Var { return userVars("first_name", "username", "user_id") }

func userVars(names ...string) []bottext.Var {
	var out []bottext.Var
	for _, v := range bottext.UserVars() {
		if slices.Contains(names, v.Name) {
			out = append(out, v)
		}
	}
	return out
}

// TextVar is a value of words, cut at limit.
func TextVar(name, label, sample string, limit int) bottext.Var {
	return bottext.Var{Name: name, Label: label, Sample: sample, Kind: bottext.KindText, Max: limit}
}

// Stranger is what a bot that only serves its admins tells anybody else.
func Stranger(key, group string) bottext.Text {
	const msg = "botcopy.stranger"
	p := lang.Kit().Printer(lang.Default)
	// Read unfilled: {first_name} is the Book's to fill.
	return bottext.Text{Key: key, Msg: msg, Group: group, Title: p.T(msg + ".title"), When: p.T(msg + ".when"),
		Default: p.T(msg), Vars: PersonVars(), Max: toastMax}
}
