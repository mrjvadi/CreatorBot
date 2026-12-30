package run

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	productv1 "github.com/mrjvadi/platform-contracts/product/v1"
)

// waitFor polls Value until it satisfies ok.
func waitUsers(t *testing.T, u *UserCount, ok func(*int) bool) {
	t.Helper()
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); time.Sleep(time.Millisecond) {
		if ok(u.Value(context.Background())) {
			return
		}
	}
	t.Fatalf("count never arrived: %v", u.Value(context.Background()))
}

func TestUsersAreAbsentUntilKnownThenCachedForAMinute(t *testing.T) {
	var clock atomic.Int64
	var asked atomic.Int32
	var failing atomic.Bool
	u := &UserCount{now: func() time.Time { return time.Unix(clock.Load(), 0) }}
	if u.Value(context.Background()) != nil {
		t.Fatal("a count with no source")
	}
	clock.Store(1000)
	u.Set(func(context.Context) (int, error) {
		asked.Add(1)
		if failing.Load() {
			return 0, errors.New("database is away")
		}
		return 7, nil
	})
	waitUsers(t, u, func(v *int) bool { return v != nil && *v == 7 })
	clock.Store(1059)
	u.Value(context.Background())
	if asked.Load() != 1 {
		t.Fatalf("asked %d times within a minute", asked.Load())
	}
	failing.Store(true)
	clock.Store(1060)
	waitUsers(t, u, func(v *int) bool { return v == nil })
}

func TestHealthReportsUsersOnlyWhenKnownAndServing(t *testing.T) {
	h := &Health{}
	h.Users(func(context.Context) (int, error) { return 0, nil })
	h.Ready(func(context.Context) error { return nil })
	deadline := time.Now().Add(2 * time.Second)
	for {
		_, body := get(h, productv1.HealthPath)
		if body == `{"status":"ok","users":0}`+"\n" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("body %q", body)
		}
	}
	h.Stopping()
	if _, body := get(h, productv1.HealthPath); body != `{"status":"stopping"}`+"\n" {
		t.Fatalf("body %q", body)
	}
}
