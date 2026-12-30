package bottext

import (
	"cmp"
	"context"
	"slices"

	"github.com/mrjvadi/platform-sdk-go/tg"

	"github.com/mrjvadi/products/kit/emojilib"
)

// Label is the label in force of a button and whether it shows, in the
// language of ctx.
func (b *Book) Label(ctx context.Context, key string) (string, bool) {
	p := b.in(b.code(ctx))
	btn, ok := p.buttons[key]
	if !ok {
		return "", false
	}
	stored := storeKey(p.code, key)
	o := b.snapshot(ctx).Overrides[stored]
	visible := btn.Fixed || !o.Hidden
	if o.Value == nil {
		return btn.Default, visible
	}
	l, err := checkLabel(*o.Value)
	if err != nil {
		b.report(ctx, stored, ReasonInvalid)
		return btn.Default, visible
	}
	return l, visible
}

// colour is the owner's colour of a button, and whether they chose one.
func (b *Book) colour(ctx context.Context, key string) (string, bool) {
	o := b.snapshot(ctx).Overrides[stylePrefix+key]
	switch {
	case o.Value == nil || !knownStyle(*o.Value):
		return "", false
	case *o.Value == styleNone:
		return "", true
	}
	return *o.Value, true
}

func knownStyle(s string) bool {
	return s == styleNone || s == "primary" || s == "success" || s == "danger"
}

// icon is the custom emoji the owner put before a button's label, "" for none.
func (b *Book) icon(ctx context.Context, key string) string {
	o := b.snapshot(ctx).Overrides[iconPrefix+key]
	if o.Value == nil || !emojilib.ValidID(*o.Value) {
		return ""
	}
	return *o.Value
}

// layout is the owner's arrangement of a screen; false when there is none or it
// cannot be read, and the declared one holds.
func (b *Book) layout(ctx context.Context, screen string) (Layout, bool) {
	key := layoutPrefix + screen
	o, ok := b.snapshot(ctx).Overrides[key]
	if !ok || o.Value == nil {
		return Layout{}, false
	}
	l, ok := decode[Layout](o)
	if !ok {
		b.report(ctx, key, ReasonInvalid)
	}
	return l, ok
}

func buttonCell(btn Button) cell[Button] {
	c := cell[Button]{v: btn, locked: btn.Fixed, back: isBack(btn)}
	if !btn.Data {
		c.key = btn.Key
	}
	return c
}

func isBack(b Button) bool { return b.To == BackScreen || b.Why == LockBack }

// declaredCells are the visible buttons of a screen with their labels in force.
func (b *Book) declaredCells(ctx context.Context, s Screen) [][]cell[Button] {
	var out [][]cell[Button]
	for _, row := range s.Rows {
		var kept []cell[Button]
		for _, btn := range row {
			if !btn.Data {
				label, visible := b.Label(ctx, btn.Key)
				if !visible {
					continue
				}
				btn.Default = label
				btn.icon = b.icon(ctx, btn.Key)
				if style, chosen := b.colour(ctx, btn.Key); chosen {
					btn.Style, btn.plain = style, style == ""
				}
			}
			kept = append(kept, buttonCell(btn))
		}
		if len(kept) > 0 {
			out = append(out, kept)
		}
	}
	return out
}

// Rows are the buttons of a screen as they are sent: the owner's arrangement,
// labels and own buttons over the declaration. Sample rows of a dynamic list
// are returned as declared.
func (b *Book) Rows(ctx context.Context, screen string) [][]Button {
	s := b.in(b.code(ctx)).screens[screen]
	built := b.declaredCells(ctx, s)
	lay, ok := b.layout(ctx, screen)
	if !ok {
		return values(built)
	}
	out := arrange(lay, built, func(id string) (cell[Button], bool) {
		own, label, ok := b.shownOwn(ctx, id, s.Reply)
		return cell[Button]{v: Button{Key: ownMark + id, Default: label, Style: own.Style, own: &own}}, ok
	})
	// A keyboard under the chat box with nothing on it would leave the user
	// without a menu.
	if len(out) == 0 && s.Reply {
		return values(built)
	}
	return values(out)
}

// Is reports whether pressed is a label of the button: the one in force, or the
// default, a former default or the owner's of any language. A reply keyboard stays on a user's
// phone after the language or the label changes.
func (b *Book) Is(ctx context.Context, key, pressed string) bool {
	btn, ok := b.buttons[key]
	if !ok {
		return false
	}
	if slices.Contains(b.cat.Former(buttonMsg(btn)), pressed) {
		return true
	}
	overrides := b.snapshot(ctx).Overrides
	for _, l := range b.cat.Languages() {
		if o := overrides[storeKey(l.Code, key)]; o.Value != nil && *o.Value == pressed {
			return true
		}
		if b.in(l.Code).buttons[key].Default == pressed {
			return true
		}
	}
	return false
}

// Which is the first of keys whose label pressed is: the labels in force first,
// then those of every language.
func (b *Book) Which(ctx context.Context, pressed string, keys ...string) (string, bool) {
	for _, key := range keys {
		if label, visible := b.Label(ctx, key); visible && label == pressed {
			return key, true
		}
	}
	for _, key := range keys {
		if _, visible := b.Label(ctx, key); visible && b.Is(ctx, key, pressed) {
			return key, true
		}
	}
	return "", false
}

// Inline is the keyboard under a screen. action supplies what each product
// button does (callback data, address); the label is set here, so an owner's
// text can never change the action. Own buttons are made here: action never
// sees them.
func (b *Book) Inline(ctx context.Context, screen string, action func(Button) tg.InlineKeyboardButton) *tg.InlineKeyboardMarkup {
	kb := &tg.InlineKeyboardMarkup{InlineKeyboard: [][]tg.InlineKeyboardButton{}}
	for _, row := range b.Rows(ctx, screen) {
		out := make([]tg.InlineKeyboardButton, 0, len(row))
		for _, btn := range row {
			if btn.own != nil {
				out = append(out, ownKey(btn))
				continue
			}
			made := action(btn)
			made.Text = btn.Default
			made.Style = cmp.Or(btn.Style, made.Style)
			if btn.plain {
				made.Style = ""
			}
			made.IconCustomEmojiID = cmp.Or(btn.icon, made.IconCustomEmojiID)
			out = append(out, made)
		}
		kb.InlineKeyboard = append(kb.InlineKeyboard, out)
	}
	return kb
}

// ReplyKeyboard is the keyboard under the chat box for a screen.
func (b *Book) ReplyKeyboard(ctx context.Context, screen string) *tg.ReplyKeyboardMarkup {
	kb := &tg.ReplyKeyboardMarkup{Keyboard: [][]tg.KeyboardButton{}, ResizeKeyboard: true}
	for _, row := range b.Rows(ctx, screen) {
		out := make([]tg.KeyboardButton, 0, len(row))
		for _, btn := range row {
			icon := btn.icon
			if btn.own != nil {
				icon = btn.own.Icon
			}
			out = append(out, tg.KeyboardButton{Text: btn.Default, IconCustomEmojiID: icon})
		}
		kb.Keyboard = append(kb.Keyboard, out)
	}
	return kb
}

// Match is the key of the reply-keyboard button of screen whose label the user
// sent, in any language (see Is). An own button is matched by OwnPressed.
func (b *Book) Match(ctx context.Context, screen, pressed string) (string, bool) {
	var keys []string
	for _, row := range b.screens[screen].Rows {
		for _, btn := range row {
			if btn.Data && btn.Default == pressed {
				return btn.Key, true
			}
			if !btn.Data {
				keys = append(keys, btn.Key)
			}
		}
	}
	return b.Which(ctx, pressed, keys...)
}
