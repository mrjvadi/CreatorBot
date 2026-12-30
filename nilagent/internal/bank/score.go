package bank

import (
	"slices"
	"strings"
	"time"
	"unicode"
)

// Closeness is how sure code is that a question is one an entry answered.
type Closeness int

// No: never. Unsure: one tiny request decides. Sure: the entry is given.
const (
	No Closeness = iota
	Unsure
	Sure
)

const (
	// newsWords make a text a piece of news, compared as a whole.
	newsWords = 16
	// The weights: a keyword names what the answer is about.
	keywordWeight = 3
	numberWeight  = 2
)

// Dated writes the words that name a day as that day, so that "tomorrow" asked
// today and tomorrow are two questions.
func Dated(key string, now time.Time) string {
	words := strings.Fields(joinDays(key))
	day := func(n int) string { return "d" + now.AddDate(0, 0, n).Format("0102") }
	for i, w := range words {
		switch t := data(); {
		case slices.Contains(t.Today, w):
			words[i] = day(0)
		case slices.Contains(t.Tomorrow, w):
			words[i] = day(1)
		case slices.Contains(t.AfterTomorrow, w):
			words[i] = day(2)
		case slices.Contains(t.Yesterday, w):
			words[i] = day(-1)
		}
	}
	return strings.Join(words, " ")
}

// joinDays writes the day after tomorrow as one word.
func joinDays(key string) string {
	spaced := data().AfterTomorrowSpaced
	return strings.ReplaceAll(key, spaced, strings.ReplaceAll(spaced, " ", ""))
}

// stem takes the plural and comparative endings off a word.
func stem(w string) string {
	for _, end := range data().Endings {
		if rest, ok := strings.CutSuffix(w, end); ok && len([]rune(rest)) >= 3 {
			return rest
		}
	}
	return w
}

// Words are the words of a key that carry its meaning.
func Words(key string) []string {
	var out []string
	for _, w := range strings.Fields(key) {
		if !data().stop[w] && !slices.Contains(out, stem(w)) {
			out = append(out, stem(w))
		}
	}
	return out
}

func denials(key string) string {
	var out []string
	for _, w := range strings.Fields(key) {
		if data().negations[w] || slices.ContainsFunc(data().NegationStarts, func(p string) bool { return strings.HasPrefix(w, p) }) {
			out = append(out, w)
		}
	}
	slices.Sort(out)
	return strings.Join(slices.Compact(out), " ")
}

// shape is what two wordings of one question never differ in: numbers, days,
// denial, and the places and teams they name.
func shape(key string) string {
	var out []string
	for _, w := range Words(key) {
		if strings.IndexFunc(w, unicode.IsDigit) >= 0 || data().names[w] {
			out = append(out, w)
		}
	}
	slices.Sort(out)
	return strings.Join(out, " ") + "|" + denials(key)
}

// cover is how much of a's weight is found in b.
func cover(a, b []string, keywords map[string]bool) float64 {
	var total, found float64
	for _, w := range a {
		weight := 1.0
		switch {
		case keywords[w]:
			weight = keywordWeight
		case strings.IndexFunc(w, unicode.IsDigit) >= 0:
			weight = numberWeight
		}
		total += weight
		if slices.Contains(b, w) {
			found += weight
		}
	}
	if total == 0 {
		return 0
	}
	return found / total
}

func (e Entry) keywords() map[string]bool {
	out := map[string]bool{}
	for _, k := range e.Keywords {
		for _, w := range Words(Key(k)) {
			out[w] = true
		}
	}
	return out
}

// Close compares a question's key with an entry. related reports the same
// story even where the entry may not be given: a new number, a new step.
func Close(key string, e Entry) (c Closeness, related bool) {
	if key == e.Key || slices.Contains(e.Wordings, key) {
		return Sure, true
	}
	words, keys := Words(key), e.keywords()
	for _, other := range append([]string{e.Key}, e.Wordings...) {
		got, near := compare(key, other, words, keys)
		c, related = max(c, got), related || near
	}
	return c, related
}

func compare(key, other string, words []string, keys map[string]bool) (Closeness, bool) {
	old := Words(other)
	mine, theirs := cover(words, old, keys), cover(old, words, keys)
	low, high := min(mine, theirs), max(mine, theirs)
	news := len(words) >= newsWords && len(old) >= newsWords
	related := low >= 0.5 || !news && high >= 0.75
	switch {
	case shape(key) != shape(other):
		return No, related
	case news:
		c := compareNews(low, words, keys)
		return c, c == Sure || related && c != No
	// The same words; or nothing but words of the entry, its keywords among
	// them. A word the entry does not have may name another thing, or narrow
	// the question, so it is left to the small request.
	case mine == 1 && (theirs == 1 || byKeywords(words, keys) && theirs >= 0.7):
		return Sure, true
	case high >= 0.5:
		return Unsure, related
	}
	return No, related
}

// byKeywords reports words that hold every one of an entry's two or more
// keywords.
func byKeywords(words []string, keys map[string]bool) bool {
	return len(keys) > 1 && holdsAll(words, keys)
}

// compareNews weighs two long texts by the part each holds of the other.
func compareNews(low float64, words []string, keys map[string]bool) Closeness {
	switch {
	case low >= 0.85 && holdsAll(words, keys):
		return Sure
	case low >= 0.4:
		return Unsure
	}
	return No
}

func holdsAll(words []string, keys map[string]bool) bool {
	for k := range keys {
		if !slices.Contains(words, k) {
			return false
		}
	}
	return true
}
