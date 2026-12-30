// Package manage reads an owner's own words as one action of the broker's
// catalogue, and asks the broker (SPEC-4). It uses no model: what is not one of
// these phrases is an ordinary message, which has no management tool at all.
package manage

import (
	_ "embed"
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"sync"

	nilopsv1 "github.com/mrjvadi/platform-contracts/nilops/v1"

	"github.com/mrjvadi/nilagent/internal/calls"
)

// longest is the most words a management message has: a longer one is talk.
const longest = 10

// Ask is what a message asks of the platform. Exactly one of Action, Menu,
// NeedBot and Page is set.
type Ask struct {
	Action string
	Args   map[string]string
	// Menu offers the reads as buttons.
	Menu bool
	// NeedBot is an action that lacks the bot's @username.
	NeedBot bool
	// Page is the panel's page of a thing that is never done from here.
	Page string
}

type rule struct {
	Page string     `json:"page"`
	All  [][]string `json:"all"`
}

type phrases struct {
	Status, Errors, Latest, Today, Menu, Restart, Negation, About, User, Bot []string
	// List asks for a list; Platform names all bots; Products are the words of each product.
	List, Platform []string
	Products       map[string][]string
	Panel          []rule
}

//go:embed words.json
var file []byte //nolint:gochecknoglobals // embedded, never written

var loaded = sync.OnceValue(func() phrases { //nolint:gochecknoglobals // read once from the embedded file
	var p phrases
	if err := json.Unmarshal(file, &p); err != nil {
		panic(err) // the embedded file is wrong: every test of the package fails
	}
	lists := []*[]string{&p.Status, &p.Errors, &p.Latest, &p.Today, &p.Menu, &p.Restart, &p.Negation, &p.About, &p.User, &p.Bot, &p.List, &p.Platform}
	for _, list := range p.Products {
		lists = append(lists, &list)
	}
	for _, r := range p.Panel {
		for i := range r.All {
			lists = append(lists, &r.All[i])
		}
	}
	for _, list := range lists {
		for i := range *list {
			(*list)[i] = normal((*list)[i])
		}
	}
	return p
})

var (
	botRE = regexp.MustCompile(`@([a-z0-9_]{2,29}bot)\b`)
	idRE  = regexp.MustCompile(`\b[1-9][0-9]{4,14}\b`)
)

// latin writes Persian and Arabic digits as Latin ones.
func latin(r rune) rune {
	for _, zero := range []rune{'\u06F0', '\u0660'} {
		if r >= zero && r <= zero+9 {
			return '0' + r - zero
		}
	}
	return r
}

// normal is s in one spelling: folded letters, Latin digits, a space for the
// half-space, single spaces.
func normal(s string) string {
	return strings.Join(strings.Fields(strings.Map(latin, strings.ReplaceAll(calls.Normal(s), "\u200c", " "))), " ")
}

func has(text string, list []string) bool {
	return slices.ContainsFunc(list, func(w string) bool { return strings.Contains(text, w) })
}

// Parse reads text, the owner's own typed words; ok is false for an ordinary
// message.
func Parse(text string) (Ask, bool) {
	t := normal(text)
	if t == "" || len(strings.Fields(t)) > longest {
		return Ask{}, false
	}
	p := loaded()
	if a, ok := elsewhere(p, t); ok {
		return a, true
	}
	if a, ok := ofBot(p, t); ok {
		return a, true
	}
	if id := idRE.FindString(t); id != "" && has(t, p.User) {
		return Ask{Action: nilopsv1.ActionUser, Args: map[string]string{nilopsv1.ArgUser: id}}, true
	}
	if product := productOf(p, t); product != "" {
		return Ask{Action: nilopsv1.ActionBots, Args: map[string]string{nilopsv1.ArgProduct: product}}, true
	}
	switch {
	case has(t, p.Status):
		return Ask{Action: nilopsv1.ActionStatus}, true
	case has(t, p.Errors):
		return Ask{Action: nilopsv1.ActionErrors}, true
	case has(t, p.Latest), has(t, p.Platform):
		return Ask{Action: nilopsv1.ActionLatest}, true
	case has(t, p.Today):
		return Ask{Action: nilopsv1.ActionToday}, true
	case has(t, p.Menu):
		return Ask{Menu: true}, true
	}
	return Ask{}, false
}

// productOf is the product whose bots a message asks to list, "" for none: what
// such a bot is or how it works is an ordinary question.
func productOf(p phrases, t string) string {
	if !has(t, p.Bot) || !has(t, p.List) {
		return ""
	}
	for _, product := range nilopsv1.Products() {
		if has(t, p.Products[product]) {
			return product
		}
	}
	return ""
}

// elsewhere is a thing that is only ever done in the panel.
func elsewhere(p phrases, t string) (Ask, bool) {
	for _, r := range p.Panel {
		if !slices.ContainsFunc(r.All, func(group []string) bool { return !has(t, group) }) {
			return Ask{Page: r.Page}, true
		}
	}
	return Ask{}, false
}

// ofBot reads what is asked of one bot, named by exactly one @username.
func ofBot(p phrases, t string) (Ask, bool) {
	names := botRE.FindAllStringSubmatch(t, -1)
	restart := has(t, p.Restart) && !has(t, p.Negation)
	if len(names) != 1 {
		// "restart the bot", with no name, is answered with how to name it.
		return Ask{NeedBot: true}, len(names) == 0 && restart && has(t, p.Bot)
	}
	args := map[string]string{nilopsv1.ArgBot: names[0][1]}
	switch {
	case restart:
		return Ask{Action: nilopsv1.ActionBotRestart, Args: args}, true
	// The name itself may hold such a word: it is taken out first.
	case has(strings.ReplaceAll(t, names[0][0], ""), p.About):
		return Ask{Action: nilopsv1.ActionBot, Args: args}, true
	}
	return Ask{}, false
}
