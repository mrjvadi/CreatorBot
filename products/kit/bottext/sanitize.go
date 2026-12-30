package bottext

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	zwnj       = '\u200c'
	zwj        = '\u200d'
	wordJoiner = '\u2060'
)

// hidden reports a rune that shows nothing or reorders what is around it:
// controls, bidi marks and overrides, zero-width and filler characters. The two
// joiners Persian and emoji need are decided by the caller.
func hidden(r rune) bool {
	switch r {
	case zwnj, zwj, '\n', '\t':
		return false
	case '\u034f', '\u115f', '\u1160', '\u3164', '\uffa0', '\u2800', utf8.RuneError:
		return true
	}
	return unicode.IsControl(r) || unicode.Is(unicode.Cf, r)
}

// cleanOwner drops hidden characters from text an owner wrote. Joiners and
// line breaks stay.
func cleanOwner(s string) string {
	s = strings.ReplaceAll(strings.ToValidUTF8(s, ""), "\r\n", "\n")
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\u2028' || r == '\u2029' || r == '\r':
			return '\n'
		case hidden(r):
			return -1
		}
		return r
	}, s)
}

// cleanValue makes a value one harmless line: hidden characters and line breaks
// go, and a zero-width joiner stays only between two emoji.
func cleanValue(s string) string {
	rs := []rune(strings.ToValidUTF8(s, ""))
	out := make([]rune, 0, len(rs))
	for i, r := range rs {
		switch {
		case r == '\n' || r == '\r' || r == '\t' || r == '\u2028' || r == '\u2029':
			r = ' '
		case r == zwj && !joinsEmoji(out, rs[i+1:]):
			continue
		case hidden(r):
			continue
		}
		out = append(out, r)
	}
	return strings.TrimFunc(string(out), func(r rune) bool { return unicode.IsSpace(r) || r == zwnj })
}

func joinsEmoji(before, after []rune) bool {
	return len(before) > 0 && len(after) > 0 && isEmoji(before[len(before)-1]) && isEmoji(after[0])
}

func isEmoji(r rune) bool {
	return r >= 0x1f000 && r <= 0x1faff || r >= 0x2300 && r <= 0x2bff || r >= 0x2640 && r <= 0x2642 || r == 0xfe0f
}

// defang puts a word joiner after the characters Telegram builds links,
// mentions, commands and hashtags from, so a user's name stays text.
func defang(s string) string {
	rs := []rune(s)
	var b strings.Builder
	for i, r := range rs {
		b.WriteRune(r)
		if i+1 == len(rs) {
			break
		}
		next := rs[i+1]
		letter := unicode.IsLetter(next)
		switch r {
		case '.':
			if letter {
				b.WriteRune(wordJoiner)
			}
		case '@', '/', '#', '$':
			if letter || unicode.IsDigit(next) || next == '_' {
				b.WriteRune(wordJoiner)
			}
		}
	}
	return b.String()
}

// units is the length of s in UTF-16 units.
func units(s string) int {
	n := 0
	for _, r := range s {
		n += runeUnits(r)
	}
	return n
}

func runeUnits(r rune) int {
	if r >= 0x10000 {
		return 2
	}
	return 1
}

// cut keeps at most limit units, never half a character, marking what was cut.
func cut(s string, limit int) string {
	if units(s) <= limit {
		return s
	}
	n := 0
	for i, r := range s {
		if n+runeUnits(r) > limit-1 {
			return s[:i] + "…"
		}
		n += runeUnits(r)
	}
	return s
}
