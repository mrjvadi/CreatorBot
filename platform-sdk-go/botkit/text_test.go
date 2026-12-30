package botkit

import (
	"strings"
	"testing"
	"unicode/utf16"

	"github.com/mrjvadi/platform-sdk-go/tg"
)

func TestEsc(t *testing.T) {
	if got := Esc(`<b>"A&B"</b>`); got != `&lt;b&gt;"A&amp;B"&lt;/b&gt;` {
		t.Errorf("got %q", got)
	}
}

func u16(s string) int { return len(utf16.Encode([]rune(s))) }

func TestSplitEdgeCases(t *testing.T) {
	if Split("", 10) != nil || Split(" \n ", 10) != nil {
		t.Error("empty / blank must give nil")
	}
	if got := Split("short", 4096); len(got) != 1 || got[0] != "short" {
		t.Errorf("short: %q", got)
	}
	exact := strings.Repeat("a", 4096)
	if got := Split(exact, 0); len(got) != 1 {
		t.Errorf("exactly the limit must be one piece, got %d", len(got))
	}
	if got := Split(exact+"b", 0); len(got) != 2 || u16(got[0]) > 4096 {
		t.Errorf("limit+1 must be two pieces, got %d", len(got))
	}
	// no whitespace at all: hard cut, nothing lost
	long := strings.Repeat("x", 10000)
	got := Split(long, 0)
	if strings.Join(got, "") != long {
		t.Error("hard cut lost characters")
	}
	for _, p := range got {
		if u16(p) > 4096 {
			t.Errorf("piece of %d", u16(p))
		}
	}
}

func TestSplitPrefersParagraphsAndNeverLosesText(t *testing.T) {
	para := strings.Repeat("word ", 30) // 150
	text := strings.TrimSpace(strings.Repeat(para+"\n\n", 10))
	got := Split(text, 400)
	for _, p := range got {
		if u16(p) > 400 {
			t.Errorf("over limit: %d", u16(p))
		}
	}
	norm := func(s string) string { return strings.Join(strings.Fields(s), " ") }
	if norm(strings.Join(got, " ")) != norm(text) {
		t.Error("text changed by splitting")
	}
	if !strings.HasSuffix(got[0], "word") && !strings.HasSuffix(strings.TrimSpace(got[0]), "word") {
		t.Errorf("first piece should end on a boundary: %q", got[0][len(got[0])-10:])
	}
}

func TestSplitCountsUTF16(t *testing.T) {
	emoji := strings.Repeat("😀", 3000) // 6000 units, 3000 runes
	got := Split(emoji, 0)
	for _, p := range got {
		if u16(p) > 4096 {
			t.Errorf("piece of %d units", u16(p))
		}
	}
	if strings.Join(got, "") != emoji {
		t.Error("emoji split corrupted")
	}
}

func TestSplitKeepsTagsBalancedAndEntitiesWhole(t *testing.T) {
	text := "<b>" + strings.Repeat("a &amp; b ", 40) + "</b> tail"
	got := Split(text, 100)
	if len(got) < 3 {
		t.Fatalf("expected several pieces, got %d", len(got))
	}
	for _, p := range got {
		if strings.Count(p, "<b>") != strings.Count(p, "</b>") {
			t.Errorf("unbalanced piece %q", p)
		}
		if strings.Count(p, "&") != strings.Count(p, ";") {
			t.Errorf("entity cut in %q", p)
		}
		if r := u16(strings.ReplaceAll(stripTags(p), "&amp;", "&")); r > 100 {
			t.Errorf("piece renders to %d units", r)
		}
	}
	// a link tag with attributes is reopened with them intact
	link := `<a href="https://t.me/x">` + strings.Repeat("link ", 60) + `</a>`
	for _, p := range Split(link, 120) {
		if !strings.Contains(p, `<a href="https://t.me/x">`) || !strings.HasSuffix(p, "</a>") {
			t.Errorf("link piece %q", p)
		}
	}
}

func TestDeepLinks(t *testing.T) {
	good, err := DeepLink("@WalletBot", "topup_TON-10")
	if err != nil || good != "https://t.me/WalletBot?start=topup_TON-10" {
		t.Errorf("%q %v", good, err)
	}
	if l, err := DeepLink("walletbot", ""); err != nil || l != "https://t.me/walletbot" {
		t.Errorf("plain link %q %v", l, err)
	}
	for _, p := range []string{"has space", "a/b", "a=b", "é", "a&b", strings.Repeat("a", 65)} {
		if _, err := DeepLink("walletbot", p); err != ErrBadPayload {
			t.Errorf("payload %q must be refused, got %v", p, err)
		}
	}
	if _, err := DeepLink("walletbot", strings.Repeat("a", 64)); err != nil {
		t.Errorf("64 chars is allowed: %v", err)
	}
	for _, b := range []string{"", "ab", "a b c d e", "bad-name", strings.Repeat("a", 33)} {
		if _, err := DeepLink(b, "x"); err != ErrBadUsername {
			t.Errorf("bot %q must be refused, got %v", b, err)
		}
	}
	if p, ok := StartPayload("/start topup_1"); !ok || p != "topup_1" {
		t.Errorf("parse %q %v", p, ok)
	}
	if p, ok := StartPayload("/start@walletbot topup_1"); !ok || p != "topup_1" {
		t.Errorf("parse with bot %q %v", p, ok)
	}
	for _, bad := range []string{"/start", "/start a b", "/start <script>", "/help x", "start x"} {
		if _, ok := StartPayload(bad); ok {
			t.Errorf("%q must not parse", bad)
		}
	}
}

func TestKeyboards(t *testing.T) {
	if NewKb().Markup() != nil {
		t.Error("empty keyboard must be nil")
	}
	kb := NewKb().Row(Btn("a", "x:1"), Btn("b", "x:2")).Row(URLBtn("w", "https://t.me/walletbot")).Markup()
	if len(kb.InlineKeyboard) != 2 || len(kb.InlineKeyboard[0]) != 2 {
		t.Errorf("%+v", kb)
	}
	rk := NewReplyKb().Row(PickUserBtn("choose", 5), TextBtn("cancel")).Markup()
	b := rk.Keyboard[0][0]
	if b.RequestUsers == nil || b.RequestUsers.RequestID != 5 || b.RequestUsers.MaxQuantity != 1 || *b.RequestUsers.UserIsBot {
		t.Errorf("%+v", b)
	}
	m := &tg.Message{UsersShared: &tg.UsersShared{RequestID: 5, Users: []tg.SharedUser{{UserID: 42}}}}
	if u, ok := SharedUser(m, 5); !ok || u.UserID != 42 {
		t.Error("shared user not read")
	}
	if _, ok := SharedUser(m, 6); ok {
		t.Error("wrong request id accepted")
	}
	if _, ok := SharedUser(&tg.Message{}, 5); ok {
		t.Error("no users_shared accepted")
	}
}
