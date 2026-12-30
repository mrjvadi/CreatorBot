package chat

import (
	"errors"

	aiv1 "github.com/mrjvadi/platform-contracts/ai/v1"
	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"

	"github.com/mrjvadi/aigate/internal/platform"
	"github.com/mrjvadi/aigate/internal/store"
)

// refuse is a refusal the caller can act on: a class and a reason, never text
// from an upstream or from a request.
func refuse(code errorsv1.Code, reason string) *errorsv1.Error {
	return errorsv1.New(code, reason).WithReason(reason).WithRetryable(false)
}

func denied(reason string) error { return refuse(errorsv1.CodeFailedPrecondition, reason) }

func busy(reason string) error {
	return refuse(errorsv1.CodeResourceExhausted, reason).WithRetryable(true)
}

func later(reason string) error { return refuse(errorsv1.CodeUnavailable, reason).WithRetryable(true) }

func badKey() error {
	return refuse(errorsv1.CodeUnauthenticated, aiv1.ReasonBadInstanceKey)
}

// refusalFor turns what Claim and the keeper report into a refusal. Anything
// else is passed on as an internal failure.
func refusalFor(err error) error {
	switch {
	case errors.Is(err, store.ErrRateLimited):
		return busy(aiv1.ReasonRateLimited)
	case errors.Is(err, store.ErrCeiling):
		return busy(aiv1.ReasonPlatformCeiling)
	case errors.Is(err, store.ErrDailyLimit):
		return denied(aiv1.ReasonDailyLimit)
	case errors.Is(err, platform.ErrInsufficient), errors.Is(err, store.ErrNoHold):
		return denied(aiv1.ReasonInsufficientBalance)
	}
	var e *errorsv1.Error
	if errors.As(err, &e) {
		return later(aiv1.ReasonWalletUnavailable)
	}
	return err
}
