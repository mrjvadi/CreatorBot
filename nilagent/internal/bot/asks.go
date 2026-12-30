package bot

import (
	_ "embed"
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/mrjvadi/nilagent/internal/calls"
)

// The words code understands without the model are data.
//
//go:embed asks.json
var asksFile []byte

type askTable struct {
	Stop      []string `json:"stop"`
	Source    string   `json:"source"`
	Judgement string   `json:"judgement"`
	Writing   string   `json:"writing"`

	source, judgement, writing *regexp.Regexp
}

var asks = sync.OnceValue(func() askTable { //nolint:gochecknoglobals // the embedded file never changes
	var t askTable
	if err := json.Unmarshal(asksFile, &t); err != nil {
		panic(err) // the embedded file is wrong: every test of the package fails
	}
	compile := func(p string) *regexp.Regexp { return regexp.MustCompile(calls.Normal(p)) }
	t.source, t.judgement, t.writing = compile(t.Source), compile(t.Judgement), compile(t.Writing)
	for i, w := range t.Stop {
		t.Stop[i] = calls.Normal(w)
	}
	return t
})

// maxSourceAsk is the longest message taken as asking where something is from.
const maxSourceAsk = 40

func stopAsked(words string) bool {
	return slices.Contains(asks().Stop, strings.Trim(calls.Normal(words), " .!؟?"))
}

func sourceAsked(words string) bool {
	return utf8.RuneCountInString(words) <= maxSourceAsk && asks().source.MatchString(calls.Normal(words))
}

// thought reports a question about a price that needs thinking.
func thought(words string) bool { return asks().judgement.MatchString(calls.Normal(words)) }

// longAsked reports somebody asking for something written out.
func longAsked(words string) bool { return asks().writing.MatchString(calls.Normal(words)) }
