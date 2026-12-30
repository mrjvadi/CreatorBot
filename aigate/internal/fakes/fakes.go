// Package fakes stands in for the wallet, creator and an upstream provider in
// tests. The wallet keeps the real one's rules for holds: a repeated command
// answers the same, a hold is settled once, a capture never exceeds it and the
// rest returns to the payer.
package fakes

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/mrjvadi/aigate/internal/platform"
)

var (
	errDown    = errors.New("fake: not answering")
	errSettled = errors.New("fake: hold settled differently")
	errUnknown = errors.New("fake: unknown hold")
)

type hold struct {
	payer            string
	amount, captured int64
	settled          bool
}

// Wallet is an in-memory ledger.
type Wallet struct {
	mu       sync.Mutex
	balance  map[string]int64
	holds    map[string]*hold
	revenue  int64
	captures int64
	down     bool
}

// NewWallet is empty.
func NewWallet() *Wallet { return &Wallet{balance: map[string]int64{}, holds: map[string]*hold{}} }

// Set gives a payer a balance.
func (w *Wallet) Set(payer string, nano int64) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.balance[payer] = nano
}

// SetDown makes every call fail.
func (w *Wallet) SetDown(v bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.down = v
}

// Balance is what the payer can spend.
func (w *Wallet) Balance(_ context.Context, payer string) (int64, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.down {
		return 0, errDown
	}
	return w.balance[payer], nil
}

// Revenue is the sum of the captures.
func (w *Wallet) Revenue() int64 {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.revenue
}

// Held is what sits in open holds.
func (w *Wallet) Held() int64 {
	w.mu.Lock()
	defer w.mu.Unlock()
	var n int64
	for _, h := range w.holds {
		if !h.settled {
			n += h.amount
		}
	}
	return n
}

// Hold reserves money.
func (w *Wallet) Hold(_ context.Context, id, payer string, nano int64) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	switch {
	case w.down:
		return errDown
	case w.holds[id] != nil:
		return nil
	case w.balance[payer] < nano:
		return platform.ErrInsufficient
	}
	w.balance[payer] -= nano
	w.holds[id] = &hold{payer: payer, amount: nano}
	return nil
}

// Capture takes part of a hold and returns the rest.
func (w *Wallet) Capture(_ context.Context, id string, nano int64) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	h := w.holds[id]
	switch {
	case w.down:
		return errDown
	case h == nil:
		return errUnknown
	case h.settled && h.captured == nano:
		return nil
	case h.settled || nano <= 0 || nano > h.amount:
		return errSettled
	}
	h.settled, h.captured = true, nano
	w.revenue += nano
	w.captures++
	w.balance[h.payer] += h.amount - nano
	return nil
}

// Release returns a whole hold.
func (w *Wallet) Release(_ context.Context, id string) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	h := w.holds[id]
	switch {
	case w.down:
		return errDown
	case h == nil || (h.settled && h.captured == 0):
		return nil
	case h.settled:
		return errSettled
	}
	h.settled = true
	w.balance[h.payer] += h.amount
	return nil
}

// Creator knows who owns which bot.
type Creator struct {
	mu   sync.Mutex
	bots map[string]platform.Instance
}

// NewCreator is empty.
func NewCreator() *Creator { return &Creator{bots: map[string]platform.Instance{}} }

// Add registers a running bot.
func (c *Creator) Add(id, owner string) { c.Put(id, platform.Instance{Owner: owner, Running: true}) }

// Put registers a bot.
func (c *Creator) Put(id string, v platform.Instance) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.bots[id] = v
}

// Instance answers like creator: another user's bot does not exist.
func (c *Creator) Instance(_ context.Context, id, user string) (platform.Instance, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	v, ok := c.bots[id]
	if !ok || (user != "" && v.Owner != user) {
		return platform.Instance{}, platform.ErrNotOwned
	}
	return v, nil
}

// Good is an answer with usage and a real cost.
const Good = `{"choices":[{"finish_reason":"stop","message":{"role":"assistant","content":"answer-text"}}],
"usage":{"prompt_tokens":100,"completion_tokens":50,"cost":0.0003}}`

// Upstream is a fake provider.
type Upstream struct {
	URL string

	mu      sync.Mutex
	status  int
	body    string
	calls   int
	lastReq map[string]any
	gate    chan struct{}
}

// NewUpstream serves Good until told otherwise.
func NewUpstream(t testing.TB) *Upstream {
	u := &Upstream{status: http.StatusOK, body: Good}
	s := httptest.NewServer(u)
	u.URL = s.URL
	t.Cleanup(s.Close)
	return u
}

// Answer sets what the next calls get.
func (u *Upstream) Answer(status int, body string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.status, u.body = status, body
}

// Block makes calls wait until release is called.
func (u *Upstream) Block() (release func()) {
	gate := make(chan struct{})
	u.mu.Lock()
	u.gate = gate
	u.mu.Unlock()
	return sync.OnceFunc(func() { close(gate) })
}

// Calls is how many requests arrived.
func (u *Upstream) Calls() int {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.calls
}

// Last is the last request body.
func (u *Upstream) Last() map[string]any {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.lastReq
}

// ServeHTTP answers a completion.
func (u *Upstream) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	u.mu.Lock()
	u.calls++
	u.lastReq = nil
	_ = json.Unmarshal(raw, &u.lastReq)
	status, body, gate := u.status, u.body, u.gate
	u.mu.Unlock()
	if gate != nil {
		select {
		case <-gate:
		case <-r.Context().Done():
			return
		}
	}
	w.WriteHeader(status)
	_, _ = io.WriteString(w, body)
}
