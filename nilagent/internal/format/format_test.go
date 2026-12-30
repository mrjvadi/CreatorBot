package format

import (
	"strings"
	"testing"

	"github.com/mrjvadi/products/kit/htmlcheck"
)

func TestMarkdownBecomesTelegramHTMLAndNothingElseSurvives(t *testing.T) {
	cases := map[string]string{
		"**bold** and *it* and ~~no~~":     "<b>bold</b> and <i>it</i> and <s>no</s>",
		"# Title":                          "<b>Title</b>",
		"- one\n- two":                     "• one\n• two",
		"`a<b>` x":                         "<code>a&lt;b&gt;</code> x",
		"```go\nif a<b {}\n```":            `<pre><code class="language-go">if a&lt;b {}</code></pre>`,
		"<a href=\"http://evil\">x</a>":    "&lt;a href=\"",
		"[bank](http://evil.example/?q=1)": `<a href="http://evil.example/?q=1">bank (evil.example)</a>`,
		"[x](javascript:alert(1))":         "x javascript:alert(1)",
		"a_b_c 2*3*4":                      "a_b_c 2*3*4",
		"| a | b |\n|---|---|":             "<pre>a | b</pre>",
		"قیمت ۱۲۳ و ٤٥":                    "قیمت 123 و 45",
		"see https://x.test/__a__/*b*":     "see https://x.test/__a__/*b*",
	}
	for in, want := range cases {
		got := HTML(in)
		if !strings.Contains(got, want) {
			t.Errorf("HTML(%q) = %q, want %q", in, got, want)
		}
		if p := htmlcheck.ValidateHTML(got); p != "" {
			t.Errorf("HTML(%q) is invalid: %s", in, p)
		}
	}
}

func TestDigitsInsideALinkStayAsTheyAre(t *testing.T) {
	if got := Latin("۱ https://fa.wikipedia.org/wiki/۱۴۰۰ ۲"); got != "1 https://fa.wikipedia.org/wiki/۱۴۰۰ 2" {
		t.Error(got)
	}
}

func FuzzHTMLIsAlwaysAcceptable(f *testing.F) {
	f.Add("**a `b** c` [d](http://e) __f *g__ h*")
	f.Fuzz(func(t *testing.T, s string) {
		if p := htmlcheck.ValidateHTML(HTML(s)); p != "" {
			t.Errorf("%q: %s", s, p)
		}
	})
}
