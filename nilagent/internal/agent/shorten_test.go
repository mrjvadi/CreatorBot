package agent

import (
	"strings"
	"testing"
	"unicode/utf8"

	aiv1 "github.com/mrjvadi/platform-contracts/ai/v1"
)

func TestEarlierResultsAreCutButStayClosed(t *testing.T) {
	m := []aiv1.Message{{Role: "tool", Content: "<<<DATA n from x>>>\n" + strings.Repeat("ا", 5000) + "\n<<<END n>>>\nmore follows"},
		{Role: "tool", Content: "short"}, {Role: "user", Content: strings.Repeat("a", 5000)}}
	shorten(m)
	if got := m[0].Content; utf8.RuneCountInString(got) > maxOld+40 || !strings.HasSuffix(got, "<<<END n>>>") {
		t.Errorf("cut to %d runes: %q", utf8.RuneCountInString(got), got[len(got)-30:])
	}
	if m[1].Content != "short" || len(m[2].Content) != 5000 {
		t.Error("something else was cut")
	}
}
