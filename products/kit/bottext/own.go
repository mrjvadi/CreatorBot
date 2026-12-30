package bottext

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/mrjvadi/platform-sdk-go/tg"
)

// ErrNoOwnText: an own button's message cannot be sent.
var ErrNoOwnText = errors.New("bottext: the button has no message")

func (b *Book) ownButton(ctx context.Context, id string) (OwnButton, bool) {
	if !ownIDRE.MatchString(id) {
		return OwnButton{}, false
	}
	key := ownPrefix + id
	o, ok := b.snapshot(ctx).Overrides[key]
	if !ok {
		return OwnButton{}, false
	}
	own, ok := decode[OwnButton](o)
	if !ok {
		b.report(ctx, key, ReasonInvalid)
	}
	return own, ok
}

// perLanguage is the owner's value of key in the language of ctx, else the
// Persian one, else any.
func (b *Book) perLanguage(ctx context.Context, key string) (string, bool) {
	all := b.snapshot(ctx).Overrides
	codes := []string{b.code(ctx), b.home.code}
	for _, l := range b.cat.Languages() {
		codes = append(codes, l.Code)
	}
	for _, code := range codes {
		if o := all[storeKey(code, key)]; o.Value != nil {
			return *o.Value, true
		}
	}
	return "", false
}

func (b *Book) ownOn(ctx context.Context) bool { return b.ownSwitch == nil || b.ownSwitch(ctx) }

// works reports whether an own button can still do what it says.
func (b *Book) works(own OwnButton) bool {
	switch own.Kind {
	case OwnLink:
		return safeLink(own.URL)
	case OwnScreen:
		return b.screens[own.Screen].Target != ""
	}
	return own.Kind == OwnText
}

// shownOwn is an own button and its label when it goes on a keyboard now.
func (b *Book) shownOwn(ctx context.Context, id string, reply bool) (OwnButton, string, bool) {
	own, ok := b.ownButton(ctx, id)
	if !ok || own.Removed || !b.ownOn(ctx) || !b.works(own) || reply && own.Kind == OwnLink {
		return own, "", false
	}
	label, ok := b.perLanguage(ctx, labelPrefix+id)
	if !ok {
		return own, "", false
	}
	label, err := checkLabel(label)
	if !knownStyle(own.Style) {
		own.Style = ""
	}
	if own.Style == styleNone {
		own.Style = ""
	}
	return own, label, err == nil
}

// ownKey is the inline button of an own button.
func ownKey(btn Button) tg.InlineKeyboardButton {
	k := tg.InlineKeyboardButton{Text: btn.Default, Style: btn.Style, IconCustomEmojiID: btn.own.Icon}
	if btn.own.Kind == OwnLink {
		k.URL = btn.own.URL
	} else {
		k.CallbackData = CallbackPrefix + strings.TrimPrefix(btn.Key, ownMark)
	}
	return k
}

// OwnAction is what a press on an own button asks for.
type OwnAction struct {
	ID   string
	Kind string // OwnScreen or OwnText
	// Screen to open, for OwnScreen: one of those declared with a Target.
	Screen string
}

// Own reads the callback data of an own button. It is false for other data, for
// an id this instance does not have and while own buttons are switched off. A
// removed button still answers: its old messages are on users' phones.
func (b *Book) Own(ctx context.Context, data string) (OwnAction, bool) {
	id, ok := strings.CutPrefix(data, CallbackPrefix)
	if !ok || !b.ownOn(ctx) {
		return OwnAction{}, false
	}
	own, ok := b.ownButton(ctx, id)
	if !ok || own.Kind == OwnLink || !b.works(own) {
		return OwnAction{}, false
	}
	return OwnAction{ID: id, Kind: own.Kind, Screen: own.Screen}, true
}

// OwnPressed is Own for a keyboard under the chat box, which sends the label.
func (b *Book) OwnPressed(ctx context.Context, pressed string) (OwnAction, bool) {
	all := b.snapshot(ctx).Overrides
	var ids []string
	for stored, o := range all {
		_, key := splitKey(stored)
		if id, ok := strings.CutPrefix(key, labelPrefix); ok && o.Value != nil && *o.Value == pressed {
			ids = append(ids, id)
		}
	}
	// Buttons on keyboards now come before removed ones.
	slices.SortFunc(ids, func(x, y string) int {
		a, _ := b.ownButton(ctx, x)
		c, _ := b.ownButton(ctx, y)
		if a.Removed != c.Removed {
			if a.Removed {
				return 1
			}
			return -1
		}
		return strings.Compare(x, y)
	})
	for _, id := range ids {
		if action, ok := b.Own(ctx, CallbackPrefix+id); ok {
			return action, true
		}
	}
	return OwnAction{}, false
}

// SendOwn renders the message of an own text button and hands it to send.
// There is no default behind it: a message that cannot be sent is recorded for
// the owner.
func (b *Book) SendOwn(ctx context.Context, id string, v Values, send func(html string) error) error {
	p := b.in(b.code(ctx))
	src, ok := b.perLanguage(ctx, textPrefix+id)
	if !ok {
		return ErrNoOwnText
	}
	key := storeKey(p.code, textPrefix+id)
	html, reason := p.build(ctx, p.ownText(id), src, v)
	if reason != "" {
		b.report(ctx, key, reason)
		return ErrNoOwnText
	}
	err := send(html)
	if err != nil && refused(err) {
		b.report(ctx, key, ReasonRefused)
	}
	return err
}

// ownText is the declaration an own message is checked against: the values
// every text has, and none it must keep.
func (p *page) ownText(id string) Text { return Text{Key: textPrefix + id} }

// safeLink is an address an own button may open.
func safeLink(href string) bool {
	if rest, ok := strings.CutPrefix(href, "tg://"); ok {
		return rest != "" && plainAddress("https://"+rest)
	}
	_, ok := linkHost(href)
	return ok
}
