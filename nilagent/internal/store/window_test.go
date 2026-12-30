package store

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestFiveHourQuotaIsSharedAtomicAndResetsAtBoundary(t *testing.T) {
	s, ctx := open(t), context.Background()
	now := time.Date(2026, 12, 29, 22, 0, 0, 0, time.UTC)
	day := now.Format("2006-01-02")
	if _, err := s.Seen(ctx, ann, "Ann", "", now); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SeeGroup(ctx, -123, "g", "", day, now); err != nil {
		t.Fatal(err)
	}
	var allowed atomic.Int64
	var wg sync.WaitGroup
	for i := range 24 {
		wg.Add(1)
		go func(group bool) {
			defer wg.Done()
			var ok bool
			var err error
			if group {
				ok, err = s.SpendGroupWithWindow(ctx, -123, ann, day, 0, 0, 0, 5, now)
			} else {
				ok, err = s.SpendWithWindow(ctx, ann, day, 0, 5, now)
			}
			if err != nil && !errors.Is(err, ErrFiveHourLimit) {
				t.Error(err)
			}
			if ok {
				allowed.Add(1)
			}
		}(i%2 == 0)
	}
	wg.Wait()
	if allowed.Load() != 5 {
		t.Fatalf("allowed %d, want 5", allowed.Load())
	}
	for _, offset := range []time.Duration{2 * time.Hour, 5*time.Hour - time.Microsecond} {
		at := now.Add(offset)
		if ok, err := s.SpendWithWindow(ctx, ann, at.Format("2006-01-02"), 0, 5, at); ok || !errors.Is(err, ErrFiveHourLimit) {
			t.Fatalf("early reset at %v: %v %v", offset, ok, err)
		}
	}
	at := now.Add(5 * time.Hour)
	if ok, err := s.SpendWithWindow(ctx, ann, at.Format("2006-01-02"), 0, 5, at); !ok || err != nil {
		t.Fatalf("boundary: %v %v", ok, err)
	}
	if ok, err := s.SpendWithWindow(ctx, ann, day, 0, 0, now); !ok || err != nil {
		t.Fatalf("disabled: %v %v", ok, err)
	}
}

func TestFiveHourReservationRollsBackWhenOtherQuotasDeny(t *testing.T) {
	s, ctx, now := open(t), context.Background(), time.Now()
	day := now.Format("2006-01-02")
	if _, err := s.Seen(ctx, ann, "Ann", "", now); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SeeGroup(ctx, -123, "g", "", day, now); err != nil {
		t.Fatal(err)
	}
	if ok, err := s.Spend(ctx, ann, day, 1); !ok || err != nil {
		t.Fatal(ok, err)
	}
	if ok, err := s.SpendWithWindow(ctx, ann, day, 1, 1, now); ok || err != nil {
		t.Fatal(ok, err)
	}
	if ok, err := s.SpendGroup(ctx, -123, bob, day, 1, 0, 0); !ok || err != nil {
		t.Fatal(ok, err)
	}
	if ok, err := s.SpendGroupWithWindow(ctx, -123, ann, day, 1, 0, 0, 1, now); ok || err != nil {
		t.Fatal(ok, err)
	}
	if ok, err := s.SpendWithWindow(ctx, ann, day, 0, 1, now); !ok || err != nil {
		t.Fatalf("denials consumed window: %v %v", ok, err)
	}
}
