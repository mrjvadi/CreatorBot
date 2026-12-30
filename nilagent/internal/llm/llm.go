// Package llm speaks the OpenAI-compatible chat API of the platform's 9router.
// No error of this package carries the key, the messages or the provider's
// text.
package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	aiv1 "github.com/mrjvadi/platform-contracts/ai/v1"
)

const (
	maxResponse = 4 << 20
	// DefaultAttempt bounds one try.
	DefaultAttempt = 60 * time.Second
)

// Error is a failed call. Class is one of "busy", "server", "timeout",
// "network", "refused" and "garbled"; it is what a run records. "busy" is a
// spent quota or a rate limit, and RetryAfter what the endpoint asked for.
type Error struct {
	Class      string
	Status     int
	RetryAfter time.Duration
	// bounds is a refusal that names one of the bounds of an answer.
	bounds bool
}

func (e *Error) Error() string { return fmt.Sprintf("llm: %s (status %d)", e.Class, e.Status) }

// Retryable reports a failure worth one more try. A limit is not one: asking
// again only spends it.
func (e *Error) Retryable() bool {
	return e.Class == "server" || e.Class == "timeout" || e.Class == "network"
}

// Request is one completion.
type Request struct {
	Model    string
	Messages []aiv1.Message
	Tools    []aiv1.Tool
}

// Answer is what the model wrote: text, tool calls or both.
type Answer struct {
	Text      string
	ToolCalls []aiv1.ToolCall
	Tokens    int64
}

// Client calls one endpoint.
type Client struct {
	base    string
	key     string
	http    *http.Client
	attempt time.Duration
	// Pause is waited before the second try.
	Pause time.Duration
	// plain is set once the endpoint refused the bounds on an answer: they are
	// not sent to it again.
	plain atomic.Bool
}

// The bounds sent with every request: an answer is short, and thinking is billed
// like writing.
const (
	maxTokens = 2000
	effort    = "low"
)

// New builds a Client. base ends before /chat/completions; attempt bounds one
// try.
func New(base, key string, attempt time.Duration) *Client {
	if attempt <= 0 {
		attempt = DefaultAttempt
	}
	return &Client{base: strings.TrimRight(base, "/"), key: key, attempt: attempt, Pause: time.Second,
		http: &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

// String hides the key from anything that prints a client.
func (c *Client) String() string { return "llm client" }

// GoString hides the key from %#v.
func (c *Client) GoString() string { return c.String() }

// Complete asks once and, when that failed in a way worth repeating, once more.
func (c *Client) Complete(ctx context.Context, r Request) (Answer, error) {
	a, err := c.try(ctx, r)
	var failed *Error
	if err == nil || !errors.As(err, &failed) || !failed.Retryable() {
		return a, err
	}
	select {
	case <-ctx.Done():
		return Answer{}, ctx.Err()
	case <-time.After(c.Pause):
	}
	return c.try(ctx, r)
}

func (c *Client) try(ctx context.Context, r Request) (Answer, error) {
	a, err := c.send(ctx, r, !c.plain.Load())
	var failed *Error
	// An endpoint that does not know the bounds says so once.
	if errors.As(err, &failed) && failed.bounds && !c.plain.Load() {
		if a, err = c.send(ctx, r, false); err == nil {
			c.plain.Store(true)
		}
	}
	return a, err
}

func (c *Client) send(ctx context.Context, r Request, bounded bool) (Answer, error) {
	out := wire(r)
	if bounded {
		out.MaxTokens, out.ReasoningEffort = maxTokens, effort
	}
	body, err := json.Marshal(out)
	if err != nil {
		return Answer{}, &Error{Class: "garbled"}
	}
	tctx, cancel := context.WithTimeout(ctx, c.attempt)
	defer cancel()
	res, err := c.do(tctx, http.MethodPost, "/chat/completions", body)
	if err != nil {
		return Answer{}, c.transport(ctx, tctx)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		err := refused(res.StatusCode, res.Header.Get("Retry-After"))
		if res.StatusCode == http.StatusBadRequest {
			err.bounds = bounded && namesABound(res.Body)
		}
		return Answer{}, err
	}
	a, err := parse(io.LimitReader(res.Body, maxResponse))
	if err != nil && tctx.Err() != nil {
		return Answer{}, c.transport(ctx, tctx)
	}
	return a, err
}

func (c *Client) do(ctx context.Context, method, path string, body []byte) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if c.key != "" {
		req.Header.Set("Authorization", "Bearer "+c.key)
	}
	return c.http.Do(req)
}

// transport classifies a request that got no answer. When the caller's own
// context ended, that is the error.
func (c *Client) transport(ctx, attempt context.Context) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if attempt.Err() != nil {
		return &Error{Class: "timeout"}
	}
	return &Error{Class: "network"}
}

// retryAfter reads the header in either of its forms; 0 when it says nothing.
func retryAfter(header string, now time.Time) time.Duration {
	if seconds, err := strconv.Atoi(strings.TrimSpace(header)); err == nil {
		return max(time.Duration(seconds)*time.Second, 0)
	}
	if at, err := http.ParseTime(header); err == nil {
		return max(at.Sub(now), 0)
	}
	return 0
}

// namesABound reads a refusal for the name of a bound; its words go nowhere.
func namesABound(body io.Reader) bool {
	raw, err := io.ReadAll(io.LimitReader(body, 4096))
	if err != nil {
		return false
	}
	text := strings.ToLower(string(raw))
	return strings.Contains(text, "max_tokens") || strings.Contains(text, "reasoning")
}

func refused(status int, wait string) *Error {
	switch {
	case status == http.StatusTooManyRequests || status == http.StatusPaymentRequired:
		return &Error{Class: "busy", Status: status, RetryAfter: retryAfter(wait, time.Now())}
	case status == http.StatusRequestTimeout:
		return &Error{Class: "timeout", Status: status}
	case status >= 500:
		return &Error{Class: "server", Status: status}
	}
	return &Error{Class: "refused", Status: status}
}

// Models lists the model ids the endpoint offers.
func (c *Client) Models(ctx context.Context) ([]string, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	res, err := c.do(ctx, http.MethodGet, "/models", nil)
	if err != nil {
		return nil, &Error{Class: "network"}
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return nil, refused(res.StatusCode, "")
	}
	var list struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, maxResponse)).Decode(&list); err != nil {
		return nil, &Error{Class: "garbled", Status: res.StatusCode}
	}
	out := []string{}
	for _, m := range list.Data {
		out = append(out, m.ID)
	}
	return out, nil
}
