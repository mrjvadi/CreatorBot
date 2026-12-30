package tools

import (
	"cmp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/mrjvadi/nilagent/internal/calls"
)

// pageBudgets are how many runes of the first, second and later pages of a run
// reach the model: every step sends them again.
func pageBudget(read int) int {
	switch read {
	case 0:
		return 1400
	case 1:
		return 900
	}
	return 500
}

// wordsOf are the words of a text long enough to tell passages apart.
func wordsOf(text string) []string {
	return slices.DeleteFunc(strings.FieldsFunc(calls.Normal(text), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	}), func(w string) bool { return utf8.RuneCountInString(w) < 3 })
}

// passage is one paragraph of a page and how much of what is looked for it has.
type passage struct {
	at, hits int
	text     string
}

// excerpt is the part of a page worth sending: the paragraphs that share the
// most words with what is looked for, in the page's own order, n runes at most.
func excerpt(text, looking string, n int) string {
	if utf8.RuneCountInString(text) <= n {
		return text
	}
	want := wordsOf(looking)
	var list []passage
	for line := range strings.SplitSeq(text, "\n") {
		if line = strings.TrimSpace(line); line == "" {
			continue
		}
		p := passage{at: len(list), text: clip(line, max(n/2, 200))}
		have := wordsOf(line)
		for _, w := range want {
			if slices.Contains(have, w) {
				p.hits++
			}
		}
		list = append(list, p)
	}
	// Among equals the earlier one: a page says its main point first.
	slices.SortStableFunc(list, func(a, b passage) int { return cmp.Compare(b.hits, a.hits) })
	kept, size := []passage{}, 0
	for _, p := range list {
		if l := utf8.RuneCountInString(p.text); size+l <= n {
			kept, size = append(kept, p), size+l
		}
	}
	slices.SortFunc(kept, func(a, b passage) int { return cmp.Compare(a.at, b.at) })
	out := make([]string, len(kept))
	for i, p := range kept {
		out[i] = p.text
	}
	return strings.Join(out, "\n")
}
