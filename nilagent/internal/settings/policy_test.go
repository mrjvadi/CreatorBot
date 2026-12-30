package settings

import (
	"strings"
	"testing"
)

func TestOperatorPolicyPatch(t *testing.T) {
	s, err := Over([]byte(`{"persona":{"rules":" Answer clearly ","learning_guide":"examples","review_guide":"review"}}`), Default("model"))
	if err != nil {
		t.Fatal(err)
	}
	next, err := Over([]byte(`{"persona":{"tone":"formal"}}`), s.Clean())
	if err != nil || next.Persona.Rules != "Answer clearly" || next.Persona.LearningGuide != "examples" || next.Persona.ReviewGuide != "review" {
		t.Fatal(next.Persona, err)
	}
	next.Persona.ReviewGuide = strings.Repeat("ب", 2001)
	if next.Validate() == nil {
		t.Fatal("oversized review policy accepted")
	}
}
