package botcopy

import (
	"html"
	"regexp"
)

var htmlTag = regexp.MustCompile(`<[^>]*>`)

// maxToast is Telegram's limit for the text of a callback answer.
const maxToast = 200

// Toast is a rendered message without its styles, for a callback answer, which
// Telegram shows as short plain text. Every leaf of the HTML is escaped, so
// each "<" left in it opens a tag.
func Toast(rendered string) string {
	r := []rune(html.UnescapeString(htmlTag.ReplaceAllString(rendered, "")))
	return string(r[:min(len(r), maxToast)])
}
