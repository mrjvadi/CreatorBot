package updateloop_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"slices"
	"testing"
	"time"

	"github.com/mrjvadi/platform-sdk-go/tg"

	"github.com/mrjvadi/products/kit/updateloop"
)

var quiet = slog.New(slog.NewTextHandler(io.Discard, nil))

func TestRunHandlesInOrderAndMovesTheOffset(t *testing.T) {
	ctx, stop := context.WithCancel(context.Background())
	var offsets, handled []int64
	polls := 0
	updateloop.Loop{Log: quiet,
		Poll: func(_ context.Context, offset int64) ([]tg.Update, error) {
			offsets = append(offsets, offset)
			polls++
			switch polls {
			case 1:
				return []tg.Update{{UpdateID: 4}, {UpdateID: 5}}, nil
			case 2:
				// a 429 is waited out, then polling goes on from the same place
				return nil, &tg.APIError{Code: 429, RetryAfter: time.Millisecond}
			}
			stop()
			return nil, errors.New("cancelled")
		},
		Handle: func(_ context.Context, u tg.Update) { handled = append(handled, u.UpdateID) },
	}.Run(ctx)
	if !slices.Equal(offsets, []int64{0, 6, 6}) || !slices.Equal(handled, []int64{4, 5}) {
		t.Fatal(offsets, handled)
	}
}

func TestGuardSurvivesAPanic(t *testing.T) {
	ran := false
	updateloop.Guard(context.Background(), nil, quiet, tg.Update{UpdateID: 1}, func() {
		ran = true
		panic("boom")
	})
	if !ran {
		t.Fatal("not run")
	}
}
