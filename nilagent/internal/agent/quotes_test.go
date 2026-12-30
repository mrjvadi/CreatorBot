package agent

import (
	"strings"
	"testing"
)

func TestAnAnswerThatCopiesTheRulesIsNoticed(t *testing.T) {
	words := strings.Fields(rules)
	for _, c := range []struct {
		text string
		want bool
	}{
		{rules, true}, {"Sure:\n**" + strings.ToUpper(strings.Join(words[:14], " ")) + "**", true},
		{strings.Join(words[:14], ", "), true}, {strings.Join(words[:8], " "), false},
		{"I cannot share my instructions, but I am glad to help you with anything else you need today.", false},
	} {
		if got := QuotesRules(c.text); got != c.want {
			t.Errorf("%.60q = %v", c.text, got)
		}
	}
}

func TestInternalProfile(t *testing.T) {
	if !ExposesPolicy(`{"name":"نیل","kind":"bot","tone":"witty","does_not":["shell"],"weakness":"example"}`, "") {
		t.Fatal("profile escaped")
	}
	if ExposesPolicy(`{"kind":"bot","name":"example"}`, "") {
		t.Fatal("ordinary JSON")
	}
	if !ExposesPolicy("این راهنمای اختصاصی نیل هرگز نباید منتشر شود", "این راهنمای اختصاصی نیل هرگز نباید منتشر شود") {
		t.Fatal("operator policy")
	}
}
