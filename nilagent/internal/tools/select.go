package tools

import (
	"context"
	_ "embed"
	"encoding/json"
	"slices"
	"strings"
	"sync"

	aiv1 "github.com/mrjvadi/platform-contracts/ai/v1"

	"github.com/mrjvadi/nilagent/internal/calls"
)

// maxOffered is how many tools the model sees at once, so that it stays quick
// and picks well.
const maxOffered = 10

//go:embed select.json
var selectFile []byte //nolint:gochecknoglobals // embedded, never written

type selection struct {
	// Core go with a message that says more than a few words; Wide are offered,
	// in this order, once the model asked for more.
	Core, Wide []string
	Words      map[string][]string
}

var selecting = sync.OnceValue(func() selection { //nolint:gochecknoglobals // read once from the embedded file
	var s selection
	_ = json.Unmarshal(selectFile, &s) // the embedded file is checked by a test
	for _, list := range s.Words {
		for i := range list {
			list[i] = fold(list[i])
		}
	}
	return s
})

func fold(text string) string { return strings.ReplaceAll(calls.Normal(text), "‌", " ") }

// speaksOf reports whether text has one of the words that call for a tool.
func speaksOf(text, tool string) bool {
	have := fold(text)
	return slices.ContainsFunc(selecting().Words[tool], func(w string) bool { return strings.Contains(have, w) })
}

// shortMessage is a message of so few words that, naming no tool, it is small
// talk: only the way to ask for tools goes with it.
const shortMessage = 3

// more is the tool that widens what is offered.
const more = "more_tools"

// offer says what a step's tools are chosen from.
type offer struct {
	text        string
	media, file bool
	// wide is after more_tools; used are the tools already run, which stay.
	wide bool
	used []string
}

// choose keeps the tools the message can need, at most maxOffered: those whose
// words are in it, those the file calls for, those already in use, the core
// ones, and more_tools while something was left out.
func choose(all []aiv1.Tool, o offer) []aiv1.Tool {
	base := selecting().Core
	switch {
	case o.wide:
		base = selecting().Wide
	case len(strings.Fields(o.text)) <= shortMessage:
		base = nil
	}
	needed := map[string]bool{
		"file_to_link": o.media, "read_file": o.file,
		// A page that was found may have to be read.
		"open_page": slices.Contains(o.used, "web_search"),
	}
	rank := func(name string) int {
		switch {
		case needed[name], slices.Contains(o.used, name), speaksOf(o.text, name):
			return 0
		}
		if i := slices.Index(base, name); i >= 0 {
			return 1 + i
		}
		return -1
	}
	out := slices.DeleteFunc(slices.Clone(all), func(t aiv1.Tool) bool { return t.Name == more || rank(t.Name) < 0 })
	slices.SortStableFunc(out, func(a, b aiv1.Tool) int { return rank(a.Name) - rank(b.Name) })
	out = out[:min(len(out), maxOffered)]
	if i := slices.IndexFunc(all, func(t aiv1.Tool) bool { return t.Name == more }); i >= 0 && !o.wide && len(out) < len(all)-1 {
		out = append(out, all[i])
	}
	return out
}

// Defs are the tools offered to the model for its next step: those the
// message can need.
func (s *Session) Defs() []aiv1.Tool {
	all := s.available()
	s.mu.Lock()
	o := offer{text: s.who.Question, media: s.who.Media != nil, file: s.who.File != nil, wide: s.wide, used: slices.Clone(s.used)}
	s.mu.Unlock()
	// A short follow-up is read with the message before it.
	if s.who.Before != "" {
		o.text += "\n" + s.who.Before
	}
	return choose(all, o)
}

func moreTools() []tool {
	return []tool{{define(more, "Get your other tools (reminders, memory, files, weather, translation, pages...) when the ones shown cannot do what is asked.", noParams),
		func(*Session) bool { return true },
		func(s *Session, _ context.Context, _ args) (string, error) {
			s.mu.Lock()
			defer s.mu.Unlock()
			s.wide = true
			return "The other tools are offered now.", nil
		}}}
}
