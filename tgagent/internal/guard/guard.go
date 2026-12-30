// Package guard holds the traffic safety nets: per-tool token buckets with
// jitter, the FLOOD_WAIT wrapper, and the daily new-recipient cap.
package guard

import (
	"context"
	"encoding/json"
	"errors"
	"math/rand/v2"
	"os"
	"sync"
	"time"

	"github.com/gotd/td/tgerr"

	"github.com/mrjvadi/tgagent/internal/home"
	"github.com/mrjvadi/tgagent/internal/toolerr"
)

// Class selects the bucket parameters of a tool.
type Class int

const (
	Read Class = iota
	Write
)

// Rate is a token bucket: Burst tokens, one refilled every Every.
type Rate struct {
	Burst int
	Every time.Duration
}

// DefaultRates: reads are generous, writes are deliberately slow.
var DefaultRates = map[Class]Rate{
	Read:  {Burst: 8, Every: 500 * time.Millisecond},
	Write: {Burst: 2, Every: 4 * time.Second},
}

// maxBucketWait: beyond this a call is rejected instead of sleeping.
const maxBucketWait = 30 * time.Second

// maxFloodRetries bounds FLOOD_WAIT retries of one call.
const maxFloodRetries = 3

type bucket struct {
	tokens float64
	last   time.Time
}

// Guard is safe for concurrent use.
type Guard struct {
	// Sleep and Now are replaceable in tests.
	Sleep func(ctx context.Context, d time.Duration) error
	Now   func() time.Time
	// Jitter returns a random duration in [0, max).
	Jitter func(max time.Duration) time.Duration

	FloodCap time.Duration
	// FloodCapFn, when set, is asked at every FLOOD_WAIT instead of using
	// FloodCap, so a policy or tag change applies without reconnecting.
	FloodCapFn func() time.Duration
	Rates      map[Class]Rate

	mu      sync.Mutex
	buckets map[string]*bucket
}

// New builds a Guard with real clock and sleep.
func New(floodCap time.Duration) *Guard {
	return &Guard{
		Sleep: sleepCtx,
		Now:   time.Now,
		Jitter: func(max time.Duration) time.Duration {
			if max <= 0 {
				return 0
			}
			return time.Duration(rand.Int64N(int64(max)))
		},
		FloodCap: floodCap,
		Rates:    DefaultRates,
		buckets:  map[string]*bucket{},
	}
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// Acquire takes one token of the tool's bucket (sleeping if needed) and adds
// a small jitter for writes.
func (g *Guard) Acquire(ctx context.Context, tool string, c Class) error {
	rate := g.Rates[c]
	g.mu.Lock()
	b := g.buckets[tool]
	now := g.Now()
	if b == nil {
		b = &bucket{tokens: float64(rate.Burst), last: now}
		g.buckets[tool] = b
	}
	b.tokens += float64(now.Sub(b.last)) / float64(rate.Every)
	if b.tokens > float64(rate.Burst) {
		b.tokens = float64(rate.Burst)
	}
	b.last = now
	var wait time.Duration
	if b.tokens < 1 {
		wait = time.Duration((1 - b.tokens) * float64(rate.Every))
		if wait > maxBucketWait {
			g.mu.Unlock()
			e := toolerr.New(toolerr.FloodWait, "local rate limit for %s; retry later", tool)
			e.RetryAfterSeconds = int(wait.Seconds()) + 1
			return e
		}
	}
	b.tokens-- // may go negative: the debt is paid by the wait below
	g.mu.Unlock()

	if c == Write {
		wait += g.Jitter(400 * time.Millisecond)
	}
	return g.Sleep(ctx, wait)
}

// Do runs fn, honouring FLOOD_WAIT: sleep and retry up to FloodCap, above it
// return a structured flood_wait error.
func (g *Guard) Do(ctx context.Context, fn func() error) error {
	for attempt := 0; ; attempt++ {
		err := fn()
		if err == nil {
			return nil
		}
		d, ok := tgerr.AsFloodWait(err)
		if !ok {
			return err
		}
		limit := g.FloodCap
		if g.FloodCapFn != nil {
			limit = g.FloodCapFn()
		}
		if d > limit || attempt >= maxFloodRetries {
			e := toolerr.New(toolerr.FloodWait, "Telegram asked to wait %ds (FLOOD_WAIT); not retrying", int(d.Seconds()))
			e.RetryAfterSeconds = int(d.Seconds())
			return e
		}
		if err := g.Sleep(ctx, d+g.Jitter(time.Second)); err != nil {
			return err
		}
	}
}

// Recipients enforces the per-UTC-day distinct recipient cap, persisted in
// recipients.json (ids only).
type Recipients struct {
	path string
	max  int
	now  func() time.Time
	mu   sync.Mutex
}

type recipientFile struct {
	Day string  `json:"day"`
	IDs []int64 `json:"ids"`
}

// NewRecipients builds the tracker.
func NewRecipients(h home.Home, max int) *Recipients {
	return &Recipients{path: h.Path("recipients.json"), max: max, now: time.Now}
}

// Reserve counts id as a recipient today. Repeat recipients are free.
func (r *Recipients) Reserve(id int64) error { return r.ReserveMax(id, r.max) }

// ReserveMax is Reserve with the cap supplied by the caller, so a policy edit
// applies to the next message without reconnecting.
func (r *Recipients) ReserveMax(id int64, max int) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	today := r.now().UTC().Format("2006-01-02")
	f := recipientFile{Day: today}
	if raw, err := os.ReadFile(r.path); err == nil {
		var old recipientFile
		if json.Unmarshal(raw, &old) == nil && old.Day == today {
			f = old
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	for _, x := range f.IDs {
		if x == id {
			return nil
		}
	}
	if len(f.IDs) >= max {
		return toolerr.New(toolerr.RecipientCap,
			"daily limit of %d distinct new recipients reached (anti-spam guard); raise max_new_recipients_per_day in policy.json if intended", max)
	}
	f.IDs = append(f.IDs, id)
	raw, _ := json.Marshal(f)
	return home.WriteAtomic(r.path, raw, 0o600)
}
