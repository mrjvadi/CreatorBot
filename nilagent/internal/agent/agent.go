// Package agent is the loop: ask the model, run the tools it asks for, ask
// again, until it answers in words.
package agent

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	aiv1 "github.com/mrjvadi/platform-contracts/ai/v1"

	"github.com/mrjvadi/nilagent/internal/bank"
	"github.com/mrjvadi/nilagent/internal/llm"
	"github.com/mrjvadi/nilagent/internal/tools"
)

const (
	// Timeout is the longest a whole run takes.
	Timeout = 3 * time.Minute
	// parallel is how many tool calls of one step run together.
	parallel = 4
)

// answerNow goes with the last request: without it a model that still wanted a
// tool may say nothing at all.
const answerNow = "No more tools can be used. Answer the user's question now, in their language, from what was found above. If it is not enough, say what was found and what is missing."

// ErrEmpty is a model that would not answer in words.
var ErrEmpty = errors.New("agent: the model gave no answer")

// Model completes a conversation; *llm.Client implements it.
type Model interface {
	Complete(ctx context.Context, r llm.Request) (llm.Answer, error)
}

// Step is a tool about to run, for the status shown meanwhile. Detail is the
// query or address it works on.
type Step struct{ Tool, Detail string }

// Task is one question to answer.
type Task struct {
	Model    string
	Messages []aiv1.Message // the prompt, the history and the question
	Session  *tools.Session
	MaxSteps int
	Progress func(Step) // may be nil
	// Budget is how many tokens the whole run may take; 0 means Budget's usual
	// value. Tools are withheld once another round of them would not fit.
	Budget int64
	// Direct is a question the prompt already holds the answer to: one call
	// without tools.
	Direct bool
}

// Result is how a run ended. Steps, Tools and Tokens are filled even when it
// failed.
type Result struct {
	Text    string
	Steps   int
	Tokens  int64
	Tools   []string
	Sources []tools.Source
	Photos  [][]byte
	// Pending are changes waiting for the person's own button.
	Pending []tools.Action
	// Pages are what was read, Checked the claim that was judged.
	Pages   []bank.Page
	Checked *bank.Entry
	// Out is what is sent besides the words.
	Out tools.Outputs
	// What the bot sets on an answer before sending it: the part behind a
	// button, the likely next questions, what kind it is, when it was checked,
	// its entry in the bank, the prices in it, and what was asked.
	More      string
	Next      []string
	Kind      string
	CheckedAt time.Time
	Entry     int64
	Items     []string
	Question  string
	News      string
	// Stored is an answer given from memory.
	Stored bool
}

// Run answers t. On the last step the tools are withheld, so the model must
// answer.
func Run(ctx context.Context, model Model, t Task) (Result, error) {
	ctx, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()
	res, err := loop(ctx, model, t)
	res.Tools = t.Session.Used()
	res.Sources = t.Session.Sources()
	res.Photos = t.Session.Photos()
	res.Pending = t.Session.Pending()
	res.Out = t.Session.Outputs()
	res.Pages, res.Checked = t.Session.Pages(), t.Session.Checked()
	return res, err
}

func loop(ctx context.Context, model Model, t Task) (Result, error) {
	var res Result
	messages := t.Messages
	limit := max(t.MaxSteps, 1)
	if t.Direct {
		a, err := model.Complete(ctx, llm.Request{Model: t.Model, Messages: messages})
		res.Steps, res.Tokens, res.Text = 1, a.Tokens, strings.TrimSpace(a.Text)
		if err != nil || res.Text != "" {
			return res, err
		}
		return finish(ctx, model, t.Model, messages, res)
	}
	for res.Steps < limit {
		res.Steps++
		if res.Steps == limit || res.Steps > 1 && !affords(t, res.Tokens, messages) {
			break
		}
		a, err := model.Complete(ctx, llm.Request{Model: t.Model, Messages: messages, Tools: t.Session.Defs()})
		res.Tokens += a.Tokens
		if err != nil {
			return res, err
		}
		if len(a.ToolCalls) == 0 {
			res.Text = strings.TrimSpace(a.Text)
			break
		}
		messages = append(messages, aiv1.Message{Role: "assistant", Content: a.Text, ToolCalls: a.ToolCalls})
		// What earlier steps brought is sent again each time: keep it short.
		shorten(messages)
		messages = append(messages, call(ctx, t, a.ToolCalls)...)
		if err := ctx.Err(); err != nil {
			return res, err
		}
	}
	return finish(ctx, model, t.Model, messages, res)
}

// maxOld is how much of a tool result stays once a later step has begun.
const maxOld = 300

// shorten cuts the results of earlier steps, keeping the mark that ends what
// others wrote.
func shorten(messages []aiv1.Message) {
	for i, m := range messages {
		if m.Role != "tool" || utf8.RuneCountInString(m.Content) <= maxOld+100 {
			continue
		}
		end := ""
		if at := strings.LastIndex(m.Content, "<<<END "); at >= 0 {
			end, _, _ = strings.Cut(m.Content[at:], "\n")
		}
		messages[i].Content = clipRunes(m.Content, maxOld) + " […]\n" + end
	}
}

// finish asks for the words when there are none yet, twice at most.
func finish(ctx context.Context, model Model, name string, messages []aiv1.Message, res Result) (Result, error) {
	messages = append(slices.Clip(messages), aiv1.Message{Role: "user", Content: answerNow})
	for try := 0; res.Text == "" && try < 2; try++ {
		a, err := model.Complete(ctx, llm.Request{Model: name, Messages: messages})
		res.Tokens += a.Tokens
		if err != nil {
			return res, err
		}
		res.Text = strings.TrimSpace(a.Text)
	}
	if res.Text == "" {
		return res, ErrEmpty
	}
	return res, nil
}

// call runs the calls of one step, at most parallel at a time, and returns
// their results in the order asked.
func call(ctx context.Context, t Task, calls []aiv1.ToolCall) []aiv1.Message {
	out := make([]aiv1.Message, len(calls))
	slots := make(chan struct{}, parallel)
	t.Session.BeginStep()
	var wg sync.WaitGroup
	for i, c := range calls {
		if t.Progress != nil {
			t.Progress(Step{Tool: c.Name, Detail: detail(c.Arguments)})
		}
		wg.Add(1)
		slots <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-slots }()
			out[i] = aiv1.Message{Role: "tool", ToolCallID: c.ID, Content: safely(ctx, t.Session, c)}
		}()
	}
	wg.Wait()
	return out
}

// safely turns a panic in a tool into an error result.
func safely(ctx context.Context, s *tools.Session, c aiv1.ToolCall) (out string) {
	defer func() {
		if recover() != nil {
			out = "error: it did not work"
		}
	}()
	return s.Call(ctx, c.Name, c.Arguments)
}
