package emoji

import (
	"regexp"
	"strings"
	"testing"
)

// uploaded is the real pack with a made-up id "id-<key>" for every entry.
func uploaded(t *testing.T) Pack {
	t.Helper()
	p, err := Parse(builtin)
	if err != nil {
		t.Fatal(err)
	}
	for i := range p.Entries {
		p.Entries[i].ID = "id-" + p.Entries[i].Key
	}
	return p
}

func tgEmoji(key, plain string) string {
	return `<tg-emoji emoji-id="id-` + key + `">` + plain + `</tg-emoji>`
}

func TestBuiltinPack(t *testing.T) {
	p, err := Parse(builtin)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Entries) != 71 || len(p.Entries) > 200 {
		t.Fatalf("entries: %d", len(p.Entries))
	}
	for _, dot := range []string{"🟢", "🟡", "🟠", "🔴", "⚪", "◀", "👇", "🙂", "✖"} {
		for _, e := range p.Entries {
			if strings.Contains(strings.Join(append(e.Replaces, e.LabelOnly...), ""), dot) {
				t.Errorf("%s replaces %s", e.Key, dot)
			}
		}
	}
	if got := p.Item("approved"); got.HTML() != "✅" && got.ID == "" {
		t.Errorf("HTML without id: %q", got.HTML())
	}
	if got := (Item{Plain: "✅", ID: "7"}).HTML(); got != `<tg-emoji emoji-id="7">✅</tg-emoji>` {
		t.Errorf("HTML: %q", got)
	}
}

func TestRewriteHTML(t *testing.T) {
	marks := uploaded(t).marks()
	cases := map[string]string{
		"✅ ثبت شد":    tgEmoji("approved", "✅") + " ثبت شد",
		"⚠️ خطا":      tgEmoji("warning", "⚠️") + " خطا",
		"<b>💰 12</b>": "<b>" + tgEmoji("income", "💰") + " 12</b>",
		"a ✅️":        "a " + tgEmoji("approved", "✅️"),
		"<blockquote expandable>🔒</blockquote>":           "<blockquote expandable>" + tgEmoji("lock", "🔒") + "</blockquote>",
		"<code>✅</code> ⏳":                                "<code>✅</code> " + tgEmoji("pending", "⏳"),
		`<a href="https://e.x/?q=✅>">✅</a>🔒`:              `<a href="https://e.x/?q=✅>">✅</a>` + tgEmoji("lock", "🔒"),
		"<pre><code class=\"language-go\">✅</code></pre>": "",
		`<tg-emoji emoji-id="1">✅</tg-emoji>`:             "",
		"⚠ بدون انتخابگر":                                 "", // text presentation
		"✅︎":                                              "", // asked to look like text
		"✓ ✎ 🎯":                                           "",
		"🟢🟡🟠🔴⚪️ ◀️ 👨‍💻":                                   "",
		"👤‍👤 👍🏽":                                          "",
		"<b broken":                                       "",
		"متن ساده":                                        "",
	}
	for in, want := range cases {
		got, _ := rewriteHTML(marks, in)
		if got != want {
			t.Errorf("%q:\n got %q\nwant %q", in, got, want)
		}
	}
}

// TestVisibleTextUnchanged: what a reader counts (the text without tags) is the
// same, so Telegram's length limits still hold.
func TestVisibleTextUnchanged(t *testing.T) {
	in := strings.Repeat("✅ <b>⚠️ متن</b> 💰\n", 40)
	got, used := rewriteHTML(uploaded(t).marks(), in)
	strip := regexp.MustCompile(`<[^>]*>`)
	if strip.ReplaceAllString(got, "") != strip.ReplaceAllString(in, "") {
		t.Fatal("visible text changed")
	}
	if n := strings.Count(got, "<tg-emoji"); n != maxPerMessage || len(used) == 0 {
		t.Fatalf("wrapped %d", n)
	}
}

func TestButtons(t *testing.T) {
	marks := uploaded(t).marks()
	cases := []struct {
		label, key, rest string
		backArrow        bool
	}{
		{label: "✅ عضو شدم", key: "approved", rest: "عضو شدم"},
		{label: "✓ فعال", key: "approved", rest: "فعال"},
		{label: "⚙ تنظیمات", key: "settings", rest: "تنظیمات"},
		{label: "\u200f🏠 خانه", key: "home", rest: "خانه"},
		{label: "▶️ ادامه", key: "play", rest: "ادامه"},
		{label: "▶️ بعدی"}, {label: "▶️ Next"}, {label: "▶️ ادامه", backArrow: true},
		{label: "▶️"}, {label: "✅"}, {label: "◀️ قبلی"}, {label: "🟢 روشن"}, {label: "بعد ✅"},
	}
	for _, c := range cases {
		id, rest, ok := iconFor(marks, c.label, c.backArrow)
		if ok != (c.key != "") || ok && (id != "id-"+c.key || rest != c.rest) {
			t.Errorf("%q: %q %q %v", c.label, id, rest, ok)
		}
	}
}
