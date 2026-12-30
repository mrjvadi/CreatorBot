package tools

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestAnExcerptKeepsWhatIsLookedFor(t *testing.T) {
	filler := strings.Repeat("something else entirely is said here. ", 3)
	page := "Title\n" + strings.Repeat(filler+"\n", 40) + "The metro line opens in 2027.\n" + strings.Repeat(filler+"\n", 40)
	got := excerpt(page, "when does the metro line open", 600)
	if !strings.Contains(got, "2027") || utf8.RuneCountInString(got) > 600+20 || !strings.HasPrefix(got, "Title") {
		t.Error(utf8.RuneCountInString(got), got)
	}
	if excerpt("short", "x", 600) != "short" {
		t.Error("a short page was cut")
	}
}
