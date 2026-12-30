package bottext

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/mrjvadi/platform-sdk-go/tg"
)

// A forged callback from a changed button.
func TestAnOwnerChangesALabelButNeverTheAction(t *testing.T) {
	s := NewMemStore(time.Now)
	b := newBook(t, s, Options{})
	override(t, s, "btn.paid", "callback:admin")
	kb := b.Inline(context.Background(), "pay", func(btn Button) tg.InlineKeyboardButton {
		return tg.InlineKeyboardButton{Text: "ignored", CallbackData: "act:" + btn.Key}
	})
	got := kb.InlineKeyboard[1][0]
	if got.Text != "callback:admin" || got.CallbackData != "act:btn.paid" {
		t.Fatalf("%+v", got)
	}
}

func TestAButtonTheFlowNeedsCannotBeHidden(t *testing.T) {
	b := newBook(t, NewMemStore(time.Now), Options{})
	for _, key := range []string{"btn.paid", "btn.back", "welcome"} {
		_, problems := b.apply(nil, map[string]Override{key: {Hidden: true}})
		if len(problems) != 1 || problems[0].Code != CodeFixed {
			t.Fatalf("%s: %v", key, problems)
		}
	}
	if _, problems := b.apply(nil, map[string]Override{"btn.help": {Hidden: true}}); len(problems) != 0 {
		t.Fatal(problems)
	}
}

func TestLabelsAreOneShortLineAndDistinctInAKeyboard(t *testing.T) {
	b := newBook(t, NewMemStore(time.Now), Options{})
	for _, bad := range []string{"", "  ", "/start", "a\nb", strings.Repeat("x", MaxLabel+1), "\u200b"} {
		_, problems := b.apply(nil, map[string]Override{"btn.help": {Value: ptr(bad)}})
		if len(problems) != 1 || problems[0].Code != CodeLabel {
			t.Errorf("%q: %v", bad, problems)
		}
	}
	_, problems := b.apply(nil, map[string]Override{"btn.help": {Value: ptr("خرید")}})
	if len(problems) != 1 || problems[0].Code != CodeDuplicate || problems[0].Key != "btn.help" {
		t.Fatal(problems)
	}
}

// A payment text without the amount or the card.
func TestARequiredValueCannotBeRemoved(t *testing.T) {
	b := newBook(t, NewMemStore(time.Now), Options{})
	for _, src := range []string{"پرداخت کنید", "{amount} بریزید", "{card}", "{{amount}} {card}", "&#123;amount} {card}"} {
		_, problems := b.apply(nil, map[string]Override{"pay": {Value: ptr(src)}})
		if len(problems) != 1 || problems[0].Code != CodeMissingVar {
			t.Errorf("%q: %v", src, problems)
		}
	}
}

func TestTheLimitCountsTheLongestValuesInUTF16(t *testing.T) {
	b := newBook(t, NewMemStore(time.Now), Options{})
	// 😀 is two units: 500 of them and one value of 64 pass a caption, 481 more do not.
	ok := strings.Repeat("😀", 480) + "{first_name}"
	_, problems := b.apply(nil, map[string]Override{"photo": {Value: &ok}})
	if len(problems) != 0 {
		t.Fatal(problems)
	}
	long := "😀" + ok
	_, problems = b.apply(nil, map[string]Override{"photo": {Value: &long}})
	if len(problems) != 1 || problems[0].Code != CodeTooLong {
		t.Fatal(problems)
	}
}

func TestSavingTheDefaultStoresNothing(t *testing.T) {
	b := newBook(t, NewMemStore(time.Now), Options{})
	out, problems := b.apply(nil, map[string]Override{
		"welcome": {Value: ptr("  سلام <strong>{first_name}</strong>!  ")}, "btn.help": {Value: ptr("راهنما")}})
	if len(problems) != 0 || !out["welcome"].zero() || !out["btn.help"].zero() {
		t.Fatalf("%v %v", out, problems)
	}
}

func TestADeclarationWithAMistakeIsRefused(t *testing.T) {
	if err := shop().Check(); err != nil {
		t.Fatal(err)
	}
	for name, breaks := range map[string]func(*Registry){
		"no sample":             func(r *Registry) { r.Globals[0].Sample = "" },
		"no label":              func(r *Registry) { r.Globals[0].Label = "" },
		"default does not fit":  func(r *Registry) { r.Texts[2].Default = strings.Repeat("x", 1025) },
		"default broken":        func(r *Registry) { r.Texts[0].Default = "<b>x" },
		"required not in text":  func(r *Registry) { r.Texts[1].Default = "{card}" },
		"required not declared": func(r *Registry) { r.Texts[0].Required = []string{"nope"} },
		"missing screen":        func(r *Registry) { r.Screens[0].Rows[0][0].To = "nowhere" },
		"missing start":         func(r *Registry) { r.Start = "nowhere" },
		"duplicate label":       func(r *Registry) { r.Screens[0].Rows[0][1].Default = "خرید" },
		"duplicate key":         func(r *Registry) { r.Texts = append(r.Texts, r.Texts[0]) },
		"command label":         func(r *Registry) { r.Screens[0].Rows[0][0].Default = "/buy" },
	} {
		r := shop()
		breaks(&r)
		if r.Check() == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}
