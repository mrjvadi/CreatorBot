package fa

import (
	"regexp"
	"strings"
	"unicode"
)

// rlm is the RIGHT-TO-LEFT MARK.
const rlm = "\u200f"

// unitThenNumber is a Latin word followed, across a sign, spaces and tags, by a
// number. A copyable span, a tag and an HTML entity are matched first, to be
// left whole.
var unitThenNumber = regexp.MustCompile(`(?s:<code\b.*?</code>|<pre\b.*?</pre>)|&#?\w+;|<[^>]*>|[A-Za-z](?:</?[a-z]+>|[^\pL\pN<>\x{200f}\n])+[0-9\x{6F0}-\x{6F9}]`)

// KeepOrder keeps a Persian line in its reading order. A number that follows a
// Latin word joins that word's left-to-right run, so «5 TON ← 7 TON» would be
// drawn with its amounts mixed up. A line without Persian is left alone, and so
// is a name with a number of its own: «iPhone 15», «ep-12», an address.
func KeepOrder(s string) string {
	var b strings.Builder
	done := 0
	for _, at := range unitThenNumber.FindAllStringIndex(s, -1) {
		m := s[at[0]:at[1]]
		if m[0] == '&' || m[0] == '<' || !separated(m) || !persian(lineAt(s, at[0])) {
			continue
		}
		b.WriteString(s[done:at[0]+1] + rlm)
		done = at[0] + 1
	}
	return b.String() + s[done:]
}

var anyTag = regexp.MustCompile(`<[^>]*>`)

// separated says a sign and a space stand between the word and the number.
func separated(m string) bool {
	between := anyTag.ReplaceAllString(m[1:len(m)-1], "")
	return strings.ContainsFunc(between, unicode.IsSpace) &&
		strings.ContainsFunc(between, func(r rune) bool { return !unicode.IsSpace(r) && !unicode.IsNumber(r) })
}

func persian(s string) bool {
	return strings.ContainsFunc(s, func(r rune) bool { return unicode.Is(unicode.Arabic, r) && unicode.IsLetter(r) })
}

func lineAt(s string, i int) string {
	from := strings.LastIndexByte(s[:i], '\n') + 1
	line, _, _ := strings.Cut(s[from:], "\n")
	return line
}
