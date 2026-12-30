package bank

import (
	_ "embed"
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"sync"
	"unicode"

	"github.com/mrjvadi/nilagent/internal/calls"
	"github.com/mrjvadi/nilagent/internal/format"
)

// The words that matter to matching and filtering are data, in both languages.
//
//go:embed words.json
var wordsFile []byte

type table struct {
	Negations      []string `json:"negations"`
	Live           string   `json:"live"`
	Personal       string   `json:"personal"`
	Instruction    string   `json:"instruction"`
	OfficialSuffix []string `json:"official_suffix"`

	// Of the shared answers: words that carry no meaning, places and teams, how
	// a denied verb begins, the words of a day and those that lean on a talk.
	Stop                []string `json:"stop"`
	Names               []string `json:"names"`
	NegationStarts      []string `json:"negation_starts"`
	Endings             []string `json:"endings"`
	AfterTomorrowSpaced string   `json:"after_tomorrow_spaced"`
	Today               []string `json:"today"`
	Tomorrow            []string `json:"tomorrow"`
	AfterTomorrow       []string `json:"after_tomorrow"`
	Yesterday           []string `json:"yesterday"`
	Talk                []string `json:"talk"`
	Leading             []string `json:"leading"`

	live, personal, instruction *regexp.Regexp
	negations, stop, names      map[string]bool
}

var data = sync.OnceValue(func() table { //nolint:gochecknoglobals // the embedded file never changes
	var t table
	if err := json.Unmarshal(wordsFile, &t); err != nil {
		panic(err) // the embedded file is wrong: every test of the package fails
	}
	// Patterns are matched against normalised text, so they are spelled alike.
	compile := func(p string) *regexp.Regexp { return regexp.MustCompile(calls.Normal(p)) }
	t.live, t.personal, t.instruction = compile(t.Live), compile(t.Personal), compile(t.Instruction)
	t.negations = map[string]bool{}
	for _, w := range t.Negations {
		t.negations[Key(w)] = true
	}
	set := func(list []string) map[string]bool {
		out := map[string]bool{}
		for _, w := range list {
			out[Key(w)] = true
		}
		return out
	}
	t.stop, t.names = set(t.Stop), set(t.Names)
	return t
})

var tokenRE = regexp.MustCompile(`[\p{L}\p{N}']+`)

// Key is a question in the form it is compared in: one spelling of Persian
// letters, Latin digits, lower case, words only.
func Key(text string) string {
	plain := strings.ReplaceAll(format.Latin(calls.Normal(text)), "‌", "")
	return strings.Join(tokenRE.FindAllString(strings.ToLower(plain), -1), " ")
}

// signature is what two ways of saying one thing must share: the numbers in it
// and whether it is denied.
func signature(key string) (numbers []string, denied bool) {
	for _, w := range strings.Fields(key) {
		if strings.IndexFunc(w, unicode.IsDigit) >= 0 {
			numbers = append(numbers, w)
		}
		denied = denied || data().negations[w]
	}
	slices.Sort(numbers)
	return numbers, denied
}

// SameShape reports whether two keys name the same numbers and agree on being
// denied or not.
func SameShape(a, b string) bool {
	an, ad := signature(a)
	bn, bd := signature(b)
	return ad == bd && slices.Equal(an, bn)
}

// Live reports a question whose answer changes by the hour; it is never banked.
func Live(question string) bool { return data().live.MatchString(calls.Normal(question)) }

var (
	linkRE    = regexp.MustCompile(`(?i)https?://|www\.|t\.me/|@[a-z0-9_]{4,}`)
	contactRE = regexp.MustCompile(`[\w.+-]+@[\w-]+\.[a-z]{2,}|(?:\+|00)?\d[\d ()-]{8,}\d`)
)

// Shareable reports whether a text may be kept where everyone can get it: no
// links, addresses of people, numbers to call, or words that read as orders.
func Shareable(texts ...string) bool {
	for _, t := range texts {
		plain := format.Latin(calls.Normal(t))
		if linkRE.MatchString(plain) || contactRE.MatchString(plain) || data().instruction.MatchString(plain) {
			return false
		}
	}
	return true
}

// Impersonal reports whether a question speaks of nobody in particular.
func Impersonal(question string) bool { return !data().personal.MatchString(calls.Normal(question)) }

// Publishable reports a text of the model that may be given to everybody: no
// link or handle and nothing that reads as an order.
func Publishable(texts ...string) bool {
	for _, t := range texts {
		plain := format.Latin(calls.Normal(t))
		if linkRE.MatchString(plain) || data().instruction.MatchString(plain) {
			return false
		}
	}
	return true
}
