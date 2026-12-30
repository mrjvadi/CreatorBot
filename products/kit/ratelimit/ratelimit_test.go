package ratelimit_test

import (
	"testing"
	"time"

	"github.com/mrjvadi/products/kit/ratelimit"
)

func TestAKeyGetsItsBurstAndThenTheRateOnly(t *testing.T) {
	now := time.Unix(0, 0)
	l := ratelimit.New(1, 3, 10, func() time.Time { return now })
	for i := range 3 {
		if !l.Allow("a") {
			t.Fatal("refused within the burst", i)
		}
	}
	if l.Allow("a") {
		t.Fatal("allowed beyond the burst")
	}
	if !l.Allow("b") {
		t.Fatal("another key is affected")
	}
	now = now.Add(time.Second)
	if !l.Allow("a") || l.Allow("a") {
		t.Fatal("the rate is one per second")
	}
}

func TestTheNumberOfKeysStaysBounded(t *testing.T) {
	now := time.Unix(0, 0)
	l := ratelimit.New(0.001, 1, 4, func() time.Time { return now })
	for _, k := range []string{"a", "b", "c", "d", "e", "f"} {
		if !l.Allow(k) {
			t.Fatal("a new key was refused", k)
		}
	}
}
