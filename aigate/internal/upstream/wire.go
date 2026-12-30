package upstream

import (
	"encoding/json"
	"io"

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

type maxPrice struct {
	// USD per million tokens.
	Prompt     json.Number `json:"prompt"`
	Completion json.Number `json:"completion"`
}

type wireRequest struct {
	Model    string        `json:"model"`
	Messages []wireMessage `json:"messages"`
	Tools    []wireTool    `json:"tools,omitempty"`
	Stream   bool          `json:"stream"`
	// OpenRouter deprecated max_tokens; other providers mostly know only it.
	MaxTokens           int `json:"max_tokens,omitempty"`
	MaxCompletionTokens int `json:"max_completion_tokens,omitempty"`
	Provider            *struct {
		MaxPrice maxPrice `json:"max_price"`
	} `json:"provider,omitempty"`
}

func wire(kind, model string, call Call) wireRequest {
	r := wireRequest{Model: model, Messages: make([]wireMessage, 0, len(call.Messages))}
	for _, m := range call.Messages {
		r.Messages = append(r.Messages, wireMsg(m))
	}
	for _, t := range call.Tools {
		r.Tools = append(r.Tools, wireTool{Type: "function",
			Function: wireFunction{Name: t.Name, Description: t.Description, Parameters: t.Parameters}})
	}
	if kind != KindOpenRouter {
		r.MaxTokens = call.MaxOutput
		return r
	}
	r.MaxCompletionTokens = call.MaxOutput
	r.Provider = &struct {
		MaxPrice maxPrice `json:"max_price"`
	}{MaxPrice: maxPrice{Prompt: usd(call.MaxInNanoUSDPerMTok), Completion: usd(call.MaxOutNanoUSDPerMTok)}}
	return r
}

func wireMsg(m aiv1.Message) wireMessage {
	w := wireMessage{Role: m.Role, Content: m.Content, ToolCallID: m.ToolCallID}
	for _, c := range m.ToolCalls {
		w.ToolCalls = append(w.ToolCalls, wireTool{ID: c.ID, Type: "function",
			Function: wireFunction{Name: c.Name, Arguments: c.Arguments}})
	}
	return w
}

type wireResponse struct {
	Choices []struct {
		Message      wireMessage     `json:"message"`
		FinishReason string          `json:"finish_reason"`
		Error        json.RawMessage `json:"error"`
	} `json:"choices"`
	Usage *struct {
		PromptTokens     int64       `json:"prompt_tokens"`
		CompletionTokens int64       `json:"completion_tokens"`
		Cost             json.Number `json:"cost"`
	} `json:"usage"`
	Error json.RawMessage `json:"error"`
}

// parse reads a 200 answer. A body that stops early, or one with no choice, may
// still have been billed.
func parse(body io.Reader) (Answer, error) {
	var w wireResponse
	if err := json.NewDecoder(body).Decode(&w); err != nil {
		return Answer{}, &Error{Class: Unknown, Status: 200}
	}
	a := Answer{}
	if u := w.Usage; u != nil {
		a.HasUsage = true
		a.InputTokens, a.OutputTokens = max(u.PromptTokens, 0), max(u.CompletionTokens, 0)
		a.CostUSD = u.Cost.String()
	}
	if len(w.Choices) == 0 {
		return a, &Error{Class: Unknown, Status: 200}
	}
	c := w.Choices[0]
	a.Text, a.FinishReason = c.Message.Content, c.FinishReason
	for _, t := range c.Message.ToolCalls {
		a.ToolCalls = append(a.ToolCalls, aiv1.ToolCall{ID: t.ID, Name: t.Function.Name, Arguments: t.Function.Arguments})
	}
	if present(w.Error) || present(c.Error) {
		a.FinishReason = "error"
	}
	return a, nil
}

func present(raw json.RawMessage) bool { return len(raw) > 0 && string(raw) != "null" }

// usd writes nano-USD as a decimal number of USD.
func usd(nano int64) json.Number {
	return json.Number(formatNano(nano))
}
