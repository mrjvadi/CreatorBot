package shape

import (
	"strings"
	"testing"
	"unicode/utf8"
)

const sample = "**دلار 100,000 تومان** است.\n\n:::more\nجزئیات:\n- یک\n- دو\n:::\n:::keep {\"minutes\":120,\"kind\":\"news\",\"topic\":\"t\",\"keywords\":[\"a\",\"b}\"],\"next\":[\"q?\"]}"

func TestTheMarksAreReadAndTakenOut(t *testing.T) {
	a := Split(sample)
	if a.Text != "**دلار 100,000 تومان** است." || !strings.HasPrefix(a.More, "جزئیات:") || a.Keep == nil || a.Keep.Minutes != 120 ||
		len(a.Keep.Keywords) != 2 {
		t.Fatalf("%+v %+v", a, a.Keep)
	}
}

func TestNoMarkIsEverShown(t *testing.T) {
	broken := []string{sample, "x\n:::keep", "x :::keep {\"minutes\":", "x\n:::keep nothing\ny", "x\n:::\n", "x\n:::more", "x\n:::what\ny",
		"x\n:::keep {bad}\ny", "x:::more y :::keep {}"}
	// Every beginning of an answer, as a stream would give it.
	for i := range []rune(sample) {
		broken = append(broken, string([]rune(sample)[:i]))
	}
	for _, in := range broken {
		a := Split(in).Limit()
		for _, part := range []string{a.Text, a.More} {
			if strings.Contains(part, ":::") || strings.Contains(part, "keywords") {
				t.Errorf("%q -> %q", in, part)
			}
		}
	}
}

func TestALongAnswerIsCutAtAParagraph(t *testing.T) {
	para := strings.Repeat("کلمه‌ای ", 30) + "."
	a := Split(para + "\n\n" + para + "\n\n" + para).Limit()
	if utf8.RuneCountInString(a.Text) > Max || a.More == "" || !strings.HasSuffix(a.Text, ".") {
		t.Fatalf("%d %q", utf8.RuneCountInString(a.Text), a.More)
	}
	one := strings.Repeat("یک جملهٔ **پررنگ. با نقطه** است. ", 30)
	a = Split(one).Limit()
	if strings.Count(a.Text, "**")%2 != 0 || strings.Count(a.More, "**")%2 != 0 || utf8.RuneCountInString(a.Text) > Max {
		t.Fatalf("%q | %q", a.Text, a.More)
	}
	list := "فهرست:\n\n" + strings.Repeat("- "+strings.Repeat("a", 60)+"\n", 20)
	if a = Split(list).Limit(); a.More != "" {
		t.Error("a list was cut")
	}
}
