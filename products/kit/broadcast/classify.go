package broadcast

import (
	"errors"
	"strings"
	"time"

	"github.com/mrjvadi/platform-sdk-go/tg"
)

type kind int

const (
	settled kind = iota // the person is done, with state
	retry               // nothing was delivered; wait and try again
	denied              // the bot itself is refused; stop
)

type verdict struct {
	kind  kind
	state State
	after time.Duration
}

// classify reads Telegram's answer. Only an answer that says Telegram refused
// is a sure failure: a broken connection or a server error may have delivered,
// so it is unknown and never repeated.
func classify(err error) verdict {
	if err == nil {
		return verdict{state: Sent}
	}
	if errors.Is(err, ErrPartly) {
		return verdict{state: Failed}
	}
	var api *tg.APIError
	if !errors.As(err, &api) {
		return verdict{state: Unknown}
	}
	switch {
	case api.IsTooManyRequests():
		return verdict{kind: retry, after: max(api.RetryAfter, time.Second)}
	case api.Code == 401:
		return verdict{kind: denied}
	case api.IsBlocked() || strings.Contains(api.Description, "user is deactivated"):
		return verdict{state: Blocked}
	case api.Code >= 500:
		return verdict{state: Unknown}
	}
	return verdict{state: Failed}
}
