// Package features turns one Telegram message into a Feature: counts and
// hashes computed in memory. The message text is an input of Extract and is
// never part of the result, so nothing downstream can store it (spec §3).
package features

import (
	_ "embed"
	"strings"
	"sync"
	"unicode"
)

//go:embed stopwords.txt
var stopwordsData string

// stopwords builds the set once, on first use.
func stopwords() map[string]struct{} {
	return stopwordSet()
}

var stopwordSet = sync.OnceValue( //nolint:gochecknoglobals // built once, read-only after; rebuilding per message would be wasteful
	func() map[string]struct{} { return loadStopwords(stopwordsData) })

func loadStopwords(data string) map[string]struct{} {
	set := map[string]struct{}{}
	for _, line := range strings.Split(data, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		set[Normalize(line)] = struct{}{}
	}
	return set
}

// Normalize folds the spelling variants Persian text comes in: Arabic ي/ك
// become ی/ک, ZWNJ, tatweel and diacritics are dropped, Persian and Arabic
// digits become ASCII, and the rest is lower-cased.
func Normalize(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if out, keep := foldRune(r); keep {
			b.WriteRune(out)
		}
	}
	return b.String()
}

// foldRune maps one rune; keep is false for runes that are dropped.
func foldRune(r rune) (out rune, keep bool) {
	switch {
	case isDropped(r):
		return 0, false
	case r >= '۰' && r <= '۹':
		return '0' + (r - '۰'), true
	case r >= '٠' && r <= '٩':
		return '0' + (r - '٠'), true
	}
	if to, ok := letterFold(r); ok {
		return to, true
	}
	return unicode.ToLower(r), true
}

// letterFold unifies Arabic letter variants with their Persian forms.
func letterFold(r rune) (rune, bool) {
	switch r {
	case 'ي', 'ى', 'ئ':
		return 'ی', true
	case 'ك':
		return 'ک', true
	case 'ۀ', 'ة':
		return 'ه', true
	}
	return r, false
}

// isDropped reports ZWNJ, ZWJ, tatweel and Arabic diacritics.
func isDropped(r rune) bool {
	return r == '\u200c' || r == '\u200d' || r == '\u0640' ||
		(r >= '\u064b' && r <= '\u065f') || r == '\u0670'
}

// Token is one word of normalised text.
type Token struct {
	Text    string
	Numeric bool // only digits
	Useful  bool // counts as a useful word
}

// Tokenize splits normalised text into words. Anything that is not a letter or
// a digit (punctuation, emoji, symbols) separates words and is dropped; words
// shorter than two characters are dropped too.
func Tokenize(normalised string) []Token {
	fields := strings.FieldsFunc(normalised, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
	out := make([]Token, 0, len(fields))
	for _, f := range fields {
		if len([]rune(f)) < 2 {
			continue
		}
		t := Token{Text: f, Numeric: isNumeric(f)}
		_, stop := stopwords()[f]
		t.Useful = !t.Numeric && !stop
		out = append(out, t)
	}
	return out
}

func isNumeric(s string) bool {
	for _, r := range s {
		if !unicode.IsDigit(r) {
			return false
		}
	}
	return s != ""
}

// IsStopword reports whether a (normalised) word is in the stop-word list.
func IsStopword(w string) bool { _, ok := stopwords()[Normalize(w)]; return ok }
