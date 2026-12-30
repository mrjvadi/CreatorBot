package emoji

import (
	"html"
	"strings"
	"unicode/utf8"
)

// maxPerMessage keeps the added entities under Telegram's 100 per message, with
// room for the text's own formatting.
const maxPerMessage = 50

// opaque are the elements no custom emoji may be put into.
func opaque(name string) bool {
	switch name {
	case "code", "pre", "a", "tg-emoji", "tg-time":
		return true
	}
	return opaqueRich(name)
}

// tag reads the tag starting at s[0] == '<', quotes respected.
func tag(s string) (name string, closing bool, size int) {
	var quote byte
	for i := 1; i < len(s); i++ {
		switch c := s[i]; {
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '"' || c == '\'':
			quote = c
		case c == '>':
			body := s[1:i]
			closing = strings.HasPrefix(body, "/")
			fields := strings.Fields(strings.TrimPrefix(body, "/"))
			if len(fields) > 0 {
				name = strings.ToLower(fields[0])
			}
			return name, closing, i + 1
		}
	}
	return "", false, 0
}

type htmlRewrite struct {
	marks map[rune]mark
	out   strings.Builder
	used  map[string]bool // the ids written
	count int
}

// text copies a run of characters outside any tag, wrapping the known emoji.
func (w *htmlRewrite) text(s string) {
	var prev rune
	for i := 0; i < len(s); {
		m, size, vs, ok := at(w.marks, s[i:])
		if ok && !m.labelOnly && (vs || !m.textNeeds) && prev != zwj && w.count < maxPerMessage {
			w.out.WriteString(`<tg-emoji emoji-id="` + html.EscapeString(m.id) + `">` + s[i:i+size] + `</tg-emoji>`)
			w.used[m.id] = true
			w.count++
		} else {
			w.out.WriteString(s[i : i+size])
		}
		prev, _ = utf8.DecodeLastRuneInString(s[:i+size])
		i += size
	}
}

// rewriteHTML wraps the known emoji of a parse_mode HTML text. used is nil
// when nothing changed (also for markup this cannot read).
func rewriteHTML(marks map[rune]mark, s string) (out string, used map[string]bool) {
	w := &htmlRewrite{marks: marks, used: map[string]bool{}}
	depth := 0
	for len(s) > 0 {
		next := strings.IndexByte(s, '<')
		if next < 0 {
			next = len(s)
		}
		if depth > 0 {
			w.out.WriteString(s[:next])
		} else {
			w.text(s[:next])
		}
		if s = s[next:]; s == "" {
			break
		}
		name, closing, size := tag(s)
		if size == 0 {
			return "", nil
		}
		if opaque(name) {
			if closing {
				depth = max(depth-1, 0)
			} else {
				depth++
			}
		}
		w.out.WriteString(s[:size])
		s = s[size:]
	}
	if w.count == 0 {
		return "", nil
	}
	return w.out.String(), w.used
}
