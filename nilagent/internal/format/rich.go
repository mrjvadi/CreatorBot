package format

import (
	"strconv"
	"strings"
	"unicode/utf8"
)

// Rich is the form of sendRichMessage; false when it would be over its limits.
func (p Page) Rich() (string, bool) {
	var out strings.Builder
	count := 0
	for _, b := range p.Blocks {
		count += rich(&out, b)
	}
	html := out.String()
	return html, html != "" && utf8.RuneCountInString(html) <= maxRich && count <= maxRichBlocks
}

// rich writes one block and returns how many blocks Telegram will count.
func rich(out *strings.Builder, b Block) int {
	switch b.kind {
	case paragraph:
		for _, l := range b.lines {
			out.WriteString("<p>" + inline(strings.TrimSpace(l), true) + "</p>")
		}
		return len(b.lines)
	case heading:
		h := "h" + strconv.Itoa(b.level)
		out.WriteString("<" + h + ">" + Escape(b.title) + "</" + h + ">")
	case list:
		richList(out, b.items)
		return len(b.items) + 1
	case code:
		out.WriteString(pre(b))
	case table:
		richTable(out, b.rows)
		return len(b.rows) + 1
	case quote:
		out.WriteString("<blockquote>" + joined(b.lines, "<br>", true) + "</blockquote>")
	case rule:
		out.WriteString("<hr/>")
	case fold:
		out.WriteString("<details><summary>" + Escape(b.title) + "</summary>")
		n := 1
		for _, c := range b.children {
			n += rich(out, c)
		}
		out.WriteString("</details>")
		return n
	}
	return 1
}

func joined(lines []string, sep string, rich bool) string {
	out := make([]string, len(lines))
	for i, l := range lines {
		out[i] = inline(l, rich)
	}
	return strings.Join(out, sep)
}

func pre(b Block) string {
	body := Escape(strings.Join(b.lines, "\n"))
	if b.lang == "" {
		return "<pre>" + body + "</pre>"
	}
	return `<pre><code class="language-` + b.lang + `">` + body + "</code></pre>"
}

// richList writes a list, nested items inside the item before them.
func richList(out *strings.Builder, items []item) {
	tag := func(it item) string {
		if it.ordered {
			return "ol"
		}
		return "ul"
	}
	outer := tag(items[0])
	out.WriteString("<" + outer)
	if items[0].ordered && items[0].number > 1 {
		out.WriteString(` start="` + strconv.Itoa(items[0].number) + `"`)
	}
	out.WriteString(">")
	for i := 0; i < len(items); {
		out.WriteString("<li>" + inline(items[i].text, true))
		j := i + 1
		for ; j < len(items) && items[j].nested; j++ {
		}
		if j > i+1 {
			inner := tag(items[i+1])
			out.WriteString("<" + inner + ">")
			for _, n := range items[i+1 : j] {
				out.WriteString("<li>" + inline(n.text, true) + "</li>")
			}
			out.WriteString("</" + inner + ">")
		}
		out.WriteString("</li>")
		i = j
	}
	out.WriteString("</" + outer + ">")
}

func richTable(out *strings.Builder, rows [][]string) {
	out.WriteString("<table bordered striped>")
	for i, row := range rows {
		cell := "td"
		if i == 0 {
			cell = "th"
		}
		out.WriteString("<tr>")
		for _, c := range row {
			out.WriteString("<" + cell + ">" + inline(c, true) + "</" + cell + ">")
		}
		out.WriteString("</tr>")
	}
	out.WriteString("</table>")
}
