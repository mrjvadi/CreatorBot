package format

import (
	"flag"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/mrjvadi/products/kit/htmlcheck"
)

var update = flag.Bool("update", false, "write the golden file")

var answers = []struct{ name, md string }{
	{"short fact", "پایتخت ژاپن **توکیو** است."},
	{"price", "دلار الان **۹۹,۰۰۰ تومان** است.\nبه‌روزرسانی: 12:30"},
	{"steps", "## نصب\n1. فایل را دانلود کن\n2. `make install` را بزن\n3. دوباره وارد شو\n   - یک بار کافیست"},
	{"table", "**A** is cheaper.\n\n| Plan | Price | Limit |\n|---|---:|:--|\n| A | 5 | 10 |\n| B | 9 | **50** |"},
	{"code", "Run this:\n\n```bash\nif [ \"$a\" < 2 ]; then echo '<x>' & fi\n```"},
	{"folds", "نتیجه: **بله**.\n\n:::fold جزئیات\nپاراگراف اول.\n- یک\n- دو\n\n```go\nx := 1\n```\n:::\n\n> نقل"},
	{"unclosed fold", "Yes.\n:::fold Background\nIt began long ago.\n:::fold Inner\nmore"},
	{"hostile", "<script>alert(1)</script> <tg-button type=\"url\" url=\"tg://x\">b</tg-button> [x](tg://user?id=1) ![m](http://a.test/p.jpg) <img src=x> & \"q\""},
	{"link outside the run", "see [the page](https://a.test/p?q=1) and […]"},
	{"long", strings.Repeat("A long line of words for the splitter. ", 150) + "\n\n:::fold More\n" + strings.Repeat("- another item here\n", 30) + ":::"},
	{"persian with english names", "گوشی **Pixel 9** با Android 15 عرضه شد؛ قیمت ۸۰۰ دلار."},
	{"sources", "Answer."},
}

func pages() []Page {
	out := make([]Page, len(answers))
	for i, a := range answers {
		out[i] = Page{Blocks: Parse(a.md)}
	}
	return out
}

var (
	richTag = regexp.MustCompile(`<(/?)([a-z0-9-]+)((?:\s+[a-z]+(?:="[^"<>]*")?)*)\s*(/?)>`)
	allowed = []string{"p", "h3", "h4", "ul", "ol", "li", "pre", "code", "table", "tr", "th", "td", "blockquote", "br", "hr",
		"details", "summary", "a", "b", "i", "s"}
)

// richValid is empty when every tag is one of ours and each is closed in turn.
func richValid(html string) string {
	var open []string
	for _, m := range richTag.FindAllStringSubmatch(html, -1) {
		name := m[2]
		switch {
		case !slices.Contains(allowed, name):
			return "tag " + name
		case name == "br" || name == "hr":
		case m[1] == "":
			open = append(open, name)
		case len(open) == 0 || open[len(open)-1] != name:
			return "unbalanced " + name
		default:
			open = open[:len(open)-1]
		}
	}
	if len(open) > 0 || strings.ContainsAny(richTag.ReplaceAllString(html, ""), "<>") {
		return "left open or unescaped"
	}
	return ""
}

func TestEveryAnswerIsValidInBothFormsAndAsWritten(t *testing.T) {
	var all strings.Builder
	for i, p := range pages() {
		name := answers[i].name
		rich, ok := p.Rich()
		if problem := richValid(rich); problem != "" || !ok {
			t.Errorf("%s: rich %s: %s", name, problem, rich)
		}
		parts := p.Plain(4096)
		for _, part := range parts {
			if problem := htmlcheck.ValidateHTML(part); problem != "" || utf8.RuneCountInString(part) > 4096 {
				t.Errorf("%s: plain %s (%d)", name, problem, utf8.RuneCountInString(part))
			}
		}
		all.WriteString("== " + name + "\n-- rich\n" + rich + "\n-- plain\n" + strings.Join(parts, "\n-- next message\n") + "\n\n")
	}
	const file = "testdata/answers.golden"
	if *update {
		if err := os.WriteFile(file, []byte(all.String()), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(file)
	if err != nil || string(want) != all.String() {
		t.Error("the rendered answers changed; run with -update and read the difference", err)
	}
}

func TestACutBlockKeepsItsFrame(t *testing.T) {
	p := Page{Blocks: Parse("```go\n" + strings.Repeat("x := 1\n", 100) + "```\n:::fold F\n" + strings.Repeat("y<z & ", 200) + "\n:::")}
	parts := p.Plain(200)
	if len(parts) < 4 {
		t.Fatal(len(parts))
	}
	for _, part := range parts {
		if problem := htmlcheck.ValidateHTML(part); problem != "" || utf8.RuneCountInString(part) > 200 {
			t.Errorf("%s (%d): %.60q", problem, utf8.RuneCountInString(part), part)
		}
	}
}
