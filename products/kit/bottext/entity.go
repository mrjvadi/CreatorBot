package bottext

import (
	"strconv"
	"strings"
	"unicode/utf8"
)

// longestEntity bounds the look-ahead: "&#x10FFFF;".
const longestEntity = 10

// entity reads the character reference at the start of s and returns the rune
// and the bytes it took, or 0 bytes when s does not start with one.
func entity(s string) (rune, int) {
	end := strings.IndexByte(s[:min(len(s), longestEntity)], ';')
	if end < 2 || s[0] != '&' {
		return 0, 0
	}
	switch name := s[1:end]; name {
	case "lt":
		return '<', end + 1
	case "gt":
		return '>', end + 1
	case "amp":
		return '&', end + 1
	case "quot":
		return '"', end + 1
	default:
		return numericEntity(name, end+1)
	}
}

func numericEntity(name string, size int) (rune, int) {
	if name[0] != '#' {
		return 0, 0
	}
	digits, base := name[1:], 10
	if len(digits) > 1 && (digits[0] == 'x' || digits[0] == 'X') {
		digits, base = digits[1:], 16
	}
	n, err := strconv.ParseUint(digits, base, 32)
	if err != nil || n > utf8.MaxRune || !utf8.ValidRune(rune(n)) {
		return 0, 0
	}
	return rune(n), size
}

// unescape decodes every reference in s and drops what cleanOwner would.
func unescape(s string) string {
	if !strings.Contains(s, "&") {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); {
		if r, n := entity(s[i:]); n > 0 {
			b.WriteString(cleanOwner(string(r)))
			i += n
			continue
		}
		b.WriteByte(s[i])
		i++
	}
	return b.String()
}
