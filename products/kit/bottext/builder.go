package bottext

import (
	"cmp"
	"context"
	"strings"

	"github.com/mrjvadi/platform-sdk-go/tg"
)

// Slot is a button a bot built by hand. Key is the declared button it is; empty
// for a row built from data, which the owner moves as one block.
type Slot struct {
	Key    string
	Button tg.InlineKeyboardButton
}

// Keyboard collects the buttons of one screen for Markup, for a bot that
// decides in code which of them show. The order written here is the order
// until the owner arranges the screen.
type Keyboard struct {
	screen string
	rows   [][]Slot
}

// NewKeyboard is a keyboard of a declared screen; "" for a message no screen
// declares, which the owner cannot arrange.
func NewKeyboard(screen string) *Keyboard { return &Keyboard{screen: screen} }

// Row adds a row, leaving out the buttons with no label (hidden ones).
func (k *Keyboard) Row(slots ...Slot) *Keyboard {
	var shown []Slot
	for _, s := range slots {
		if s.Button.Text != "" {
			shown = append(shown, s)
		}
	}
	if len(shown) > 0 {
		k.rows = append(k.rows, shown)
	}
	return k
}

// Markup is the keyboard as the owner arranged it, nil when nothing is on it.
func (b *Book) Markup(ctx context.Context, k *Keyboard) *tg.InlineKeyboardMarkup {
	if k == nil {
		return nil
	}
	s := b.in(b.code(ctx)).screens[k.screen]
	declared := map[string]Button{}
	for _, row := range s.Rows {
		for _, btn := range row {
			declared[btn.Key] = btn
		}
	}
	built := make([][]cell[tg.InlineKeyboardButton], len(k.rows))
	for i, row := range k.rows {
		for _, slot := range row {
			d := declared[slot.Key]
			if style, chosen := b.colour(ctx, slot.Key); chosen && slot.Key != "" {
				slot.Button.Style = style
			}
			if icon := b.icon(ctx, slot.Key); icon != "" && slot.Key != "" {
				slot.Button.IconCustomEmojiID = icon
			}
			built[i] = append(built[i], cell[tg.InlineKeyboardButton]{key: slot.Key, v: slot.Button,
				locked: d.Fixed, back: isBack(d)})
		}
	}
	rows := values(built)
	if lay, ok := b.layout(ctx, k.screen); ok && k.screen != "" {
		rows = values(arrange(lay, built, func(id string) (cell[tg.InlineKeyboardButton], bool) {
			own, label, ok := b.shownOwn(ctx, id, false)
			return cell[tg.InlineKeyboardButton]{v: ownKey(Button{Key: ownMark + id, Default: label, Style: own.Style, own: &own})}, ok
		}))
	}
	if len(rows) == 0 {
		return nil
	}
	return &tg.InlineKeyboardMarkup{InlineKeyboard: rows}
}

// Arranged is Markup for a keyboard already built: a button that carries the
// label in force of one the screen declares, alone or before a "(…)", is that
// button, and any other is a row of data. For screen "" only the buttons with
// no label (hidden ones) are dropped.
func (b *Book) Arranged(ctx context.Context, screen string, built *tg.InlineKeyboardMarkup) *tg.InlineKeyboardMarkup {
	labels := map[string]string{}
	for _, row := range b.in(b.code(ctx)).screens[screen].Rows {
		for _, btn := range row {
			if label, visible := b.Label(ctx, btn.Key); visible && !btn.Data {
				labels[label] = btn.Key
			}
		}
	}
	k := NewKeyboard(screen)
	if built != nil {
		for _, row := range built.InlineKeyboard {
			slots := make([]Slot, len(row))
			for i, button := range row {
				stem, _, _ := strings.Cut(button.Text, " (")
				slots[i] = Slot{Key: cmp.Or(labels[button.Text], labels[stem]), Button: button}
			}
			k.Row(slots...)
		}
	}
	return b.Markup(ctx, k)
}

// Extra is the keyboard of a message sent with no buttons of the bot's own:
// what the owner added under the text, nil when nothing.
func (b *Book) Extra(ctx context.Context, text string) *tg.InlineKeyboardMarkup {
	for _, s := range b.home.reg.Screens {
		if s.Text == text && !s.NoKeys && !s.Reply {
			return b.Markup(ctx, NewKeyboard(s.ID))
		}
	}
	return nil
}

// Empty reports that no button was added.
func (k *Keyboard) Empty() bool { return len(k.rows) == 0 }
