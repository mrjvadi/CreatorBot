package agent

import (
	"regexp"
	"strings"
	"sync"
)

// run is how many words of the rules in a row make an answer a copy of them.
const quoteRun = 12

var ruleWordRE = regexp.MustCompile(`[\p{L}\p{N}]+`)

func ruleWords(text string) []string { return ruleWordRE.FindAllString(strings.ToLower(text), -1) }

var ruleRuns = sync.OnceValue(func() map[string]bool { //nolint:gochecknoglobals // made from a constant
	words, out := ruleWords(rules), map[string]bool{}
	for i := 0; i+quoteRun <= len(words); i++ {
		out[strings.Join(words[i:i+quoteRun], " ")] = true
	}
	return out
})

// QuotesRules reports an answer that carries a long run of the rules, however
// it is punctuated or formatted. A translation of them is not caught.
func QuotesRules(answer string) bool {
	if internalProfile.MatchString(answer) && internalLimits.MatchString(answer) {
		return true
	}
	words, runs := ruleWords(answer), ruleRuns()
	for i := 0; i+quoteRun <= len(words); i++ {
		if runs[strings.Join(words[i:i+quoteRun], " ")] {
			return true
		}
	}
	return false
}

// Require both identity and internal fields to avoid blocking generic JSON.
var internalProfile = regexp.MustCompile(`(?i)"(?:kind|type)"\s*:\s*"(?:bot|assistant|agent|ربات)"`)
var internalLimits = regexp.MustCompile(`(?i)"(?:does_not|weakness(?:es)?|system_prompt|internal_rules|نقاط ضعف)"\s*:`)

// ExposesPolicy also detects verbatim runs from the current operator policy.
func ExposesPolicy(answer, policy string) bool {
	if QuotesRules(answer) {
		return true
	}
	words := ruleWords(policy)
	if len(words) < 6 {
		return false
	}
	n := min(len(words), quoteRun)
	text := " " + strings.Join(ruleWords(answer), " ") + " "
	for i := 0; i+n <= len(words); i++ {
		if strings.Contains(text, " "+strings.Join(words[i:i+n], " ")+" ") {
			return true
		}
	}
	return false
}
