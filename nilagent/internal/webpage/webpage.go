// Package webpage reads the words of a web page through the guarded fetcher.
package webpage

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
	"golang.org/x/net/html/charset"

	"github.com/mrjvadi/platform-sdk-go/netguard"
)

// MaxBytes is the most one page may weigh.
const MaxBytes = 2 << 20

// Page is the readable part of a web page.
type Page struct {
	URL   string // after redirects
	Title string
	Text  string
}

// Reader reads pages.
type Reader struct{ fetch *netguard.Fetcher }

// NewReader builds a Reader on fetch.
func NewReader(fetch *netguard.Fetcher) *Reader { return &Reader{fetch: fetch} }

// Read fetches url and returns its text; types other than HTML, plain text,
// JSON and XML are refused.
func (r *Reader) Read(ctx context.Context, url string) (Page, error) {
	got, err := r.fetch.Get(ctx, url, MaxBytes,
		"text/html", "application/xhtml+xml", "text/plain", "text/markdown", "text/csv", "application/json", "application/xml", "text/xml", "application/rss+xml")
	if err != nil {
		return Page{}, err
	}
	utf8Body, err := charset.NewReader(bytes.NewReader(got.Body), got.ContentType)
	if err != nil {
		return Page{}, errors.New("webpage: unreadable characters")
	}
	body, err := io.ReadAll(utf8Body)
	if err != nil {
		return Page{}, errors.New("webpage: unreadable characters")
	}
	if !strings.Contains(got.ContentType, "html") {
		return Page{URL: got.URL, Text: strings.TrimSpace(string(body))}, nil
	}
	title, text := Extract(body)
	return Page{URL: got.URL, Title: title, Text: text}, nil
}

// Extract is the title and the visible text of an HTML document, preferring the
// article or main part when there is one.
func Extract(doc []byte) (title, text string) {
	root, err := html.Parse(bytes.NewReader(doc))
	if err != nil {
		return "", ""
	}
	if t := find(root, atom.Title); t != nil && t.FirstChild != nil {
		title = strings.Join(strings.Fields(t.FirstChild.Data), " ")
	}
	start := find(root, atom.Article)
	if start == nil {
		start = find(root, atom.Main)
	}
	if start != nil {
		if body := words(start); len(body) > 500 {
			return title, body
		}
	}
	return title, words(root)
}

func find(n *html.Node, a atom.Atom) *html.Node {
	if n.Type == html.ElementNode && n.DataAtom == a {
		return n
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if f := find(c, a); f != nil {
			return f
		}
	}
	return nil
}

func words(n *html.Node) string {
	var b strings.Builder
	walk(n, &b)
	var lines []string
	for _, l := range strings.Split(b.String(), "\n") {
		if l = strings.Join(strings.Fields(l), " "); l != "" {
			lines = append(lines, l)
		}
	}
	return strings.Join(lines, "\n")
}

func walk(n *html.Node, b *strings.Builder) {
	if n.Type == html.TextNode {
		b.WriteString(n.Data)
		return
	}
	if n.Type == html.ElementNode && hidden(n) {
		return
	}
	block := n.Type == html.ElementNode && isBlock(n.DataAtom)
	if block {
		b.WriteByte('\n')
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		walk(c, b)
	}
	if block {
		b.WriteByte('\n')
	} else if n.Type == html.ElementNode {
		b.WriteByte(' ')
	}
}

// hidden is an element a reader of the page does not see, or page furniture.
func hidden(n *html.Node) bool {
	switch n.DataAtom {
	case atom.Script, atom.Style, atom.Noscript, atom.Template, atom.Svg, atom.Iframe, atom.Nav, atom.Footer, atom.Aside, atom.Form, atom.Head, atom.Select, atom.Button:
		return true
	}
	for _, a := range n.Attr {
		if a.Key == "hidden" || a.Key == "aria-hidden" && a.Val == "true" {
			return true
		}
	}
	return false
}

func isBlock(a atom.Atom) bool {
	switch a {
	case atom.P, atom.Div, atom.Br, atom.Li, atom.Tr, atom.H1, atom.H2, atom.H3, atom.H4, atom.H5, atom.H6, atom.Section, atom.Article, atom.Blockquote, atom.Pre, atom.Table, atom.Ul, atom.Ol, atom.Header:
		return true
	}
	return false
}
