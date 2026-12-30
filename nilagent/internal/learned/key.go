package learned

import (
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"strings"
	"unicode"

	"github.com/mrjvadi/nilagent/internal/calls"
)

// The keys of messages that are no words.
const (
	NameOnly = "«name»"
	Sticker  = "«sticker»"
)

// Key is what a message is looked up by: its words in one spelling, without the
// agent's name. A name alone and emoji alone have keys of their own; "" is a
// message there is nothing to look up.
func Key(text string, names []string) string {
	plain := squeeze(strings.ReplaceAll(normal(text), "'", ""))
	if words := calls.Without(plain, names); words != "" {
		return words
	}
	if strings.ContainsFunc(plain, unicode.IsLetter) {
		return NameOnly
	}
	symbols := strings.Map(func(r rune) rune {
		if unicode.Is(unicode.So, r) {
			return r
		}
		return -1
	}, plain)
	if symbols == "" {
		return ""
	}
	return "«" + string(slices.Compact([]rune(symbols))) + "»"
}

// squeeze writes a doubled Persian letter once, so that a letter drawn out is
// the same word however the word itself is spelled. Both sides of a lookup go
// through it.
func squeeze(s string) string {
	var last rune
	return strings.Map(func(r rune) rune {
		if r == last && unicode.Is(unicode.Arabic, r) && unicode.IsLetter(r) {
			return -1
		}
		last = r
		return r
	}, s)
}

// Signature is the key without the words of courtesy, so that "so, what is the
// capital" is the same question. The other words stay, in their order.
func Signature(key string) string {
	words := slices.DeleteFunc(strings.Fields(key), func(w string) bool { return slices.Contains(safety().Courtesy, w) })
	if len(words) == 0 {
		return key
	}
	return strings.Join(words, " ")
}

// Hashed stands for a message whose words are not to be kept.
func Hashed(key string) string {
	sum := sha256.Sum256([]byte(key))
	return "#" + hex.EncodeToString(sum[:16])
}

// Negations are the words of a key that may turn it round: two keys that differ
// in them are never taken for one another. Persian verbs carry it as a prefix,
// so every word starting with it counts.
func Negations(key string) string {
	var out []string
	for _, w := range strings.Fields(key) {
		if strings.HasPrefix(w, safety().NegationPrefix) || slices.Contains(safety().Negation, w) {
			out = append(out, w)
		}
	}
	slices.Sort(out)
	return strings.Join(out, " ")
}

// Asks is what a key asks for: "are you there" and "who are you there" differ
// in one short word and are never taken for one another.
func Asks(key string) string {
	var out []string
	for _, w := range strings.Fields(key) {
		if kind := safety().Asking[w]; kind != "" {
			out = append(out, kind)
		}
	}
	slices.Sort(out)
	return strings.Join(slices.Compact(out), " ")
}

// Alike reports whether two keys found close by likeness may be one meaning.
func Alike(a, b string) bool {
	d := len(strings.Fields(a)) - len(strings.Fields(b))
	return Negations(a) == Negations(b) && Asks(a) == Asks(b) && d >= -1 && d <= 1
}
