package upstream

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"slices"
	"strings"
	"time"
)

// maxResponse bounds what is read from a provider.
const maxResponse = 4 << 20

// Client calls the configured providers.
type Client struct {
	endpoints map[string]Endpoint
	http      *http.Client
	attempt   time.Duration
	breaker   *breaker
}

// NewClient builds a client. attempt bounds one HTTP try; now drives the
// circuit breaker.
func NewClient(endpoints []Endpoint, attempt time.Duration, now func() time.Time) *Client {
	c := &Client{endpoints: map[string]Endpoint{}, attempt: attempt, breaker: newBreaker(now),
		http: &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	for _, e := range endpoints {
		c.endpoints[e.Name] = e
	}
	return c
}

// Knows reports whether a provider is configured.
func (c *Client) Knows(name string) bool { _, ok := c.endpoints[name]; return ok }

// Complete calls the first target. When that failed before anything was
// generated and is worth repeating, it tries once more: the second target when
// there is one, the same otherwise. Never a third time.
func (c *Client) Complete(ctx context.Context, call Call) (Answer, error) {
	targets := call.Targets
	if len(targets) == 0 {
		return Answer{}, &Error{Class: NotBilled}
	}
	if len(targets) == 1 {
		targets = []Target{targets[0], targets[0]}
	}
	var last error = &Error{Class: NotBilled}
	for _, t := range targets[:2] {
		a, retry, err := c.try(ctx, t, call)
		if err == nil || !retry {
			return a, err
		}
		last = err
	}
	return Answer{}, last
}

func (c *Client) try(ctx context.Context, t Target, call Call) (Answer, bool, error) {
	ep, ok := c.endpoints[t.Upstream]
	if !ok || !c.breaker.allow(t.Upstream) {
		return Answer{}, true, &Error{Class: NotBilled}
	}
	ctx, cancel := context.WithTimeout(ctx, c.attempt)
	defer cancel()
	req, err := newRequest(ctx, ep, t.Model, call)
	if err != nil {
		return Answer{}, false, &Error{Class: NotBilled}
	}
	res, err := c.http.Do(req)
	if err != nil {
		c.breaker.failed(t.Upstream)
		if neverSent(err) {
			return Answer{}, true, &Error{Class: NotBilled}
		}
		return Answer{}, false, &Error{Class: Unknown}
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		retry, err := c.refused(t.Upstream, res.StatusCode)
		return Answer{}, retry, err
	}
	a, err := parse(io.LimitReader(res.Body, maxResponse))
	if err != nil {
		c.breaker.failed(t.Upstream)
		return a, false, err
	}
	c.breaker.succeeded(t.Upstream)
	a.Target = t
	// Only OpenRouter reports what it really charges us. A proxy such as
	// 9router sends its own estimate, which must never reach a price.
	if ep.Kind != KindOpenRouter {
		a.CostUSD = ""
	}
	return a, false, nil
}

// refused classifies a status that arrived instead of an answer.
func (c *Client) refused(name string, status int) (retry bool, err error) {
	busy := []int{http.StatusTooManyRequests, http.StatusBadGateway, http.StatusServiceUnavailable}
	unsure := []int{http.StatusRequestTimeout, http.StatusInternalServerError, http.StatusGatewayTimeout}
	switch {
	case slices.Contains(busy, status):
		c.breaker.failed(name)
		return true, &Error{Class: NotBilled, Status: status}
	case slices.Contains(unsure, status):
		c.breaker.failed(name)
		return false, &Error{Class: Unknown, Status: status}
	}
	return false, &Error{Class: NotBilled, Status: status}
}

// neverSent reports a connection that was not made, so nothing can have been
// generated.
func neverSent(err error) bool {
	var op *net.OpError
	return errors.As(err, &op) && op.Op == "dial"
}

func newRequest(ctx context.Context, ep Endpoint, model string, call Call) (*http.Request, error) {
	body, err := json.Marshal(wire(ep.Kind, model, call))
	if err != nil {
		return nil, err
	}
	url := strings.TrimSuffix(ep.BaseURL, "/") + "/chat/completions"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+ep.APIKey)
	return req, nil
}
