package llm

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"time"
)

// Completer answers a conversation.
type Completer interface {
	Complete(ctx context.Context, r Request) (Answer, error)
}

const (
	// firstPause grows twofold to longestPause while the limit stays; what the
	// endpoint asks for is honoured up to longestAsked.
	firstPause   = 30 * time.Second
	longestPause = 15 * time.Minute
	longestAsked = time.Hour
)

// Gate keeps an endpoint that said its limit is reached from being asked until
// the pause is over. The zero value is open for calls.
type Gate struct {
	mu      sync.Mutex
	until   time.Time
	since   time.Time
	strikes int
}

// Pass reports whether a call may be made now. After a pause one call goes
// through to find out; the others wait for its answer.
func (g *Gate) Pass(now time.Time) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if now.Before(g.until) {
		return false
	}
	if g.strikes > 0 {
		g.until = now.Add(firstPause)
	}
	return true
}

// Down reports whether calls are being held back.
func (g *Gate) Down(now time.Time) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return now.Before(g.until)
}

// Since is when the limit was first met, zero when the last call was answered.
func (g *Gate) Since() time.Time {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.since
}

// Note takes what a call came to. It reports the start of an outage.
func (g *Gate) Note(err error, now time.Time) (began bool) {
	var limit *Error
	g.mu.Lock()
	defer g.mu.Unlock()
	switch {
	case err == nil:
		g.until, g.since, g.strikes = time.Time{}, time.Time{}, 0
	case errors.As(err, &limit) && limit.Class == "busy":
		// Calls already under way when the pause began do not lengthen it.
		if g.strikes == 0 || !now.Before(g.until.Add(-firstPause)) {
			g.strikes++
		}
		wait := min(firstPause<<min(g.strikes-1, 10), longestPause)
		if limit.RetryAfter > 0 {
			wait = min(limit.RetryAfter, longestAsked)
		}
		g.until = now.Add(wait)
		if g.since.IsZero() {
			g.since, began = now, true
		}
	}
	return began
}

// Limited is the error of a call held back.
func Limited() error { return &Error{Class: "busy", Status: http.StatusTooManyRequests} }

// Breaker is a Completer behind a Gate. Everything that calls the model goes
// through one, so that nothing hammers a spent quota.
type Breaker struct {
	Next Completer
	Gate Gate
	Now  func() time.Time
	// Opened is told once when an outage begins; it may be nil.
	Opened func(since time.Time)
}

// Complete implements Completer.
func (b *Breaker) Complete(ctx context.Context, r Request) (Answer, error) {
	if !b.Gate.Pass(b.Now()) {
		return Answer{}, Limited()
	}
	a, err := b.Next.Complete(ctx, r)
	now := b.Now()
	if b.Gate.Note(err, now) && b.Opened != nil {
		b.Opened(now)
	}
	return a, err
}

// Down reports whether calls are being held back now.
func (b *Breaker) Down() bool { return b.Gate.Down(b.Now()) }

// Since is when the current outage began, zero when there is none.
func (b *Breaker) Since() time.Time { return b.Gate.Since() }
