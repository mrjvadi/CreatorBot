package agent

import (
	"context"
	"io"
	"net/http"
)

// HTTPProber is the real Prober.
type HTTPProber struct {
	client *http.Client
}

// NewHTTPProber returns a prober that never follows redirects: a health
// endpoint that redirects is not healthy, and following would let a product
// send the agent to an address of its choosing.
func NewHTTPProber() *HTTPProber {
	return &HTTPProber{client: &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

// Probe implements Prober. The body is drained to a small limit and dropped:
// only the status counts, and a body must never end up in a log (G-35).
func (p *HTTPProber) Probe(ctx context.Context, url string) (int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return 0, err
	}
	resp, err := p.client.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	return resp.StatusCode, nil
}
