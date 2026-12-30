package aiv1

import (
	"encoding/json"
	"fmt"
	"strings"
)

// Message roles.
const (
	RoleSystem    = "system"
	RoleUser      = "user"
	RoleAssistant = "assistant"
	RoleTool      = "tool"
)

// ToolCall is one call the model asks the caller to run.
type ToolCall struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Arguments is the JSON text the model wrote; the caller validates it.
	Arguments string `json:"arguments"`
}

// Message is one turn of the conversation.
type Message struct {
	Role    string `json:"role"`
	Content string `json:"content,omitempty"`
	// ToolCalls is set on an assistant turn that asked for tools.
	ToolCalls []ToolCall `json:"tool_calls,omitempty"`
	// ToolCallID names the call a tool turn answers.
	ToolCallID string `json:"tool_call_id,omitempty"`
}

// Tool is a function the model may ask for. The caller runs it; aigate never
// sees a product's data.
type Tool struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	Parameters  json.RawMessage `json:"parameters,omitempty"`
}

// InstanceAuth names the asking bot and proves it.
type InstanceAuth struct {
	Instance    string `json:"instance"`
	InstanceKey string `json:"instance_key"`
}

// Validate checks both are present.
func (a InstanceAuth) Validate() error {
	if strings.TrimSpace(a.Instance) == "" || a.InstanceKey == "" {
		return fmt.Errorf("aiv1: instance and instance_key are required")
	}
	return nil
}

// ChatRequest asks for one completion.
type ChatRequest struct {
	InstanceAuth
	// Key is the idempotency key: derived from the thing being answered (chat
	// and message id), never fresh per attempt.
	Key string `json:"key"`
	// Model is an alias the operator defined.
	Model    string    `json:"model"`
	Messages []Message `json:"messages"`
	Tools    []Tool    `json:"tools,omitempty"`
	// MaxOutputTokens bounds the answer; 0 means the alias's own cap.
	MaxOutputTokens int `json:"max_output_tokens,omitempty"`
}

// Validate checks the shape. Byte size is bounded by the transport's caller.
func (r ChatRequest) Validate() error {
	if err := r.InstanceAuth.Validate(); err != nil {
		return err
	}
	switch {
	case r.Key == "" || len(r.Key) > MaxKeyLen:
		return fmt.Errorf("aiv1: key is required and at most %d bytes", MaxKeyLen)
	case r.Model == "":
		return fmt.Errorf("aiv1: model is required")
	case len(r.Messages) == 0 || len(r.Messages) > MaxMessages:
		return fmt.Errorf("aiv1: 1..%d messages", MaxMessages)
	case len(r.Tools) > MaxTools:
		return fmt.Errorf("aiv1: at most %d tools", MaxTools)
	case r.MaxOutputTokens < 0:
		return fmt.Errorf("aiv1: negative max_output_tokens")
	}
	return r.validateParts()
}

func (r ChatRequest) validateParts() error {
	for _, m := range r.Messages {
		switch m.Role {
		case RoleSystem, RoleUser, RoleAssistant, RoleTool:
		default:
			return fmt.Errorf("aiv1: unknown message role")
		}
	}
	for _, t := range r.Tools {
		if t.Name == "" || (len(t.Parameters) > 0 && !json.Valid(t.Parameters)) {
			return fmt.Errorf("aiv1: a tool needs a name and valid JSON parameters")
		}
	}
	return nil
}

// Usage counts tokens.
type Usage struct {
	InputTokens  int64 `json:"input_tokens"`
	OutputTokens int64 `json:"output_tokens"`
}

// ChatReply is the answer: text, tool calls or both.
type ChatReply struct {
	Text      string     `json:"text,omitempty"`
	ToolCalls []ToolCall `json:"tool_calls,omitempty"`
	// FinishReason is "stop", "tool_calls", "length", "content_filter" or
	// "error" (cut off mid-answer).
	FinishReason string `json:"finish_reason"`
	Usage        Usage  `json:"usage"`
	// PriceNano is what this key costs the owner, in nano-TON.
	PriceNano int64 `json:"price_nano"`
	// Replayed marks an answer served again for the same key.
	Replayed bool `json:"replayed,omitempty"`
}

// StatusRequest asks about the calling instance.
type StatusRequest struct{ InstanceAuth }

// Balance states.
const (
	BalanceOK      = "ok"
	BalanceEmpty   = "empty"
	BalanceUnknown = "unknown"
)

// ModelPrice is one alias and what it costs the owner now.
type ModelPrice struct {
	Alias             string `json:"alias"`
	InputNanoPerMTok  int64  `json:"input_nano_per_mtok"`
	OutputNanoPerMTok int64  `json:"output_nano_per_mtok"`
	MaxOutputTokens   int    `json:"max_output_tokens"`
}

// StatusReply describes AI for one instance.
type StatusReply struct {
	// On is true when the owner and the operator both have it on.
	On bool `json:"on"`
	// Enabled is the owner's own switch and ServiceOn the operator's, so that
	// a screen can tell "you switched it off" from "the service is off".
	Enabled   bool `json:"enabled"`
	ServiceOn bool `json:"service_on"`
	// PricesAvailable is false while there is no current rate; Models then
	// carry no prices and chats are refused.
	PricesAvailable bool         `json:"prices_available"`
	Balance         string       `json:"balance"`
	BalanceNano     int64        `json:"balance_nano"`
	Models          []ModelPrice `json:"models"`
	DailyLimitNano  int64        `json:"daily_limit_nano,omitempty"`
	TodayNano       int64        `json:"today_nano"`
	MonthCalls      int64        `json:"month_calls"`
	MonthNano       int64        `json:"month_nano"`
	MonthUsage      Usage        `json:"month_usage"`
}
