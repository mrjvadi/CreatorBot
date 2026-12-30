package copycheck

import (
	"slices"
	"strings"
	"testing"
)

func rules(f []Finding) []string {
	var out []string
	for _, x := range f {
		out = append(out, x.Rule)
	}
	slices.Sort(out)
	return slices.Compact(out)
}

func TestEveryTextRule(t *testing.T) {
	for src, want := range map[string]string{
		"<b>💰 کیف پول</b>\n\nموجودی: {balance}":    "",
		"🟢 فعال\nکد: <code>123456</code> · /start": "",
		"<b>کیف پول</b>\nx":                        RuleTitleEmoji,
		"<b>🌈 کیف پول</b>":                         RuleTitleEmoji,
		"تبریک 🔥🔥":                                 RuleEmoji,
		"سلام 🌱":                                   RuleEmoji,
		"آیا مطمئن هستید؟":                         RulePhrase,
		"ورودی نامعتبر است":                        RulePhrase,
		"كيف پول":                                  RuleLetters,
		"ربات می شود":                              RuleHalfSpace,
		"نمی دانم":                                 RuleHalfSpace,
		"3 روز و ۵ ساعت":                           RulePersianDigits,
		strings.Repeat("a", 4097):                  RuleLength,
	} {
		if got := strings.Join(rules(Text("fa", "k", src)), ","); got != want {
			t.Errorf("%.40q: %q, want %q", src, got, want)
		}
	}
	if got := Text("en", "k", "Wait 5 minutes."); len(got) != 0 {
		t.Error(got)
	}
	if got := Text("en", "k", "Wait ۵ minutes."); len(got) != 1 {
		t.Error(got)
	}
}

func TestEveryKeyboardRule(t *testing.T) {
	back := Button{Key: "back", Label: "↩️ بازگشت", Back: true}
	for name, c := range map[string]struct {
		s    Screen
		want string
	}{
		"good":        {Screen{Rows: [][]Button{{{Key: "a", Label: "💳 شارژ", Style: "primary"}}, {back}}}, ""},
		"two colours": {Screen{Rows: [][]Button{{{Key: "a", Label: "خرید", Style: "primary"}, {Key: "b", Label: "پرداخت", Style: "success"}}, {back}}}, RuleColors},
		"red":         {Screen{Rows: [][]Button{{{Key: "a", Label: "حذف پوشه", Style: "danger"}}, {back}}}, RuleDanger},
		"red confirm": {Screen{Confirm: true, Rows: [][]Button{{{Key: "a", Label: "حذف پوشه", Style: "danger"}}, {back}}}, ""},
		"bare":        {Screen{Rows: [][]Button{{{Key: "a", Label: "✅ تأیید"}}, {back}}}, RuleBareLabel},
		"long pair":   {Screen{Rows: [][]Button{{{Key: "a", Label: "یک برچسب خیلی خیلی بلند"}, {Key: "b", Label: "x"}}, {back}}}, RuleLength},
		"stuck":       {Screen{Rows: [][]Button{{{Key: "a", Label: "خرید"}}}}, RuleNoWayBack},
		"main menu":   {Screen{Start: true, Rows: [][]Button{{{Key: "a", Label: "خرید"}}}}, ""},
	} {
		if got := strings.Join(rules(Keyboard("fa", c.s)), ","); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}

func TestAnExceptionNeedsAReasonAndMustBeUsed(t *testing.T) {
	found := Text("fa", "k", "سلام 🌱")
	if got := Except(found, ParseExceptions("# why\nfa k emoji the brand's own leaf")); len(got) != 0 {
		t.Fatal(got)
	}
	got := Except(found, ParseExceptions("fa k emoji\nfa other emoji reason"))
	if len(got) != 3 {
		t.Fatal(got)
	}
}

func TestEnglishWordingAndBareLabels(t *testing.T) {
	for _, src := range []string{"Are you sure you want to delete it?", "Invalid amount", "Dear user, hello"} {
		if got := strings.Join(rules(Text("en", "k", src)), ","); got != RulePhrase {
			t.Errorf("%q: %q", src, got)
		}
	}
	back := Button{Key: "back", Label: "↩️ Back", Back: true}
	for label, want := range map[string]string{"✅ Confirm": RuleBareLabel, "Continue": RuleBareLabel, "Delete folder": "", "Cancel": ""} {
		s := Screen{Confirm: true, Rows: [][]Button{{{Key: "a", Label: label}}, {back}}}
		if got := strings.Join(rules(Keyboard("en", s)), ","); got != want {
			t.Errorf("%q: %q, want %q", label, got, want)
		}
	}
}
