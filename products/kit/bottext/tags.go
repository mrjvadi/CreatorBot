package bottext

import "strings"

type tag struct {
	name    string // the tree's tag name
	written string // as the owner spelled it, for messages
	closing bool
	href    string
	lang    string
	size    int
}

// tagNames maps the spellings Telegram accepts to the tree's tag.
func tagName(written string) string {
	switch written {
	case "b", "strong":
		return TagBold
	case "i", "em":
		return TagItalic
	case "u", "ins":
		return TagUnder
	case "s", "strike", "del":
		return TagStrike
	case "tg-spoiler", "span":
		return TagSpoiler
	case "code", "pre", "blockquote", "a":
		return written
	}
	return ""
}

// readTag recognises an allowed tag at the start of s ("<"). Anything it does
// not recognise is shown as typed.
func readTag(s string) (tag, bool) {
	// A tag cannot hold "<", so looking only up to the next one keeps the whole
	// parse linear.
	window := s[1:]
	if i := strings.IndexByte(window, '<'); i >= 0 {
		window = window[:i]
	}
	end := strings.IndexByte(window, '>')
	if end < 1 {
		return tag{}, false
	}
	body, closing := strings.CutPrefix(window[:end], "/")
	written, attr := body, ""
	if i := strings.IndexAny(body, " \n\t"); i >= 0 {
		written, attr = body[:i], strings.TrimSpace(body[i:])
	}
	written = strings.ToLower(written)
	t := tag{name: tagName(written), written: written, closing: closing, size: end + 2}
	if t.name == "" || closing && attr != "" {
		return tag{}, false
	}
	if closing {
		return t, true
	}
	return t, t.attribute(attr)
}

// attribute accepts exactly the one attribute each tag may carry.
func (t *tag) attribute(attr string) bool {
	switch {
	case t.written == "a":
		v, ok := quoted(attr, "href")
		t.href = unescape(v)
		return ok
	case t.written == "span":
		v, ok := quoted(attr, "class")
		return ok && v == "tg-spoiler"
	case t.written == "code" && attr != "":
		v, ok := quoted(attr, "class")
		lang, has := strings.CutPrefix(v, "language-")
		t.lang = lang
		return ok && has && validLang(lang)
	}
	return attr == ""
}

// quoted reads `name="value"` or `name='value'` and nothing else.
func quoted(attr, name string) (string, bool) {
	rest, ok := strings.CutPrefix(attr, name+"=")
	if !ok || len(rest) < 2 {
		return "", false
	}
	q := rest[0]
	if q != '"' && q != '\'' || rest[len(rest)-1] != q {
		return "", false
	}
	v := rest[1 : len(rest)-1]
	return v, strings.IndexByte(v, q) < 0
}

func validLang(s string) bool {
	if s == "" || len(s) > 32 {
		return false
	}
	return !strings.ContainsFunc(s, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '+' || r == '-' || r == '#')
	})
}

// placeholder reads {name} or {{service.key}} at the start of s.
func placeholder(s string) (Node, int) {
	if strings.HasPrefix(s, "{{") {
		return serviceKey(s)
	}
	i := 1
	for i < len(s) && i <= 65 && wordByte(s[i]) {
		i++
	}
	if i == 1 || i >= len(s) || s[i] != '}' || s[1] >= '0' && s[1] <= '9' {
		return Node{}, 0
	}
	return Node{Type: NodeVar, Name: s[1:i]}, i + 1
}

func wordByte(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_'
}

// serviceKey follows the grammar of platform-sdk-go/textkeys: one to three
// dot-separated parts of [a-z0-9_-], at most 32 bytes each.
func serviceKey(s string) (Node, int) {
	end := strings.Index(s[:min(len(s), 3*32+2+4)], "}}")
	if end < 3 {
		return Node{}, 0
	}
	parts := strings.Split(s[2:end], ".")
	if len(parts) > 3 {
		return Node{}, 0
	}
	for _, p := range parts {
		if p == "" || len(p) > 32 || strings.ContainsFunc(p, notKeyRune) {
			return Node{}, 0
		}
	}
	return Node{Type: NodeKey, Name: s[2:end]}, end + 2
}

func notKeyRune(r rune) bool {
	return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '_' || r == '-')
}
