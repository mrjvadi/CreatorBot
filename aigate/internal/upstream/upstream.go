// Package upstream speaks the OpenAI-compatible chat API to whichever provider
// an alias points at. Nothing of a provider's error text, the key or the
// messages ever leaves it in an error.
package upstream

import (
	"fmt"

	aiv1 "github.com/mrjvadi/platform-contracts/ai/v1"
)

// Kinds of provider.
const (
	// KindOpenRouter reports the real cost and accepts a price cap.
	KindOpenRouter = "openrouter"
	// KindCompatible is any other OpenAI-compatible endpoint, 9router among
	// them. It is priced from the price table.
	KindCompatible = "compatible"
)

// Endpoint is one configured provider.
type Endpoint struct {
	Name string `json:"name"`
	Kind string `json:"kind"`
	// BaseURL ends before /chat/completions.
	BaseURL string `json:"base_url"`
	APIKey  string `json:"api_key"`
}

// String hides the key from anything that prints an endpoint.
func (e Endpoint) String() string { return "upstream " + e.Name }

// GoString hides the key from %#v.
func (e Endpoint) GoString() string { return e.String() }

// Target is one endpoint and the model name to ask it for.
type Target struct {
	Upstream string
	Model    string
}

// Call is one completion request.
type Call struct {
	Targets  []Target // the first, then an optional second
	Messages []aiv1.Message
	Tools    []aiv1.Tool
	// MaxOutput bounds the answer's tokens.
	MaxOutput int
	// Price caps, nano-USD per million tokens, for providers that accept one.
	MaxInNanoUSDPerMTok  int64
	MaxOutNanoUSDPerMTok int64
}

// Answer is what the provider generated.
type Answer struct {
	Target       Target
	Text         string
	ToolCalls    []aiv1.ToolCall
	FinishReason string
	// HasUsage is false when the provider reported no token counts.
	HasUsage     bool
	InputTokens  int64
	OutputTokens int64
	// CostUSD is the real cost as decimal text, "" when the provider does not
	// report one that can be billed from.
	CostUSD string
}

// Usable reports whether the token counts can price this answer.
func (a Answer) Usable() bool {
	return a.HasUsage && a.InputTokens > 0 && (a.OutputTokens > 0 || a.Empty())
}

// Empty reports an answer with nothing to give the caller.
func (a Answer) Empty() bool { return a.Text == "" && len(a.ToolCalls) == 0 }

// Class says what a failure means for money.
type Class int

const (
	// NotBilled — the provider refused before generating anything.
	NotBilled Class = iota + 1
	// Unknown — the request may have been generated and billed to us.
	Unknown
)

// Error is a failed call. It carries no provider text.
type Error struct {
	Class  Class
	Status int
}

func (e *Error) Error() string {
	return fmt.Sprintf("upstream: call failed (class %d, status %d)", e.Class, e.Status)
}
