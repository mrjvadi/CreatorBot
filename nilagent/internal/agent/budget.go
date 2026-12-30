package agent

import (
	"slices"
	"strings"
	"unicode/utf8"

	aiv1 "github.com/mrjvadi/platform-contracts/ai/v1"

	"github.com/mrjvadi/nilagent/internal/store"
)

// Every step of a run sends everything again, so what goes into a prompt is
// bounded here: a searched question stays under RunBudget tokens in all, a
// plain one under a quarter of that.
const (
	// RunBudget is the usual budget of a run.
	RunBudget = 8000
	// stepOutput is what an answer is taken to cost, its reasoning included,
	// and stepGrowth what one round of tools adds to the next request.
	stepOutput, stepGrowth = 400, 700

	// The earlier turns: the last answer, each turn before it, and all of them.
	lastTurnRunes, oldTurnRunes, allTurnRunes = 320, 100, 480

	memoryRunes, allMemoryRunes = 80, 240
	maxFacts, factRunes         = 6, 40
)

// estimateTokens counts about four Latin characters, or two of another script,
// to a token.
func estimateTokens(s string) int64 {
	latin, other := 0, 0
	for _, r := range s {
		if r < utf8.RuneSelf {
			latin++
		} else {
			other++
		}
	}
	return int64(latin/4 + other/2)
}

// affords reports whether another round of tools and the answer after it fit
// in what is left of the budget.
func affords(t Task, spent int64, messages []aiv1.Message) bool {
	budget := t.Budget
	if budget == 0 {
		budget = RunBudget
	}
	var next int64
	for _, m := range messages {
		next += estimateTokens(m.Content)
	}
	for _, d := range t.Session.Defs() {
		next += estimateTokens(d.Description) + estimateTokens(string(d.Parameters))
	}
	return spent+(next+stepOutput)+(next+stepGrowth+stepOutput) <= budget
}

// recent are the newest turns that fit, oldest first.
func recent(turns []store.Turn) []aiv1.Message {
	var out []aiv1.Message
	size := 0
	for i := len(turns) - 1; i >= 0; i-- {
		n := oldTurnRunes
		if i >= len(turns)-1 {
			n = lastTurnRunes
		}
		text := clipRunes(turns[i].Content, n)
		if size += utf8.RuneCountInString(text); size > allTurnRunes {
			break
		}
		out = append(out, aiv1.Message{Role: turns[i].Role, Content: text})
	}
	slices.Reverse(out)
	// A talk never begins with an answer.
	for len(out) > 0 && out[0].Role == "assistant" {
		out = out[1:]
	}
	return out
}

// fitting are the memories worth their place: those that share a word with the
// question, then the newest, as many as fit.
func fitting(all []store.Memory, question string) []store.Memory {
	words := strings.Fields(question)
	shares := func(m store.Memory) bool {
		return slices.ContainsFunc(words, func(w string) bool { return utf8.RuneCountInString(w) >= 3 && strings.Contains(m.Content, w) })
	}
	var first, rest []store.Memory
	for _, m := range slices.Backward(all) {
		if shares(m) {
			first = append(first, m)
		} else {
			rest = append(rest, m)
		}
	}
	var out []store.Memory
	size := 0
	for _, m := range append(first, rest...) {
		if size += min(utf8.RuneCountInString(m.Content), memoryRunes); size > allMemoryRunes {
			break
		}
		out = append(out, m)
	}
	return out
}
