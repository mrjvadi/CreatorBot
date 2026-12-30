// Package page builds a bot's screens from the same few parts, so every screen
// of every bot has one look. A Page has two forms: HTML for sendMessage, which
// every Telegram app shows, and Rich for sendRichMessage (Bot API 10.1), with
// real tables, lists and folding sections.
//
// Text given to a part is plain and is escaped here. The parts whose name ends
// in HTML take ready markup; only <b>, <i>, <code> and <a> belong in it.
package page

import (
	"regexp"
	"strings"
	"unicode"

	"github.com/mrjvadi/platform-sdk-go/botkit"
	"github.com/mrjvadi/platform-sdk-go/botkit/fa"
)

// part is one block in both forms.
type part struct{ html, rich string }

// Page is a screen being built, top to bottom.
type Page struct{ parts []part }

// New starts a page with its icon and title.
func New(icon, title string) *Page {
	head := strings.TrimSpace(icon + " " + title)
	return (&Page{}).add(botkit.Title(icon, title), "<h3>"+botkit.Esc(head)+"</h3>")
}

func (p *Page) add(html, rich string) *Page {
	p.parts = append(p.parts, part{html, rich})
	return p
}

// lines is ready markup with its line breaks as a rich message wants them.
func lines(html string) string { return strings.ReplaceAll(html, "\n", "<br>") }

// Text is a paragraph.
func (p *Page) Text(text string) *Page { return p.TextHTML(botkit.Esc(text)) }

// TextHTML is a paragraph with markup in it.
func (p *Page) TextHTML(html string) *Page { return p.add(html, "<p>"+lines(html)+"</p>") }

// Warn is a line the person must not miss.
func (p *Page) Warn(text string) *Page { return p.TextHTML("⚠️ " + botkit.Esc(text)) }

// Note is the small print: one line about the next step.
func (p *Page) Note(text string) *Page {
	return p.add("<i>"+botkit.Esc(text)+"</i>", "<footer>"+botkit.Esc(text)+"</footer>")
}

// Row is one fact of a card. Make it with KV, Strong, Code or KVHTML.
type Row struct{ label, value string }

// KV is an ordinary fact.
func KV(label, value string) Row { return KVHTML(label, botkit.Esc(value)) }

// Strong is the fact the person came for; at most one in a card.
func Strong(label, value string) Row { return KVHTML(label, "<b>"+botkit.Esc(value)+"</b>") }

// Code is a value to copy exactly.
func Code(label, value string) Row { return KVHTML(label, "<code>"+botkit.Esc(value)+"</code>") }

// KVHTML is a fact whose value has markup in it.
func KVHTML(label, html string) Row { return Row{botkit.Esc(label), html} }

// Card is a framed group of facts; a card of no rows is left out.
func (p *Page) Card(rows ...Row) *Page {
	if len(rows) == 0 {
		return p
	}
	var html []string
	var rich strings.Builder
	for _, r := range rows {
		html = append(html, r.label+": "+r.value)
		rich.WriteString("<tr><td>" + r.label + "</td><td>" + lines(r.value) + "</td></tr>")
	}
	return p.add("<blockquote>"+strings.Join(html, "\n")+"</blockquote>",
		"<table striped>"+rich.String()+"</table>")
}

// Item is one entry of a list: a name and what is said about it.
type Item struct {
	Mark  string // a status dot or icon, may be empty
	Name  string
	Facts []string
}

// List shows entries that each have a name, such as bots or campaigns.
func (p *Page) List(items ...Item) *Page {
	for _, it := range items {
		name := strings.TrimSpace(botkit.Esc(it.Mark) + " <b>" + botkit.Esc(it.Name) + "</b>")
		facts := make([]string, len(it.Facts))
		for i, f := range it.Facts {
			facts[i] = botkit.Esc(f)
		}
		html := strings.Join(append([]string{name}, facts...), "\n")
		p.add("<blockquote>"+html+"</blockquote>", "<blockquote>"+lines(html)+"</blockquote>")
	}
	return p
}

// Table is for rows of the same few columns, such as a statement. Where there
// are no tables a row is one line, its first column in bold.
func (p *Page) Table(head []string, rows ...[]string) *Page {
	if len(rows) == 0 {
		return p
	}
	rich := "<tr>"
	for _, h := range head {
		rich += "<th>" + botkit.Esc(h) + "</th>"
	}
	rich += "</tr>"
	html := make([]string, len(rows))
	for i, row := range rows {
		cells := make([]string, len(row))
		rich += "<tr>"
		for j, c := range row {
			cells[j] = botkit.Esc(c)
			rich += "<td>" + cells[j] + "</td>"
		}
		rich += "</tr>"
		if len(cells) > 0 {
			cells[0] = "<b>" + cells[0] + "</b>"
		}
		html[i] = strings.Join(cells, " · ")
	}
	return p.add("<blockquote>"+strings.Join(html, "\n")+"</blockquote>", "<table bordered striped compact>"+rich+"</table>")
}

// More folds long help away under a title. Never put a price, a deadline or a
// warning in it.
func (p *Page) More(title string, text ...string) *Page {
	esc := make([]string, len(text))
	for i, t := range text {
		esc[i] = botkit.Esc(t)
	}
	name := botkit.Esc(title)
	return p.add("<blockquote expandable><b>"+name+"</b>\n"+strings.Join(esc, "\n")+"</blockquote>",
		"<details><summary>"+name+"</summary><p>"+lines(strings.Join(esc, "\n"))+"</p></details>")
}

// HTML is the page for sendMessage with parse_mode HTML.
func (p *Page) HTML() string {
	out := make([]string, len(p.parts))
	for i, b := range p.parts {
		out[i] = b.html
	}
	return rightToLeft(fa.KeepOrder(strings.Join(out, "\n\n")))
}

const rlm = "\u200f" // RIGHT-TO-LEFT MARK

// markup is what Telegram takes out before it reads a line's direction. A line
// that is only <code> is a value to copy and stays as it is.
var markup = regexp.MustCompile(`<[^>]*>|&\w+;`)

// quote opens a card. The mark goes after it: before it, it would be a line of
// its own.
var quote = regexp.MustCompile(`^(?:<blockquote[^>]*>)?`)

// rightToLeft keeps a Persian page's lines right to left. Telegram gives each
// line the direction of its first letter, so «TON را بفرستید» would otherwise
// be drawn backwards.
func rightToLeft(html string) string {
	if !strings.ContainsFunc(html, arabic) {
		return html
	}
	out := strings.Split(html, "\n")
	for i, l := range out {
		plain := markup.ReplaceAllString(l, "")
		first := strings.IndexFunc(plain, unicode.IsLetter)
		if first < 0 || arabic([]rune(plain[first:])[0]) {
			continue
		}
		open := quote.FindString(l)
		if text := l[len(open):]; !strings.HasPrefix(text, "<code>") {
			out[i] = open + rlm + text
		}
	}
	return strings.Join(out, "\n")
}

func arabic(r rune) bool { return unicode.Is(unicode.Arabic, r) && unicode.IsLetter(r) }

// Rich is the page for sendRichMessage's html field.
func (p *Page) Rich() string {
	var b strings.Builder
	for _, x := range p.parts {
		b.WriteString(x.rich)
	}
	return fa.KeepOrder(b.String())
}
