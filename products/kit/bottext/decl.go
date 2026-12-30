// Package bottext is the one way a bot turns an owner's text into a message.
// A product declares its texts, buttons and screens (Registry); the panel edits
// them and the bot sends them through the same path:
//
//	owner text -> strict parser -> tree -> fill -> Telegram HTML
//
// A filled value is a leaf of the tree and is never read again, so a value can
// neither name another value nor carry markup.
package bottext

import "github.com/mrjvadi/products/kit/lang"

// Kind says what a value is, which decides its default length cap and how it is
// shown in the panel.
type Kind string

// The kinds.
const (
	KindText   Kind = "text"
	KindMoney  Kind = "money"
	KindNumber Kind = "number"
	KindDate   Kind = "date"
	KindCode   Kind = "code"
)

// Limits, all in UTF-16 units as Telegram counts them (MaxSource is bytes).
const (
	MaxMessage = 4096
	MaxCaption = 1024
	MaxValue   = 256
	MaxLabel   = 32
	MaxSource  = 16 << 10
	MaxDepth   = 8
)

// BackScreen as a Button.To returns to the previous screen of the demo.
const BackScreen = "@back"

// Var is one value the product computes and an owner may place in a text. It
// names a string, never a field, a setting or a method.
type Var struct {
	Name   string `json:"name"`
	Label  string `json:"label"`
	Sample string `json:"sample"`
	Kind   Kind   `json:"kind"`
	// Max is the longest value; zero means the default of the kind.
	Max int `json:"max,omitempty"`
	// Clickable leaves a text value as it is. By default a text value cannot
	// become a link, mention, command or hashtag, because users choose it.
	Clickable bool `json:"-"`
	// button is set on the value holding a button's label (see Text.Buttons).
	button string
}

func (v Var) limit() int {
	if v.Max > 0 {
		return v.Max
	}
	switch v.Kind {
	case KindMoney, KindNumber, KindDate:
		return 64
	}
	return MaxValue
}

// Text is one message the bot sends.
type Text struct {
	Key string
	// Msg is the catalogue key of the text; empty: "text."+Key. Its title and
	// when are under Msg+".title" and Msg+".when".
	Msg   string
	Group string
	// GroupMsg is the catalogue key of Group, for a product whose panel has more
	// than one language.
	GroupMsg string
	Title    string
	// When says in the owner's words when the bot sends it.
	When    string
	Default string
	Vars    []Var
	// Required are names of Vars an edited text must keep.
	Required []string
	// Buttons are keys of buttons the text names besides those on its own
	// screens. Every such button is a value of the text, {btn_<key>} (a key's
	// "btn." is not repeated), filled with the label in force without its emoji,
	// so a renamed button keeps its texts right.
	Buttons []string
	// Max is the message limit: MaxMessage (zero) or MaxCaption.
	Max int
	// NoGlobals leaves out the registry's Globals, for a text not sent to a user.
	NoGlobals bool
}

func (t Text) max() int {
	if t.Max > 0 {
		return t.Max
	}
	return MaxMessage
}

// Button is one button under a message. An owner changes its label and whether
// it shows; where it leads and what it does stay the product's.
type Button struct {
	Key string
	// Msg is the catalogue key of the label; empty: "button."+Key.
	Msg     string
	Default string
	// To is the screen a press leads to in the demo: a screen id, BackScreen,
	// or "" when the press does something the demo cannot show.
	To string
	// Fixed keeps a button the flow cannot work without (pay, back) visible.
	Fixed bool
	// Why says what a Fixed button is for; the panel words it.
	Why LockReason
	// Style colours the button: "primary", "success" or "danger"; one per
	// screen, and danger only where Screen.Confirm.
	Style string
	// Data marks a sample row of a dynamic list (a product): not editable.
	Data bool

	// plain: the owner took the declared colour away.
	plain bool
	// own is set on an owner's button.
	own *OwnButton
	// icon is the custom emoji before the label.
	icon string
}

// LockReason is why a button cannot be taken off.
type LockReason string

// The reasons; empty is "the step cannot be finished without it".
const (
	LockBack LockReason = "back"
	LockPay  LockReason = "pay"
	LockJoin LockReason = "join"
)

// Screen is a message with its buttons.
type Screen struct {
	ID   string
	Text string // key of the Text
	// Confirm asks before money or something that cannot be undone.
	Confirm bool
	// Reply makes Rows a keyboard under the chat box instead of under the message.
	Reply bool
	Rows  [][]Button
	// Target, when set, lets an owner's button open this screen; it is what the
	// panel calls the screen. Only a screen that needs no parameters.
	Target string
	// NoKeys marks a message that cannot carry buttons (a notice); the panel
	// offers none.
	NoKeys bool
}

// Registry is everything a product declares.
type Registry struct {
	Texts   []Text
	Screens []Screen
	// Start is the screen /start opens.
	Start string
	// Globals are Vars available in every text sent to a user.
	Globals []Var
}

// UserVars are the Globals every bot has. A product appends its own. Their
// words are in kit/lang under "var.<name>".
func UserVars() []Var {
	p := lang.Kit().Printer(lang.Default)
	v := func(name string, kind Kind, limit int) Var {
		return Var{Name: name, Label: p.T("var." + name + ".label"), Sample: p.T("var." + name + ".sample"), Kind: kind, Max: limit}
	}
	username := v("username", KindText, 33)
	username.Clickable = true
	return []Var{v("first_name", KindText, 64), username, v("user_id", KindCode, 20),
		v("bot_name", KindText, 64), v("date", KindDate, 0), v("time", KindDate, 0)}
}

// vars are the values text t may use, its own first.
func (r Registry) vars(t Text) []Var {
	if t.NoGlobals {
		return t.Vars
	}
	return append(append([]Var(nil), t.Vars...), r.Globals...)
}
