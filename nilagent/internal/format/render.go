package format

import (
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/mrjvadi/products/kit/htmlcheck"
)

// Page is an answer ready to be written: its blocks.
type Page struct {
	Blocks []Block
}

// NeedsRich reports what only a rich message lays out well; a short answer is a
// plain message.
func (p Page) NeedsRich() bool {
	return slices.ContainsFunc(p.Blocks, func(b Block) bool { return b.kind == table || b.kind == code || b.kind == heading || b.kind == fold })
}

// The limits of a rich message.
const (
	maxRich       = 32768
	maxRichBlocks = 500
)

// unit is a block in Telegram's plain HTML: lines, each well formed by itself,
// between a head and a foot that are repeated when it is cut.
type unit struct {
	head, foot string
	lines      []string
}

func (u unit) String() string { return u.head + strings.Join(u.lines, "\n") + u.foot }

// lines are a block without its own frame, as it may stand inside a fold, where
// Telegram allows no other block.
func flat(b Block) []string {
	switch b.kind {
	case paragraph, quote:
		return strings.Split(joined(b.lines, "\n", false), "\n")
	case heading:
		return []string{"<b>" + Escape(b.title) + "</b>"}
	case list:
		return plainList(b.items)
	case code:
		var out []string
		for _, l := range b.lines {
			if strings.TrimSpace(l) != "" {
				out = append(out, "<code>"+Escape(l)+"</code>")
			}
		}
		return out
	case table:
		var out []string
		for _, row := range b.rows {
			out = append(out, joined(row, " | ", false))
		}
		return out
	case rule:
		return []string{"———"}
	}
	return nil
}

func plainList(items []item) []string {
	out := make([]string, len(items))
	for i, it := range items {
		mark := "• "
		if it.ordered {
			mark = strconv.Itoa(it.number) + ". "
		}
		if it.nested {
			mark = "   " + mark
		}
		out[i] = mark + inline(it.text, false)
	}
	return out
}

func plain(b Block) []unit {
	switch b.kind {
	case code:
		u := unit{head: "<pre>", foot: "</pre>"}
		if b.lang != "" {
			u.head, u.foot = `<pre><code class="language-`+b.lang+`">`, "</code></pre>"
		}
		for _, l := range b.lines {
			u.lines = append(u.lines, Escape(l))
		}
		return []unit{u}
	case table:
		return []unit{{head: "<pre>", foot: "</pre>", lines: aligned(b.rows)}}
	case quote:
		return []unit{{head: "<blockquote>", foot: "</blockquote>", lines: flat(b)}}
	case fold:
		var lines []string
		for _, c := range b.children {
			lines = append(lines, flat(c)...)
		}
		return []unit{folded(b.title, lines)}
	}
	return []unit{{lines: flat(b)}}
}

func folded(title string, lines []string) unit {
	return unit{head: "<b>" + Escape(title) + "</b>\n<blockquote expandable>", foot: "</blockquote>", lines: lines}
}

// aligned writes a table as fixed-width text.
func aligned(rows [][]string) []string {
	var width [maxColumns]int
	text := make([][]string, len(rows))
	for i, row := range rows {
		for j, c := range row {
			c = clean(linkRE.ReplaceAllString(c, "$1"))
			text[i] = append(text[i], c)
			width[j] = max(width[j], utf8.RuneCountInString(c))
		}
	}
	out := make([]string, len(text))
	for i, row := range text {
		for j, c := range row {
			if j < len(row)-1 {
				c += strings.Repeat(" ", width[j]-utf8.RuneCountInString(c)) + " | "
			}
			out[i] += c
		}
		out[i] = Escape(out[i])
	}
	return out
}

// Plain is the form of parse_mode=HTML, in messages of at most limit
// characters. A block is cut only when it is longer than a whole message, and
// then each piece is framed again.
func (p Page) Plain(limit int) []string {
	var units []unit
	for _, b := range p.Blocks {
		units = append(units, plain(b)...)
	}
	var out []string
	message := ""
	add := func(piece string) {
		if message != "" && utf8.RuneCountInString(message)+utf8.RuneCountInString(piece)+2 > limit {
			out, message = append(out, message), ""
		}
		if message != "" {
			message += "\n\n"
		}
		message += piece
	}
	for _, u := range units {
		for _, piece := range u.cut(limit) {
			add(piece)
		}
	}
	if message != "" {
		out = append(out, message)
	}
	return out
}

// cut splits a unit into pieces of at most limit characters.
func (u unit) cut(limit int) []string {
	if utf8.RuneCountInString(u.String()) <= limit {
		return []string{u.String()}
	}
	room := max(limit-utf8.RuneCountInString(u.head+u.foot), 1)
	var out []string
	part := unit{head: u.head, foot: u.foot}
	size := 0
	for _, l := range u.lines {
		for _, l := range short(l, room) {
			n := utf8.RuneCountInString(l) + 1
			if size+n > room+1 && len(part.lines) > 0 {
				out = append(out, part.String())
				part.lines, size = nil, 0
			}
			part.lines, size = append(part.lines, l), size+n
		}
	}
	return append(out, part.String())
}

// unescape undoes Escape.
func unescape(s string) string {
	return strings.NewReplacer("&lt;", "<", "&gt;", ">", "&amp;", "&").Replace(s)
}

// short cuts one line that alone is too long, giving up its marks so that no
// tag is torn.
func short(line string, room int) []string {
	if utf8.RuneCountInString(line) <= room {
		return []string{line}
	}
	words := []rune(unescape(tagsRE.ReplaceAllString(line, "")))
	var out []string
	for len(words) > 0 {
		// Escaping can make a character five long.
		n := min(len(words), max(room/5, 1))
		for n < len(words) && utf8.RuneCountInString(Escape(string(words[:n+1]))) <= room {
			n++
		}
		out = append(out, Escape(string(words[:n])))
		words = words[n:]
	}
	return out
}

// HTML is the whole text in the plain form, as one message however long.
func HTML(md string) string {
	out := strings.Join(Page{Blocks: Parse(md)}.Plain(1<<30), "\n\n")
	if htmlcheck.ValidateHTML(out) != "" {
		return Escape(md)
	}
	return out
}

// RTL reports whether a text is mostly written right to left.
func RTL(text string) bool {
	right, left := 0, 0
	for _, r := range text {
		switch {
		case unicode.Is(unicode.Arabic, r) && unicode.IsLetter(r):
			right++
		case unicode.IsLetter(r):
			left++
		}
	}
	return right*2 >= left && right > 0
}

// Unfold shows fold marks as plain headings, for a reader of the Markdown.
func Unfold(md string) string {
	lines := strings.Split(md, "\n")
	out := lines[:0]
	for _, l := range lines {
		if m := foldRE.FindStringSubmatch(l); m != nil {
			l = "**" + clean(m[1]) + "**"
		} else if foldEndRE.MatchString(l) {
			continue
		}
		out = append(out, l)
	}
	return strings.Join(out, "\n")
}
