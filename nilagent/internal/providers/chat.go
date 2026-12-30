package providers

import (
	"context"
	"time"

	aiv1 "github.com/mrjvadi/platform-contracts/ai/v1"

	"github.com/mrjvadi/nilagent/internal/llm"
)

func ping() []aiv1.Message { return []aiv1.Message{{Role: "user", Content: "ping"}} }

// Completer answers a conversation.
type Completer interface {
	Complete(ctx context.Context, r llm.Request) (llm.Answer, error)
}

// Model asks the chat providers of the panel in their order, and the built-in
// endpoint when there is none or none answered.
type Model struct {
	Set      *Set
	Fallback Completer
}

// Complete implements agent.Model.
func (m Model) Complete(ctx context.Context, r llm.Request) (llm.Answer, error) {
	for _, p := range m.Set.usable(ctx, Chat) {
		key, err := m.Set.key(p)
		if err != nil {
			continue
		}
		// One whose limit is reached is left alone for a while.
		gate := m.Set.gate(p.ID)
		if !gate.Pass(time.Now()) {
			continue
		}
		own := r
		own.Model = p.Model
		a, err := llm.New(p.BaseURL, key, llm.DefaultAttempt).Complete(ctx, own)
		gate.Note(err, time.Now())
		if err == nil || ctx.Err() != nil {
			return a, err
		}
	}
	return m.Fallback.Complete(ctx, r)
}

func (s *Set) gate(id int64) *llm.Gate {
	g, _ := s.gates.LoadOrStore(id, &llm.Gate{})
	return g.(*llm.Gate) //nolint:forcetypeassert // only gates are stored
}
