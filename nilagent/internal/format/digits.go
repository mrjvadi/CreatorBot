// Package format turns the model's Markdown into the HTML Telegram shows and
// keeps every digit the bot sends Latin.
package format

import (
	"regexp"
	"strings"
)

var urlRE = regexp.MustCompile(`https?://[^\s<>()"'«»]+`)

// Latin replaces Persian and Arabic digits, except inside links.
func Latin(s string) string {
	var out strings.Builder
	last := 0
	for _, m := range urlRE.FindAllStringIndex(s, -1) {
		out.WriteString(strings.Map(latinDigit, s[last:m[0]]))
		out.WriteString(s[m[0]:m[1]])
		last = m[1]
	}
	out.WriteString(strings.Map(latinDigit, s[last:]))
	return out.String()
}

func latinDigit(r rune) rune {
	switch {
	case r >= '۰' && r <= '۹':
		return '0' + r - '۰'
	case r >= '٠' && r <= '٩':
		return '0' + r - '٠'
	}
	return r
}
