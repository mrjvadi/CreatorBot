// Package calls decides whether a group message calls the agent by name. It is
// pure, and errs towards silence: the river is not a call.
package calls

import (
	_ "embed"
	"encoding/json"
	"slices"
	"strings"
	"sync"
	"unicode"
)

// fold joins what Persian keyboards and Arabic ones write differently, and
// drops marks and the stretching line.
func fold(r rune) rune {
	switch r {
	case 'ي', 'ى':
		return 'ی'
	case 'ك':
		return 'ک'
	case 'ة':
		return 'ه'
	case 'أ', 'إ':
		return 'ا'
	case 'ـ':
		return -1
	}
	if unicode.Is(unicode.Mn, r) {
		return -1
	}
	return unicode.ToLower(r)
}

// Normal is s in one spelling: letters folded, marks dropped, lower case. The
// half-space stays.
func Normal(s string) string { return strings.Map(fold, s) }

//go:embed words.json
var wordsFile []byte

// lists are the words around a name: honorifics may follow it, joined or not
// ("Nil jan"), and a word of NotAfter before a name at the end makes it part of
// a phrase.
type lists struct {
	Honorifics []string `json:"honorifics"`
	NotAfter   []string `json:"not_after"`
}

var around = sync.OnceValue(func() lists { //nolint:gochecknoglobals // the embedded file never changes
	var l lists
	if err := json.Unmarshal(wordsFile, &l); err != nil {
		panic(err) // the embedded file is wrong: every test of the package fails
	}
	return l
})

// word is one word of a message with what separates it from the one before.
type word struct {
	text  string
	comma bool // a comma or a sentence end stands before it
}

func split(s string) []word {
	var out []word
	var b strings.Builder
	comma := false
	flush := func() {
		if b.Len() > 0 {
			out = append(out, word{b.String(), comma})
			b.Reset()
			comma = false
		}
	}
	for _, r := range s {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r) || r == '‌' || r == '_' || r == '@':
			b.WriteRune(r)
		default:
			flush()
			comma = comma || strings.ContainsRune(",،.!?؟:؛;\n", r)
		}
	}
	flush()
	return out
}

// bare drops an honorific joined to a name.
func bare(w string) string {
	w = strings.ReplaceAll(w, "‌", "")
	for _, h := range around().Honorifics {
		if rest, ok := strings.CutSuffix(w, h); ok && rest != "" {
			return rest
		}
	}
	return w
}

// Called reports whether text calls one of names: as a whole word at the start,
// at the end, or set off by a comma.
func Called(text string, names []string) bool {
	all := split(Normal(text))
	wanted := make([]string, 0, len(names))
	for _, n := range names {
		wanted = append(wanted, strings.ReplaceAll(Normal(strings.TrimSpace(n)), "‌", ""))
	}
	for i, w := range all {
		if !slices.Contains(wanted, bare(w.text)) {
			continue
		}
		next := i + 1
		if next < len(all) && slices.Contains(around().Honorifics, all[next].text) {
			next++
		}
		switch {
		case i == 0:
			return true
		case w.comma:
			// "…, Nil" or "…, Nil, …"; a sentence that starts with the name.
			return true
		case next >= len(all):
			return !slices.Contains(around().NotAfter, all[i-1].text)
		case all[next].comma && all[i-1].comma:
			return true
		}
	}
	return false
}

// Only reports whether text is nothing but a name: "نیل" alone.
func Only(text string, names []string) bool {
	w := split(Normal(text))
	if len(w) == 2 && slices.Contains(around().Honorifics, w[1].text) {
		w = w[:1]
	}
	return len(w) == 1 && Called(w[0].text, names)
}

// Without is the words of text without the names and what politely follows one.
func Without(text string, names []string) string {
	wanted := make([]string, 0, len(names))
	for _, n := range names {
		wanted = append(wanted, strings.ReplaceAll(Normal(strings.TrimSpace(n)), "‌", ""))
	}
	var out []string
	named := false
	for _, w := range split(Normal(text)) {
		switch {
		case slices.Contains(wanted, bare(w.text)):
			named = true
		case named && slices.Contains(around().Honorifics, w.text):
		default:
			named = false
			out = append(out, w.text)
		}
	}
	return strings.Join(out, " ")
}
