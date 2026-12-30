package bottext

import (
	"context"
	"strings"
	"testing"

	"github.com/mrjvadi/platform-sdk-go/tg"
)

func TestACustomEmojiIsOneLeafThatSurvivesSaving(t *testing.T) {
	src := `سلام <b><tg-emoji emoji-id="5368324170671202286">👍</tg-emoji></b>`
	nodes, err := Parse(src)
	if err != nil {
		t.Fatal(err)
	}
	if Source(nodes) != src || HTML(nodes) != src || plain(nodes) != "سلام 👍" {
		t.Fatal(Source(nodes), HTML(nodes), plain(nodes))
	}
}

func TestOnlyAProperCustomEmojiTagIsMarkup(t *testing.T) {
	for _, src := range []string{`<tg-emoji emoji-id="x">👍</tg-emoji>`, `<tg-emoji emoji-id="1">ab</tg-emoji>`,
		`<tg-emoji emoji-id="1">👍👍</tg-emoji>`, `<tg-emoji emoji-id="1">👍`, `<tg-emoji emoji-id="1" x="y">👍</tg-emoji>`} {
		nodes, err := Parse(src)
		if err != nil {
			t.Fatal(src, err)
		}
		if strings.Contains(HTML(nodes), "<tg-emoji") {
			t.Fatalf("%s became markup", src)
		}
	}
	if _, err := Parse(`<code><tg-emoji emoji-id="1">👍</tg-emoji></code>`); err == nil {
		t.Fatal("an emoji inside code was accepted")
	}
}

func TestAnOwnersIconGoesOnTheButtonAndOwnButtons(t *testing.T) {
	ctx := context.Background()
	b := newBook(t, NewMemStore(newClock().now), Options{})
	screen, key := firstButton(b)
	snap, err := b.store.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, problems := b.page.apply(snap.Overrides, map[string]Override{iconPrefix + key: {Value: ptr("abc")}}); len(problems) == 0 {
		t.Fatal("a broken icon id was accepted")
	}
	changes, problems := b.page.apply(snap.Overrides, map[string]Override{iconPrefix + key: {Value: ptr("77")}})
	if len(problems) > 0 {
		t.Fatal(problems)
	}
	if _, err := b.store.Save(ctx, 1, snap.Version, changes); err != nil {
		t.Fatal(err)
	}
	b.Forget()
	kb := b.Inline(ctx, screen, func(Button) tg.InlineKeyboardButton { return tg.InlineKeyboardButton{CallbackData: "x"} })
	found := false
	for _, row := range kb.InlineKeyboard {
		for _, k := range row {
			found = found || k.IconCustomEmojiID == "77"
		}
	}
	if !found {
		t.Fatalf("no icon on %+v", kb)
	}
	built := b.Markup(ctx, NewKeyboard(screen).Row(Slot{Key: key, Button: tg.InlineKeyboardButton{Text: "a", CallbackData: "x"}}))
	if built.InlineKeyboard[0][0].IconCustomEmojiID != "77" {
		t.Fatalf("no icon on a hand built keyboard: %+v", built)
	}
}

func firstButton(b *Book) (screen, key string) {
	for _, s := range b.home.reg.Screens {
		for _, row := range s.Rows {
			for _, btn := range row {
				if !btn.Data && !s.Reply && !s.NoKeys {
					return s.ID, btn.Key
				}
			}
		}
	}
	return "", ""
}
