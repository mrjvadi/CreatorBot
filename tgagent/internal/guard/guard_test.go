package guard

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/gotd/td/tgerr"

	"github.com/mrjvadi/tgagent/internal/home"
	"github.com/mrjvadi/tgagent/internal/toolerr"
)

func testGuard(cap time.Duration) (*Guard, *[]time.Duration, *time.Time) {
	var slept []time.Duration
	now := time.Unix(1000, 0)
	g := New(cap)
	g.Sleep = func(_ context.Context, d time.Duration) error { slept = append(slept, d); return nil }
	g.Now = func() time.Time { return now }
	g.Jitter = func(time.Duration) time.Duration { return 0 }
	return g, &slept, &now
}

func TestFloodWaitRetriesWithinCap(t *testing.T) {
	g, slept, _ := testGuard(60 * time.Second)
	calls := 0
	err := g.Do(context.Background(), func() error {
		calls++
		if calls == 1 {
			return tgerr.New(420, "FLOOD_WAIT_7")
		}
		return nil
	})
	if err != nil || calls != 2 {
		t.Fatalf("err=%v calls=%d", err, calls)
	}
	if len(*slept) != 1 || (*slept)[0] != 7*time.Second {
		t.Fatalf("slept %v", *slept)
	}
}

func TestFloodWaitAboveCapIsStructured(t *testing.T) {
	g, slept, _ := testGuard(60 * time.Second)
	calls := 0
	err := g.Do(context.Background(), func() error { calls++; return tgerr.New(420, "FLOOD_WAIT_300") })
	var te *toolerr.Error
	if !errors.As(err, &te) || te.Code != toolerr.FloodWait || te.RetryAfterSeconds != 300 {
		t.Fatalf("got %v", err)
	}
	if calls != 1 || len(*slept) != 0 {
		t.Fatal("must not sleep or retry above cap")
	}
}

func TestFloodWaitGivesUpAfterRetries(t *testing.T) {
	g, _, _ := testGuard(60 * time.Second)
	calls := 0
	err := g.Do(context.Background(), func() error { calls++; return tgerr.New(420, "FLOOD_WAIT_1") })
	var te *toolerr.Error
	if !errors.As(err, &te) || calls != maxFloodRetries+1 {
		t.Fatalf("err=%v calls=%d", err, calls)
	}
}

func TestOtherErrorsPassThrough(t *testing.T) {
	g, _, _ := testGuard(time.Minute)
	want := errors.New("boom")
	if err := g.Do(context.Background(), func() error { return want }); err != want {
		t.Fatal(err)
	}
}

func TestBucketWritesSlowerThanReads(t *testing.T) {
	g, slept, _ := testGuard(time.Minute)
	ctx := context.Background()
	// Writes: burst 2 free, third has to wait ~4s.
	for i := 0; i < 3; i++ {
		if err := g.Acquire(ctx, "send_message", Write); err != nil {
			t.Fatal(err)
		}
	}
	last := (*slept)[len(*slept)-1]
	if last < 3*time.Second {
		t.Fatalf("third write waited only %v", last)
	}
	// Reads: burst 8 without waiting.
	*slept = nil
	for i := 0; i < 8; i++ {
		_ = g.Acquire(ctx, "read_messages", Read)
	}
	for _, d := range *slept {
		if d > 0 {
			t.Fatalf("read waited %v", d)
		}
	}
}

func TestBucketRejectsHugeWait(t *testing.T) {
	g, _, _ := testGuard(time.Minute)
	g.Rates = map[Class]Rate{Write: {Burst: 1, Every: time.Hour}}
	_ = g.Acquire(context.Background(), "x", Write)
	err := g.Acquire(context.Background(), "x", Write)
	var te *toolerr.Error
	if !errors.As(err, &te) || te.RetryAfterSeconds == 0 {
		t.Fatalf("got %v", err)
	}
}

func TestRecipientCap(t *testing.T) {
	h := home.Home{Dir: t.TempDir()}
	r := NewRecipients(h, 2)
	day := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)
	r.now = func() time.Time { return day }
	for _, id := range []int64{1, 2, 1, 2} { // repeats are free
		if err := r.Reserve(id); err != nil {
			t.Fatal(err)
		}
	}
	err := r.Reserve(3)
	var te *toolerr.Error
	if !errors.As(err, &te) || te.Code != toolerr.RecipientCap {
		t.Fatalf("got %v", err)
	}
	// Persisted across instances, reset on the next day.
	r2 := NewRecipients(h, 2)
	r2.now = r.now
	if err := r2.Reserve(9); err == nil {
		t.Fatal("cap not persisted")
	}
	r.now = func() time.Time { return day.Add(24 * time.Hour) }
	if err := r.Reserve(3); err != nil {
		t.Fatal(err)
	}
}
