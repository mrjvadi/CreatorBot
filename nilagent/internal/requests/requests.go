// Package requests are the standing wishes of a person or a group about how the
// agent talks to them. A request is data: it may change the name used, the tone,
// the length, the emoji, the language and the answer to a phrase, and nothing
// else. It is pure.
package requests

import (
	"errors"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// Kind is one of a closed list.
type Kind string

// The kinds.
const (
	CallMe Kind = "call_me"
	Reply  Kind = "reply"
	React  Kind = "react"
	Style  Kind = "style"
	Habit  Kind = "habit"
)

// Limits of what is kept.
const (
	MaxPerScope = 20
	maxTrigger  = 100
	maxAction   = 300
	maxName     = 40
	maxNote     = 100
)

// OnReply is a react that fires when the person replies to the agent.
const OnReply = "reply_to_me"

// Fields are the fixed choices of a request.
type Fields struct {
	On string `json:"on,omitempty"`
	// Direction means the action of a reply goes to the model; otherwise it is
	// sent as it is.
	Direction bool   `json:"direction,omitempty"`
	Length    string `json:"length,omitempty"`
	Tone      string `json:"tone,omitempty"`
	Emoji     string `json:"emoji,omitempty"`
	Rich      *bool  `json:"rich,omitempty"`
	Language  string `json:"language,omitempty"`
}

// Request is one kept wish. Exactly one of Chat (a group) and User (a person) is
// set.
type Request struct {
	ID         int64
	Chat, User int64
	Kind       Kind
	// Trigger is the phrase of a reply or react. Action is the name, the fixed
	// reply or direction, the emoji, the free note of a style, or the habit.
	Trigger, Action string
	Fields          Fields
	By              int64
	At              time.Time
}

// ErrRefused is a request that may not be kept.
var ErrRefused = errors.New("requests: refused")

// Key is what a new request of the same scope and kind replaces.
func (r Request) Key() string {
	switch r.Kind {
	case Reply, React:
		if r.Fields.On == OnReply {
			return OnReply
		}
		return Normal(r.Trigger)
	case Habit:
		return Normal(r.Action)
	}
	return ""
}

// Merge is old with what next says over it: the choices of a style that next
// leaves open stay.
func Merge(old, next Request) Request {
	if next.Kind != Style {
		return next
	}
	pick := func(a, b string) string {
		if b != "" {
			return b
		}
		return a
	}
	f, n := old.Fields, next.Fields
	next.Fields = Fields{Length: pick(f.Length, n.Length), Tone: pick(f.Tone, n.Tone), Emoji: pick(f.Emoji, n.Emoji),
		Language: pick(f.Language, n.Language), Rich: f.Rich}
	if n.Rich != nil {
		next.Fields.Rich = n.Rich
	}
	next.Action = pick(old.Action, next.Action)
	return next
}

// Clean puts the texts on one line.
func (r Request) Clean() Request {
	one := func(s string) string { return strings.Join(strings.Fields(s), " ") }
	r.Trigger, r.Action = one(r.Trigger), one(r.Action)
	if r.Kind == React {
		r.Action = strings.ReplaceAll(r.Action, "\ufe0f", "")
		if r.Action == "" {
			r.Action = "❤"
		}
	}
	return r
}

// Check reports why a request may not be kept, or applied: it is called both
// times. The error wraps ErrRefused and names no text.
func (r Request) Check() error {
	if (r.Chat == 0) == (r.User == 0) || !r.fits() {
		return ErrRefused
	}
	return nil
}

func (r Request) fits() bool {
	switch r.Kind {
	case CallMe:
		return r.User > 0 && isName(r.Action)
	case Reply:
		return r.trigger() && r.sized() && (r.Fields.Direction || sayable(r.Action))
	case React:
		return r.reaction()
	case Style:
		return r.styled()
	case Habit:
		return r.sized() && polite(r.Action)
	}
	return false
}

// sized is an action of the usual size that asks for nothing secret.
func (r Request) sized() bool { return within(r.Action, 1, maxAction) && safe(r.Action) }

func (r Request) reaction() bool {
	onReply := r.Fields.On == OnReply && r.Trigger == ""
	return (onReply || r.Fields.On == "" && r.trigger()) && isEmoji(r.Action)
}

func (r Request) styled() bool {
	if !within(r.Action, 0, maxNote) || !safe(r.Action) || !polite(r.Action) {
		return false
	}
	f := r.Fields
	one := func(v string, list ...string) bool { return v == "" || slices.Contains(list, v) }
	return one(f.Length, "short", "long") && one(f.Tone, "friendly", "formal", "witty", "brief") &&
		one(f.Emoji, "none", "few", "many") && one(f.Language, "fa", "en") &&
		(f != Fields{} || r.Action != "")
}

func (r Request) trigger() bool {
	t := Normal(r.Trigger)
	return within(r.Trigger, 2, maxTrigger) && t != "" && !strings.HasPrefix(strings.TrimSpace(r.Trigger), "/") &&
		!isStop(t) && safe(r.Trigger)
}

func within(s string, lo, hi int) bool {
	n := utf8.RuneCountInString(s)
	return n >= lo && n <= hi
}
