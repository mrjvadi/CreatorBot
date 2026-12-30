package botkit

import (
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// MaxMessage is Telegram's limit for one message's text.
const MaxMessage = 4096

var htmlEscaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")

// Esc escapes anything user-supplied (names, usernames, notes, addresses)
// before it goes into an HTML message. Only &, < and > matter to Telegram.
func Esc(s string) string { return htmlEscaper.Replace(s) }

type unit struct {
	s    string
	w    int    // UTF-16 length, as Telegram counts
	open string // tag name when this unit opens a tag
	cls  string // tag name when this unit closes one
}

func w16(s string) int {
	n := 0
	for _, r := range s {
		if r >= 0x10000 {
			n += 2
		} else {
			n++
		}
	}
	return n
}

// tokenize cuts HTML into atoms that must not be split: a tag, an entity, or
// one rune.
func tokenize(s string) []unit {
	var out []unit
	for i := 0; i < len(s); {
		c := s[i]
		if c == '<' {
			if j := strings.IndexByte(s[i:], '>'); j > 0 {
				tag := s[i : i+j+1]
				u := unit{s: tag, w: len(tag)} // counted raw: conservative
				body := strings.TrimSpace(tag[1 : len(tag)-1])
				if strings.HasPrefix(body, "/") {
					u.cls = strings.ToLower(strings.TrimSpace(body[1:]))
				} else if !strings.HasSuffix(body, "/") {
					name := body
					if k := strings.IndexAny(name, " \t\n"); k > 0 {
						name = name[:k]
					}
					u.open = strings.ToLower(name)
				}
				out = append(out, u)
				i += j + 1
				continue
			}
		}
		if c == '&' {
			if j := strings.IndexByte(s[i:], ';'); j > 0 && j <= 10 && !strings.ContainsAny(s[i:i+j], " <\n") {
				out = append(out, unit{s: s[i : i+j+1], w: 1})
				i += j + 1
				continue
			}
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		out = append(out, unit{s: s[i : i+size], w: len(utf16.Encode([]rune{r}))})
		i += size
	}
	return out
}

type openTag struct{ name, raw string }

func closers(st []openTag) (string, int) {
	var b strings.Builder
	for i := len(st) - 1; i >= 0; i-- {
		b.WriteString("</" + st[i].name + ">")
	}
	return b.String(), b.Len()
}

func openers(st []openTag) string {
	var b strings.Builder
	for _, t := range st {
		b.WriteString(t.raw)
	}
	return b.String()
}

func push(st []openTag, u unit) []openTag {
	switch {
	case u.open != "":
		return append(st[:len(st):len(st)], openTag{u.open, u.s})
	case u.cls != "":
		for i := len(st) - 1; i >= 0; i-- {
			if st[i].name == u.cls {
				return append([]openTag(nil), st[:i]...)
			}
		}
	}
	return st
}

// Split cuts HTML text into messages of at most limit UTF-16 units (0 means
// MaxMessage). It prefers to break at a blank line, then a newline, then a
// space; it never cuts inside a tag or an entity; a tag open at the cut is
// closed there and reopened in the next piece so formatting survives. Pieces
// that are only whitespace are dropped; empty input gives nil.
func Split(text string, limit int) []string {
	if limit <= 0 {
		limit = MaxMessage
	}
	units := tokenize(text)
	var out []string
	var prefixStack []openTag
	i := 0
	for i < len(units) {
		prefix := openers(prefixStack)
		cur := len(prefix)
		var stack = prefixStack
		cut := -1 // best break: index to cut before
		var cutStack []openTag
		cutRank := 0
		j := i
		for ; j < len(units); j++ {
			u := units[j]
			ns := push(stack, u)
			_, cl := closers(ns)
			if cur+u.w+cl > limit && j > i {
				break
			}
			cur += u.w
			stack = ns
			if u.open == "" && u.cls == "" {
				rank := 0
				switch u.s {
				case "\n":
					rank = 2
					if j > i && units[j-1].s == "\n" {
						rank = 3
					}
				case " ":
					rank = 1
				}
				// a break is only worth taking if it is past the half-way point,
				// else the pieces get silly short; later equal-or-better wins.
				if rank > 0 && cur >= limit/2 && rank >= cutRank {
					cut, cutStack, cutRank = j+1, stack, rank
				}
			}
		}
		end, endStack := j, stack
		if j < len(units) && cut > 0 {
			end, endStack = cut, cutStack
		}
		var b strings.Builder
		b.WriteString(prefix)
		for _, u := range units[i:end] {
			b.WriteString(u.s)
		}
		cl, _ := closers(endStack)
		b.WriteString(cl)
		if strings.TrimSpace(stripTags(b.String())) != "" {
			out = append(out, b.String())
		}
		i, prefixStack = end, endStack
	}
	return out
}

func stripTags(s string) string {
	var b strings.Builder
	in := false
	for _, r := range s {
		switch {
		case r == '<':
			in = true
		case r == '>' && in:
			in = false
		case !in:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// Title is the page header from the style guide: "<b>icon text</b>". Both parts
// are escaped; an empty icon leaves just the text.
func Title(icon, text string) string {
	if icon == "" {
		return "<b>" + Esc(text) + "</b>"
	}
	return "<b>" + Esc(icon) + " " + Esc(text) + "</b>"
}
