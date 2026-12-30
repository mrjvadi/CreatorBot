// Package htmlcheck validates text the way Telegram does in parse_mode=HTML.
package htmlcheck

import (
	"fmt"
	"regexp"
	"strings"
)

// ValidateHTML checks text the way Telegram does in parse_mode=HTML:
// only the supported tags, properly nested and closed, and every other "<",
// ">" and "&" escaped (&lt; &gt; &amp; &quot; or a numeric entity). It
// returns "" when the text is acceptable, otherwise the first problem found.
//
// Supported tags (Bot API "HTML style"): b strong i em u ins s strike del a
// tg-spoiler span(class=tg-spoiler) tg-emoji code pre blockquote.
func ValidateHTML(s string) string {
	var stack tags
	for i := 0; i < len(s); {
		switch s[i] {
		case '<':
			j := strings.IndexByte(s[i:], '>')
			if j < 0 {
				return fmt.Sprintf("unterminated '<' at %d: %.30q", i, s[i:])
			}
			tag := s[i+1 : i+j]
			i += j + 1
			if problem := stack.take(tag); problem != "" {
				return problem
			}
		case '>':
			return fmt.Sprintf("unescaped '>' at %d: %.30q", i, s[max(0, i-10):])
		case '&':
			if !entityRE.MatchString(s[i:]) {
				return fmt.Sprintf("unescaped '&' at %d: %.30q", i, s[i:])
			}
			i++
		default:
			i++
		}
	}
	if len(stack) > 0 {
		return fmt.Sprintf("unclosed tags %v", stack)
	}
	return ""
}

// allowed reports whether Telegram knows the tag.
func allowed(name string) bool {
	switch name {
	case "b", "strong", "i", "em", "u", "ins", "s", "strike", "del", "tg-spoiler":
		return true
	}
	return attributed(name)
}

// attributed are the tags that may carry attributes.
func attributed(name string) bool {
	switch name {
	case "span", "a", "code", "pre", "tg-emoji", "blockquote":
		return true
	}
	return false
}

// tags is the stack of the open ones.
type tags []string

// take opens or closes the tag written between "<" and ">".
func (t *tags) take(tag string) string {
	if strings.HasPrefix(tag, "/") {
		return t.close(strings.ToLower(strings.TrimSpace(tag[1:])))
	}
	m := tagStart.FindStringSubmatch(tag)
	if m == nil {
		return fmt.Sprintf("unsupported start tag <%s>", tag)
	}
	name := strings.ToLower(m[1])
	if !allowed(name) {
		return fmt.Sprintf("unsupported start tag <%s>", name)
	}
	if problem := attributes(tag, name, strings.TrimSpace(m[2])); problem != "" {
		return problem
	}
	*t = append(*t, name)
	return ""
}

func (t *tags) close(name string) string {
	if !allowed(name) {
		return fmt.Sprintf("unsupported end tag </%s>", name)
	}
	open := *t
	if len(open) == 0 || open[len(open)-1] != name {
		return fmt.Sprintf("end tag </%s> does not match the open tags %v", name, open)
	}
	*t = open[:len(open)-1]
	return ""
}

func attributes(tag, name, attrs string) string {
	switch {
	case name == "span" && attrs != `class="tg-spoiler"`:
		return fmt.Sprintf("span needs class=\"tg-spoiler\": <%s>", tag)
	case name == "a" && !strings.HasPrefix(attrs, "href="):
		return fmt.Sprintf("<a> needs href: <%s>", tag)
	case !attributed(name) && attrs != "":
		return fmt.Sprintf("<%s> takes no attributes: <%s>", name, tag)
	}
	return ""
}

var (
	tagStart = regexp.MustCompile(`^([A-Za-z][A-Za-z0-9-]*)((?:\s+[^<>]*)?)$`)
	entityRE = regexp.MustCompile(`^&(?:lt|gt|amp|quot|#[0-9]+|#x[0-9a-fA-F]+);`)
)
