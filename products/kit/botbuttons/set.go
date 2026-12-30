// Package botbuttons lets an operator arrange the buttons of a bot that keeps
// no database of its own. The bot declares its screens once (Set); the service
// that serves the editor builds a kit/bottext registry from that declaration,
// and the bot applies what was arranged to every keyboard as it leaves.
//
// Only buttons are arranged: labels, order, colour, hiding and the operator's
// own buttons. The texts stay the bot's.
package botbuttons

import (
	"encoding/json"
	"strings"

	"github.com/mrjvadi/products/kit/bottext"
)

// Value marks, in a declared label, the part the bot fills in ("Confirm {}").
// An operator's label keeps it where they put it, and at the end otherwise, so
// an amount on a button is never lost.
const Value = "{}"

// Lock says why a button cannot be removed; it can still be moved and renamed.
type Lock string

// The locks.
const (
	Free Lock = ""
	Back Lock = "back"
	Pay  Lock = "pay" // pays, or confirms something with money
	Join Lock = "join"
	Flow Lock = "flow" // cancel, or a step that cannot be finished without it
)

// Button is one button the bot builds.
type Button struct {
	Key   string `json:"key,omitempty"`
	Label string `json:"label,omitempty"`
	// Msg is the catalogue key of the label, for a bot with several languages.
	Msg string `json:"msg,omitempty"`
	// Data is the callback data of the built button, a prefix when it ends with
	// "*". "" for a button known by its label alone: a link, a copy button, or
	// one that is a link in one setup and a press in another.
	Data  string `json:"data,omitempty"`
	Style string `json:"style,omitempty"`
	Lock  Lock   `json:"lock,omitempty"`
	// Switch is the feature switch that closes it, "" for none.
	Switch string `json:"switch,omitempty"`
	// List marks rows built from data (one per campaign); Label is a sample.
	// They move as one block.
	List bool `json:"list,omitempty"`
}

// Screen is a keyboard the bot builds, in the order it builds it.
type Screen struct {
	ID string `json:"id"`
	// Title is what the panel calls the screen.
	Title string `json:"title"`
	// Target is the callback data that opens this screen with nothing chosen
	// first; an operator's own button may lead here.
	Target string     `json:"target,omitempty"`
	Rows   [][]Button `json:"rows"`
}

// Set is every screen of a bot.
type Set struct {
	Screens []Screen `json:"screens"`
}

// Marshal is the declaration as it travels.
func (s Set) Marshal() json.RawMessage {
	b, err := json.Marshal(s)
	if err != nil {
		return nil // strings and booleans only: it cannot fail
	}
	return b
}

// Parse reads a declaration.
func Parse(raw []byte) (Set, error) {
	var s Set
	err := json.Unmarshal(raw, &s)
	return s, err
}

// textKey is the message every screen of a registry needs; no bot sends it.
func textKey(screen string) string { return "screen." + screen }

// group is the section of the screens in the editor.
const group = "Screens"

// Registry is the declaration as kit/bottext reads it.
func (s Set) Registry() bottext.Registry {
	var r bottext.Registry
	for _, sc := range s.Screens {
		title := sc.Title
		r.Texts = append(r.Texts, bottext.Text{Key: textKey(sc.ID), Group: group, Title: title, When: title,
			Default: title, NoGlobals: true})
		out := bottext.Screen{ID: sc.ID, Text: textKey(sc.ID)}
		if sc.Target != "" {
			out.Target = title
		}
		for _, row := range sc.Rows {
			var line []bottext.Button
			for _, b := range row {
				if b.List {
					line = append(line, bottext.Button{Data: true, Key: b.Key, Default: b.Label, Msg: b.Msg})
					continue
				}
				why := bottext.LockReason("")
				switch b.Lock {
				case Back, Pay, Join:
					why = bottext.LockReason(b.Lock)
				}
				line = append(line, bottext.Button{Key: b.Key, Msg: b.Msg, Default: b.Label,
					Fixed: b.Lock != Free, Why: why, Style: b.Style})
			}
			out.Rows = append(out.Rows, line)
		}
		r.Screens = append(r.Screens, out)
	}
	r.Globals = bottext.UserVars()
	if len(r.Screens) > 0 {
		r.Start = r.Screens[0].ID
	}
	return r
}

// Screen is the declared screen of id.
func (s Set) Screen(id string) (Screen, bool) {
	for _, sc := range s.Screens {
		if sc.ID == id {
			return sc, true
		}
	}
	return Screen{}, false
}

// matches reports whether data is what b's Data says.
func (b Button) matches(data string) bool {
	if prefix, ok := strings.CutSuffix(b.Data, "*"); ok {
		return data != "" && strings.HasPrefix(data, prefix)
	}
	return b.Data == data
}
