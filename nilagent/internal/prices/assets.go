// Package prices is what the agent knows about market prices: which things have
// one, when a question asks for it, how it is written, and which figures on a
// web page are not the free market's. It is pure apart from the source it reads.
package prices

import (
	"context"
	_ "embed"
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"sync"

	"github.com/mrjvadi/nilagent/internal/baseprog"
	"github.com/mrjvadi/nilagent/internal/calls"
	"github.com/mrjvadi/nilagent/internal/format"
)

// Source gives a price in toman; *baseprog.Client implements it.
type Source interface {
	Toman(ctx context.Context, symbol string) (baseprog.Price, error)
}

// Asset is one thing with a market price.
type Asset struct {
	ID     string   `json:"id"`
	Symbol string   `json:"symbol"`
	Name   string   `json:"name"`
	Words  []string `json:"words"`
}

// The words a question uses are data, in both languages.
//
//go:embed words.json
var wordsFile []byte

type table struct {
	Assets                  []Asset
	ask, dollar, unit, rial *regexp.Regexp
	Ask, Dollar, Unit, Rial string
}

var data = sync.OnceValue(func() table { //nolint:gochecknoglobals // the embedded file never changes
	var t table
	if err := json.Unmarshal(wordsFile, &t); err != nil {
		panic(err) // the embedded file is wrong: every test of the package fails
	}
	t.ask, t.dollar = regexp.MustCompile(t.Ask), regexp.MustCompile(t.Dollar)
	t.unit, t.rial = regexp.MustCompile(t.Unit), regexp.MustCompile(t.Rial)
	return t
})

// Assets are the things the price tool knows.
func Assets() []Asset { return data().Assets }

// IDs are the names the price tool takes.
func IDs() []string {
	var out []string
	for _, a := range Assets() {
		out = append(out, a.ID)
	}
	return out
}

// Find is the asset with that id.
func Find(id string) (Asset, bool) {
	all := Assets()
	i := slices.IndexFunc(all, func(a Asset) bool { return a.ID == id })
	if i < 0 {
		return Asset{}, false
	}
	return all[i], true
}

var wordRE = regexp.MustCompile(`[\p{L}\p{N}]+`)

// tokens is text as words, half-spaces closed.
func tokens(text string) string {
	return " " + strings.Join(wordRE.FindAllString(strings.ReplaceAll(format.Latin(calls.Normal(text)), "‌", ""), -1), " ") + " "
}

// Asked lists the assets text asks the price of; none when it is not a price
// question.
func Asked(text string) []string {
	if !data().ask.MatchString(strings.ReplaceAll(calls.Normal(text), "‌", " ")) {
		return nil
	}
	return Named(text)
}

// Named lists the assets text names, whatever it says about them.
func Named(text string) []string {
	have := tokens(text)
	var out []string
	for _, a := range Assets() {
		if slices.ContainsFunc(a.Words, func(w string) bool { return strings.Contains(have, tokens(w)) }) {
			out = append(out, a.ID)
		}
	}
	return out
}
