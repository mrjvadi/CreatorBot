package botkit

import (
	"fmt"
	"unicode"
	"unicode/utf8"

	"github.com/mrjvadi/platform-sdk-go/botkit/fa"
	"github.com/mrjvadi/platform-sdk-go/tg"
)

// Kb builds an inline keyboard row by row.
type Kb struct {
	rows   [][]tg.InlineKeyboardButton
	screen string
	half   bool // the last row holds one button of Pack that leaves room for another
}

// NewKb starts an empty keyboard.
func NewKb() *Kb { return &Kb{} }

// Screen names the declared screen this keyboard is, so an operator's
// arrangement of it can be applied as it leaves (Sender.Arrange).
func (k *Kb) Screen(id string) *Kb {
	k.screen = id
	return k
}

// Row adds a row of buttons.
func (k *Kb) Row(btns ...tg.InlineKeyboardButton) *Kb {
	if len(btns) > 0 {
		k.rows, k.half = append(k.rows, btns), false
	}
	return k
}

// halfRow is how wide a label may be (labelWidth) to share a row with another
// on a phone; a longer one would be cut. It is about 18 Persian letters after
// an emoji.
const halfRow = 44

// Pack adds buttons in order, two short ones to a row. A long one, or the
// coloured main action, takes a row of its own.
func (k *Kb) Pack(btns ...tg.InlineKeyboardButton) *Kb {
	for _, b := range btns {
		fits := b.Style == "" && labelWidth(b.Text) <= halfRow
		if last := len(k.rows) - 1; fits && k.half {
			k.rows[last] = append(k.rows[last], b)
			k.half = false
			continue
		}
		k.Row(b)
		k.half = fits
	}
	return k
}

// labelWidth is how wide a label is drawn, in half Persian letters: a Latin
// letter is wider, an emoji wider still, and a joining mark takes no room.
func labelWidth(s string) int {
	n := 0
	for _, r := range s {
		switch {
		case unicode.In(r, unicode.Mn, unicode.Me, unicode.Cf):
		case r >= 0x2300 && unicode.Is(unicode.So, r):
			n += 5
		case r < unicode.MaxLatin1 && unicode.IsLetter(r):
			n += 3
		default:
			n += 2
		}
	}
	return n
}

// Markup returns the Telegram markup, or nil when there are no buttons.
func (k *Kb) Markup() *tg.InlineKeyboardMarkup {
	if k == nil || len(k.rows) == 0 {
		return nil
	}
	return &tg.InlineKeyboardMarkup{InlineKeyboard: k.rows}
}

// Btn is a callback button. data is checked against the 64-byte limit when
// sent by Telegram; build token buttons with Data.
func Btn(text, data string) tg.InlineKeyboardButton {
	return tg.InlineKeyboardButton{Text: fa.KeepOrder(text), CallbackData: data}
}

// Button styles (Bot API `style`). Per the style guide a page has at most one
// colored button.
const (
	StylePrimary = "primary"
	StyleSuccess = "success"
	StyleDanger  = "danger"
)

// BtnPrimary is a callback button for the page's main action.
func BtnPrimary(text, data string) tg.InlineKeyboardButton { return styled(text, data, StylePrimary) }

// BtnSuccess is a callback button that confirms a paid action.
func BtnSuccess(text, data string) tg.InlineKeyboardButton { return styled(text, data, StyleSuccess) }

// BtnDanger is a callback button for deleting or cancelling something that
// cannot be undone.
func BtnDanger(text, data string) tg.InlineKeyboardButton { return styled(text, data, StyleDanger) }

func styled(text, data, style string) tg.InlineKeyboardButton {
	b := Btn(text, data)
	b.Style = style
	return b
}

// CopyNoop is the callback_data of the fallback button CopyBtn returns when the
// value cannot be copied. Register `Callback(botkit.CopyNoop, ...)` to answer
// it (answering with nothing is enough).
const CopyNoop = "noop"

// MaxCopyLen is Telegram's limit for a copy_text button, in characters.
const MaxCopyLen = 256

// CopyBtn is a button that copies value to the clipboard when tapped. If value
// is empty or longer than 256 characters (runes) it does not fail: it returns a
// harmless callback button with data CopyNoop, so the page still renders (the
// value stays visible in the message text inside <code>). Use CopyBtnErr to
// detect that case.
func CopyBtn(text, value string) tg.InlineKeyboardButton {
	b, err := CopyBtnErr(text, value)
	if err != nil {
		return Btn(text, CopyNoop)
	}
	return b
}

// CopyBtnErr is CopyBtn that reports an empty or over-long value as an error.
func CopyBtnErr(text, value string) (tg.InlineKeyboardButton, error) {
	n := utf8.RuneCountInString(value)
	if n < 1 || n > MaxCopyLen {
		return tg.InlineKeyboardButton{}, fmt.Errorf("botkit: copy_text must be 1-%d characters, got %d", MaxCopyLen, n)
	}
	return tg.InlineKeyboardButton{Text: fa.KeepOrder(text), CopyText: &tg.CopyTextButton{Text: value}}, nil
}

// Back is the guide's «↩️ بازگشت» (one level up) callback button.
func Back(data string) tg.InlineKeyboardButton { return Btn("↩️ بازگشت", data) }

// Home is the guide's «🏠 منوی اصلی» callback button.
func Home(data string) tg.InlineKeyboardButton { return Btn("🏠 منوی اصلی", data) }

// URLBtn is a link button (a deep link to another bot, for instance).
func URLBtn(text, url string) tg.InlineKeyboardButton {
	return tg.InlineKeyboardButton{Text: fa.KeepOrder(text), URL: url}
}

// ReplyKb builds a reply keyboard.
type ReplyKb struct{ m tg.ReplyKeyboardMarkup }

// NewReplyKb starts a resized, one-time reply keyboard.
func NewReplyKb() *ReplyKb {
	return &ReplyKb{m: tg.ReplyKeyboardMarkup{ResizeKeyboard: true, OneTimeKeyboard: true}}
}

// Row adds a row.
func (r *ReplyKb) Row(btns ...tg.KeyboardButton) *ReplyKb {
	if len(btns) > 0 {
		r.m.Keyboard = append(r.m.Keyboard, btns)
	}
	return r
}

// Placeholder sets the input-field hint.
func (r *ReplyKb) Placeholder(s string) *ReplyKb { r.m.InputFieldPlaceholder = s; return r }

// Markup returns the Telegram markup.
func (r *ReplyKb) Markup() *tg.ReplyKeyboardMarkup { m := r.m; return &m }

// TextBtn is a plain reply-keyboard button.
func TextBtn(text string) tg.KeyboardButton { return tg.KeyboardButton{Text: text} }

// PickUserBtn opens Telegram's user picker for one human (not a bot). The pick
// arrives as Message.UsersShared with the same requestID; read it with
// SharedUser.
func PickUserBtn(text string, requestID int) tg.KeyboardButton {
	no := false
	return tg.KeyboardButton{Text: text, RequestUsers: &tg.KeyboardButtonRequestUsers{
		RequestID: requestID, UserIsBot: &no, MaxQuantity: 1,
	}}
}

// RemoveKb is the markup that removes a reply keyboard.
func RemoveKb() tg.ReplyKeyboardRemove { return tg.ReplyKeyboardRemove{RemoveKeyboard: true} }

// SharedUser returns the single user shared for requestID, if the message is
// that answer. The id is Telegram-attested, but it is still only an identifier:
// confirm who it is with the person before money moves.
func SharedUser(m *tg.Message, requestID int) (tg.SharedUser, bool) {
	if m == nil || m.UsersShared == nil || m.UsersShared.RequestID != requestID || len(m.UsersShared.Users) != 1 {
		return tg.SharedUser{}, false
	}
	return m.UsersShared.Users[0], true
}
