package llm

import (
	"encoding/json"
	"io"
	"strconv"

	aiv1 "github.com/mrjvadi/platform-contracts/ai/v1"
)

type wireFunction struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	Parameters  json.RawMessage `json:"parameters,omitempty"`
	Arguments   string          `json:"arguments,omitempty"`
}

type wireTool struct {
	ID       string       `json:"id,omitempty"`
	Type     string       `json:"type"`
	Function wireFunction `json:"function"`
}

type wireMessage struct {
	Role       string     `json:"role"`
	Content    string     `json:"content"`
	ToolCalls  []wireTool `json:"tool_calls,omitempty"`
	ToolCallID string     `json:"tool_call_id,omitempty"`
}

type wireRequest struct {
	Model    string        `json:"model"`
	Messages []wireMessage `json:"messages"`
	Tools    []wireTool    `json:"tools,omitempty"`
	Stream   bool          `json:"stream"`
	// The bounds on the answer, left out for an endpoint that refuses them.
	MaxTokens       int    `json:"max_tokens,omitempty"`
	ReasoningEffort string `json:"reasoning_effort,omitempty"`
}

func wire(r Request) wireRequest {
	out := wireRequest{Model: r.Model, Messages: make([]wireMessage, 0, len(r.Messages))}
	for _, m := range r.Messages {
		w := wireMessage{Role: m.Role, Content: m.Content, ToolCallID: m.ToolCallID}
		for _, c := range m.ToolCalls {
			w.ToolCalls = append(w.ToolCalls, wireTool{ID: c.ID, Type: "function", Function: wireFunction{Name: c.Name, Arguments: c.Arguments}})
		}
		out.Messages = append(out.Messages, w)
	}
	for _, t := range r.Tools {
		out.Tools = append(out.Tools, wireTool{Type: "function", Function: wireFunction{Name: t.Name, Description: t.Description, Parameters: t.Parameters}})
	}
	return out
}

func parse(body io.Reader) (Answer, error) {
	var w struct {
		Choices []struct {
			Message wireMessage `json:"message"`
		} `json:"choices"`
		Usage struct {
			Prompt     int64 `json:"prompt_tokens"`
			Completion int64 `json:"completion_tokens"`
		} `json:"usage"`
	}
	if err := json.NewDecoder(body).Decode(&w); err != nil || len(w.Choices) == 0 {
		return Answer{}, &Error{Class: "garbled", Status: 200}
	}
	m := w.Choices[0].Message
	a := Answer{Text: m.Content, Tokens: max(w.Usage.Prompt, 0) + max(w.Usage.Completion, 0)}
	for i, t := range m.ToolCalls {
		id := t.ID
		if id == "" {
			id = "call_" + strconv.Itoa(i)
		}
		a.ToolCalls = append(a.ToolCalls, aiv1.ToolCall{ID: id, Name: t.Function.Name, Arguments: t.Function.Arguments})
	}
	return a, nil
}
