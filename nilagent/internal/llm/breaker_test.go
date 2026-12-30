package llm

import (
	"context"
	"testing"
	"time"
)

type answering struct {
	err   error
	calls int
}

func (a *answering) Complete(context.Context, Request) (Answer, error) {
	a.calls++
	return Answer{}, a.err
}

func TestASpentQuotaIsNotHammeredAndToldOnce(t *testing.T) {
	now := time.Unix(1_000_000, 0)
	next := &answering{err: &Error{Class: "busy", Status: 429}}
	told := 0
	b := &Breaker{Next: next, Now: func() time.Time { return now }, Opened: func(time.Time) { told++ }}
	ask := func() { _, _ = b.Complete(context.Background(), Request{}) }
	// An hour of a question every second.
	for range 3600 {
		ask()
		now = now.Add(time.Second)
	}
	if next.calls > 12 || told != 1 || b.Since().IsZero() {
		t.Errorf("%d calls, told %d times", next.calls, told)
	}
	next.err = nil
	now = now.Add(longestPause)
	ask()
	if b.Down() || !b.Since().IsZero() {
		t.Error("an answer did not close the outage")
	}
	next.err = &Error{Class: "busy", RetryAfter: 40 * time.Minute}
	ask()
	now = now.Add(39 * time.Minute)
	if !b.Down() {
		t.Error("Retry-After was not honoured")
	}
	next.err = &Error{Class: "server", Status: 500}
	other := &Breaker{Next: next, Now: b.Now}
	_, _ = other.Complete(context.Background(), Request{})
	if other.Down() {
		t.Error("another failure opened the breaker")
	}
}
