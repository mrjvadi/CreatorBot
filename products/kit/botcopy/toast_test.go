package botcopy

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestToast(t *testing.T) {
	if got := Toast("<b>خاموش</b> &amp; بسته"); got != "خاموش & بسته" {
		t.Fatalf("Toast = %q", got)
	}
	if n := utf8.RuneCountInString(Toast(strings.Repeat("ا", 500))); n != 200 {
		t.Fatalf("long toast has %d runes", n)
	}
}
