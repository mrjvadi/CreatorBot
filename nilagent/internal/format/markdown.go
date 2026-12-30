package format

import (
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

var (
	headingRE = regexp.MustCompile(`^\s{0,3}(#{1,6})\s+(.*?)\s*#*$`)
	bulletRE  = regexp.MustCompile(`^(\s*)[-*+•]\s+(.*)$`)
	numberRE  = regexp.MustCompile(`^(\s*)(\d{1,3})[.)]\s+(.*)$`)
	tableRE   = regexp.MustCompile(`^\s*\|.*\|\s*$`)
	ruleRE    = regexp.MustCompile(`^\s*(?:-{3,}|\*{3,}|_{3,})\s*$`)
	codeRE    = regexp.MustCompile("`([^`\n]+)`")
	linkRE    = regexp.MustCompile(`!?\[([^\]\n]*)\]\(\s*([^()\s]+(?:\([^()\s]*\))?)[^)\n]*\)`)
	boldRE    = regexp.MustCompile(`\*\*([^*\n]+?)\*\*|__([^_\n]+?)__`)
	italicRE  = regexp.MustCompile(`(^|[^\w*])\*([^*\s\n](?:[^*\n]*[^*\s\n])?)\*($|[^\w*])`)
	strikeRE  = regexp.MustCompile(`~~([^~\n]+?)~~`)
	tagsRE    = regexp.MustCompile(`<[^>]*>`)
)

// Escape makes s safe inside Telegram HTML.
func Escape(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(s)
}

// inline converts one line's spans. Code and links are set aside first, so no
// other mark is read inside them. rich writes a labelled link as it is, since
// Telegram shows its address before opening it; else the site is written beside
// the label.
func inline(s string, rich bool) string {
	var held []string
	hold := func(html string) string {
		held = append(held, html)
		return "\x00" + strconv.Itoa(len(held)-1) + "\x00"
	}
	s = strings.ReplaceAll(s, "\x00", "")
	s = codeRE.ReplaceAllStringFunc(s, func(m string) string { return hold("<code>" + Escape(m[1:len(m)-1]) + "</code>") })
	s = linkRE.ReplaceAllStringFunc(s, func(m string) string {
		g := linkRE.FindStringSubmatch(m)
		return hold(link(g[1], g[2], rich))
	})
	s = urlRE.ReplaceAllStringFunc(s, func(u string) string { return hold(Escape(u)) })
	s = Escape(s)
	s = boldRE.ReplaceAllString(s, "<b>$1$2</b>")
	s = italicRE.ReplaceAllString(s, "$1<i>$2</i>$3")
	s = strikeRE.ReplaceAllString(s, "<s>$1</s>")
	for i := len(held) - 1; i >= 0; i-- {
		s = strings.ReplaceAll(s, "\x00"+strconv.Itoa(i)+"\x00", held[i])
	}
	return s
}

// link writes a Markdown link. Only a web address becomes a link; anything else
// stays words.
func link(label, target string, rich bool) string {
	u, err := url.Parse(target)
	if err != nil || u.Scheme != "http" && u.Scheme != "https" || u.Host == "" {
		return Escape(strings.TrimSpace(label + " " + target))
	}
	switch {
	case label == "" || label == target:
		label = u.Host
	case !rich:
		label += " (" + u.Host + ")"
	}
	return anchor(target, label)
}

func anchor(target, label string) string {
	return `<a href="` + strings.ReplaceAll(Escape(target), `"`, "%22") + `">` + Escape(label) + "</a>"
}
