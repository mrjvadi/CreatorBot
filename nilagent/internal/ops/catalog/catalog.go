// Package catalog is the whole list of what nilopsd can do (SPEC-4). An action
// that is not here does not exist: no free text, command, subject or address
// can be named. Money, tokens, admins, deployment and deletion are never here.
package catalog

import (
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strconv"
	"strings"

	nilopsv1 "github.com/mrjvadi/platform-contracts/nilops/v1"
)

// Risk is what an action needs before it happens.
type Risk int

const (
	// Read needs nothing more than an owner.
	Read Risk = iota + 1
	// Change is undoable and needs one confirmation.
	Change
)

// Action is one checked request: its arguments are in their one spelling.
type Action struct {
	Name string
	Risk Risk
	Args map[string]string
}

// ErrUnknown is an action or an argument the catalogue does not have.
var ErrUnknown = errors.New("catalog: not an action of the catalogue")

// Telegram bot usernames are 5 to 32 letters, digits or "_" ending in "bot".
var botRE = regexp.MustCompile(`^[a-z0-9_]{2,29}bot$`)

type spec struct {
	risk Risk
	arg  string // the one argument it takes, "" for none
}

func specOf(name string) (spec, bool) {
	switch name {
	case nilopsv1.ActionStatus, nilopsv1.ActionErrors, nilopsv1.ActionToday, nilopsv1.ActionLatest:
		return spec{risk: Read}, true
	case nilopsv1.ActionUser:
		return spec{risk: Read, arg: nilopsv1.ArgUser}, true
	case nilopsv1.ActionBot:
		return spec{risk: Read, arg: nilopsv1.ArgBot}, true
	case nilopsv1.ActionBots:
		return spec{risk: Read, arg: nilopsv1.ArgProduct}, true
	case nilopsv1.ActionBotRestart:
		return spec{risk: Change, arg: nilopsv1.ArgBot}, true
	}
	return spec{}, false
}

// Check is the action of name with args, or ErrUnknown: an argument too many is
// refused like a missing one.
func Check(name string, args map[string]string) (Action, error) {
	s, ok := specOf(name)
	a := Action{Name: name, Risk: s.risk, Args: map[string]string{}}
	switch {
	case !ok, s.arg == "" && len(args) != 0, s.arg != "" && len(args) != 1:
		return Action{}, ErrUnknown
	case s.arg == "":
		return a, nil
	}
	v, ok := value(s.arg, args[s.arg])
	if !ok {
		return Action{}, ErrUnknown
	}
	a.Args[s.arg] = v
	return a, nil
}

func value(arg, v string) (string, bool) {
	switch arg {
	case nilopsv1.ArgBot:
		v = strings.ToLower(v)
		return v, botRE.MatchString(v)
	case nilopsv1.ArgProduct:
		return v, slices.Contains(nilopsv1.Products(), v)
	}
	id, err := strconv.ParseInt(v, 10, 64)
	return v, err == nil && id > 0 && id < 1<<52 && strconv.FormatInt(id, 10) == v
}

// Canonical is the arguments as one string, the same for the same arguments.
func (a Action) Canonical() string {
	b, _ := json.Marshal(a.Args) // a map of strings, its keys sorted
	return string(b)
}
