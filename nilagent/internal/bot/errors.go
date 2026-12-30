package bot

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/mrjvadi/platform-sdk-go/tg"
)

func retryAfter(err error) (time.Duration, bool) {
	var api *tg.APIError
	if errors.As(err, &api) && api.IsTooManyRequests() {
		return min(max(api.RetryAfter, time.Second), 30*time.Second), true
	}
	return 0, false
}

func badRequest(err error) bool {
	var api *tg.APIError
	return errors.As(err, &api) && api.Code == http.StatusBadRequest
}

func sleep(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return true
	case <-ctx.Done():
		return false
	}
}
