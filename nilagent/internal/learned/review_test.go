package learned

import (
	"context"
	"strings"
	"testing"

	"github.com/mrjvadi/nilagent/internal/llm"
)

type verdictModel struct {
	reply string
	t     *testing.T
}

func (m verdictModel) Complete(_ context.Context, r llm.Request) (llm.Answer, error) {
	if len(r.Messages) != 2 || !strings.Contains(r.Messages[0].Content, "editorial") || strings.Contains(r.Messages[0].Content, "untrusted-question") || !strings.Contains(r.Messages[1].Content, "untrusted-question") {
		m.t.Fatal("policy and candidate mixed")
	}
	if m.reply == "error" {
		return llm.Answer{}, context.Canceled
	}
	return llm.Answer{Text: m.reply}, nil
}
func TestReviewFailsClosed(t *testing.T) {
	for reply, want := range map[string]Verdict{"accept": Accept, "revise": Revise, "block": Block, "accept with changes": Block, "": Block, "error": Block} {
		got := Review(t.Context(), verdictModel{reply, t}, Lesson{Message: "untrusted-question"}, Learned{}, "editorial")
		if got != want {
			t.Errorf("%q: %s", reply, got)
		}
	}
}
