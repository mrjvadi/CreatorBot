package main

import (
	"strings"
	"testing"
)

func TestBodyDrawsQuotesAndSpoilersAsThePhoneDoes(t *testing.T) {
	got := string(body("a\n\n<blockquote expandable>x</blockquote>\n\n<tg-emoji emoji-id=\"1\">✅</tg-emoji> <tg-spoiler>s</tg-spoiler>"))
	want := "a\n" + `<blockquote class="folded"><div class="clamp">x</div><span class="arrow">⌄</span></blockquote>` +
		"\n✅ <s-poiler>s</s-poiler>"
	if got != want {
		t.Fatalf("got  %q\nwant %q", got, want)
	}
}

func TestAScreenWithoutARichFormSaysSo(t *testing.T) {
	p := phoneOf(Screen{HTML: "x"}, "rich")
	if p.Rich || p.Note == "" || p.Body != "x" {
		t.Fatalf("%+v", p)
	}
}

func TestThePageEscapesNamesAndButtons(t *testing.T) {
	page, err := render("<b>", []Screen{{Name: "<i>", Rows: [][]Button{{{Text: "<u>", Style: "primary"}}}}}, "plain", "dark")
	if err != nil {
		t.Fatal(err)
	}
	for _, raw := range []string{"<i></h2>", "<span><u>", `<b dir="auto"><b>`} {
		if strings.Contains(string(page), raw) {
			t.Errorf("unescaped %q", raw)
		}
	}
}

func TestAnUnknownChoiceIsRefused(t *testing.T) {
	if _, err := choose("sepia", "light", "dark"); err == nil {
		t.Fatal("no error")
	}
}
