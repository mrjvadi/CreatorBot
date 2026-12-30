package bot

import (
	"cmp"
	"context"
	"encoding/json"
	"regexp"
	"strings"
	"unicode/utf8"

	aiv1 "github.com/mrjvadi/platform-contracts/ai/v1"

	"github.com/mrjvadi/nilagent/internal/agent"
	"github.com/mrjvadi/nilagent/internal/calc"
	"github.com/mrjvadi/nilagent/internal/calls"
	"github.com/mrjvadi/nilagent/internal/prices"
	"github.com/mrjvadi/nilagent/internal/requests"
	"github.com/mrjvadi/nilagent/internal/tools"
)

var sumRE = regexp.MustCompile(`^[0-9 .()+\-*/%^]*[0-9)][+\-*/^][0-9 (][0-9 .()+\-*/%^]*$`)

// sum answers a message that is only arithmetic, without the model.
func (b *Bot) sum(v visit, r request) (agent.Result, bool) {
	text := strings.TrimSpace(r.text)
	if !v.set.Features.Calculator || r.quoted != "" || r.document != nil || r.media != nil || !sumRE.MatchString(text) {
		return agent.Result{}, false
	}
	got, err := calc.Eval(text)
	if err != nil {
		return agent.Result{}, false
	}
	return agent.Result{Text: "`" + text + " = " + calc.Format(got) + "`", Tools: []string{"calculate"}}, true
}

// maxPriceAsk is the longest message taken as a plain question for a price.
const maxPriceAsk = 60

// quick shortens a run to one call of the model where it is already known what
// is needed: a remembered live question and a short question for a price are
// looked up before the model is asked.
func quick(ctx context.Context, v visit, r request, s *tools.Session, t agent.Task) agent.Task {
	// A wish for later needs the tool that keeps it.
	if r.quoted != "" || r.document != nil || r.media != nil || r.direction != "" || requests.Lasting(r.text) {
		return t
	}
	name, args := r.tool, r.args
	if name == "" {
		name, args = priceAsk(v, r)
	}
	if name == "" {
		return t
	}
	call := aiv1.ToolCall{ID: "quick1", Name: name, Arguments: cmp.Or(args, "{}")}
	s.BeginStep()
	t.Messages = append(t.Messages, aiv1.Message{Role: "assistant", ToolCalls: []aiv1.ToolCall{call}},
		aiv1.Message{Role: "tool", ToolCallID: call.ID, Content: s.Call(ctx, call.Name, call.Arguments)})
	t.Direct = true
	return t
}

// priceAsk is the lookup for a short question about a price.
func priceAsk(v visit, r request) (string, string) {
	items := prices.Asked(r.text)
	if !v.set.Features.MarketPrice || len(items) == 0 || len(items) > 8 ||
		utf8.RuneCountInString(strings.TrimSpace(calls.Normal(r.text))) > maxPriceAsk {
		return "", ""
	}
	args, err := json.Marshal(map[string]any{"items": items})
	if err != nil {
		return "", ""
	}
	return "market_price", string(args)
}
