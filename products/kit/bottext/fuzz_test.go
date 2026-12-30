package bottext

import (
	"context"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func seeds() []string {
	return []string{
		"", "سلام <b>{first_name}</b>", `<a href="https://t.me/x?a=1&amp;b=2">{amount}</a> {card}`, "<b><i>x</b></i>",
		`<pre><code class="language-go">a < b && c</code></pre>`, "{{currency.btc}} {{a}} {a}}", "&#123;a} &amp;lt; &#x202E;",
		"<blockquote><tg-spoiler>x</tg-spoiler></blockquote>", `<span class="tg-spoiler">y</span>`, "{<b></b>x}", "<<b>>",
		"a\r\n\u200c\u200d😀", `<a href='https://x.io/"'>q</a>`, "<code>{first_name}</code>", "\xff\xfe<b>",
	}
}

// Whatever an owner types: no panic, a tree within its limits, output Telegram
// accepts, and a canonical form that reads back as the same tree.
func FuzzParse(f *testing.F) {
	for _, s := range seeds() {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, src string) {
		nodes, err := Parse(src)
		if err != nil {
			return
		}
		filled := fill(nodes, map[string]Var{}, nil, nil, false)
		telegramHTML(t, HTML(filled))
		canonical := Source(nodes)
		if len(canonical) > MaxSource {
			return
		}
		again, err := Parse(canonical)
		if err != nil || !reflect.DeepEqual(nodes, again) {
			t.Fatalf("%q -> %q: %v\n%#v\n%#v", src, canonical, err, nodes, again)
		}
	})
}

// Whatever a user is called: the message stays valid, has exactly the entities
// the owner wrote, and keeps within the limit.
func FuzzRender(f *testing.F) {
	for i, s := range seeds() {
		f.Add(s, seeds()[(i+1)%len(seeds())], "</code><a href=\"https://evil.io\">@x /y z.com")
	}
	b, err := New(shop(), NewMemStore(time.Now), Options{})
	if err != nil {
		f.Fatal(err)
	}
	f.Fuzz(func(t *testing.T, owner, name, card string) {
		ctx := context.Background()
		text := b.texts["pay"]
		src := owner + " {first_name} {amount} {card} <code>{first_name}</code>"
		benign, reason := b.build(ctx, text, src, Values{"first_name": "a", "amount": "1", "card": "2"})
		if reason != "" {
			return
		}
		values := Values{"first_name": name, "amount": card, "card": card}
		got, reason := b.build(ctx, text, src, values)
		if reason != "" {
			got = b.fallback(ctx, text, values)
			benign = b.fallback(ctx, text, Values{"first_name": "a", "amount": "1", "card": "2"})
		}
		if a, b := telegramHTML(t, got), telegramHTML(t, benign); !slices.Equal(a, b) {
			t.Fatalf("a value changed the entities: %q vs %q", got, benign)
		}
		if n := units(visible(got)); n > MaxMessage || !utf8.ValidString(got) {
			t.Fatalf("length %d: %q", n, got)
		}
		value := prepare(Var{Kind: KindText}, name, false)
		if units(value) > MaxValue || autolinkRE.MatchString(value) || strings.ContainsAny(value, "\n\x00\u202e") {
			t.Fatalf("%q -> %q", name, value)
		}
	})
}
