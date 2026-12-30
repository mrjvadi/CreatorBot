package htmlcheck_test

import (
	"testing"

	"github.com/mrjvadi/products/kit/htmlcheck"
)

func TestValidateHTML(t *testing.T) {
	for _, good := range []string{"", "plain", "<b>a</b> &amp; &#39; &#x27;", `<a href="https://t.me/x">x</a>`,
		`<span class="tg-spoiler">x</span>`, "<blockquote><i>x</i></blockquote>"} {
		if problem := htmlcheck.ValidateHTML(good); problem != "" {
			t.Errorf("%q refused: %s", good, problem)
		}
	}
	for _, bad := range []string{"<b>", "</b>", "<b><i>x</b></i>", "a > b", "a & b", "<div>x</div>", "<b class=x>x</b>",
		"<a>x</a>", "<span>x</span>", "<", "<1>"} {
		if htmlcheck.ValidateHTML(bad) == "" {
			t.Errorf("%q accepted", bad)
		}
	}
}
