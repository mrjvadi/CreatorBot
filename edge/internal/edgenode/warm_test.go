package edgenode

import (
	"context"
	"errors"
	"io/fs"
	"slices"
	"sync"
	"testing"
	"time"
)

func TestTheWarmerTriesAgainAfterAFailureAndLaterForARenewal(t *testing.T) {
	var mu sync.Mutex
	loaded := map[string]int{}
	down := true
	w := newWarmer(func() []string { return []string{"a.test", "b.test", "none.test"} },
		func(_ context.Context, host string) error {
			mu.Lock()
			defer mu.Unlock()
			loaded[host]++
			switch {
			case host == "none.test":
				return fs.ErrNotExist
			case host == "b.test" && down:
				return errors.New("the main server does not answer")
			}
			return nil
		})
	at := time.Now()
	w.now = func() time.Time { return at }
	check := func(want ...int) {
		t.Helper()
		w.round(context.Background())
		if got := []int{loaded["a.test"], loaded["b.test"], loaded["none.test"]}; !slices.Equal(got, want) {
			t.Fatalf("loads %v, want %v", got, want)
		}
	}
	check(1, 1, 1)
	down = false
	check(1, 2, 1) // only the one that failed
	check(1, 2, 1)
	at = at.Add(warmAgain)
	check(2, 3, 2)
}
