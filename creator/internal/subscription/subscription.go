// Package subscription is what a buyer holds after paying: a fixed term that
// expires and can be renewed.
//
// Two details here are the ones that cause support tickets when they are wrong:
//
//   - Renewing early must not cost the customer the time they already paid for.
//     A renewal extends from the current expiry, not from now — unless the
//     subscription has already lapsed past its grace period, in which case
//     there is nothing left to extend and the new term starts now.
//   - Expiry is not deletion. An expired subscription keeps its instance for
//     the plan's grace period, so a customer who renews a day late still has
//     their data.
package subscription

import (
	"fmt"
	"time"

	"github.com/mrjvadi/creator/internal/catalog"
)

// ID identifies a subscription.
type ID string

// UserID identifies the buyer.
type UserID string

// State is where a subscription stands.
type State string

const (
	// StateActive — within its term.
	StateActive State = "active"

	// StateGrace — the term ended but the plan's grace period has not. The
	// instance is still there; the customer can renew and keep everything.
	StateGrace State = "grace"

	// StateExpired — term and grace both ended. The instance is due for
	// teardown.
	StateExpired State = "expired"

	// StateCancelled — ended deliberately, by the customer or an operator.
	// A cancelled subscription is never revived; renewing means buying again.
	StateCancelled State = "cancelled"
)

// Subscription is one purchased term of a plan.
type Subscription struct {
	ID   ID
	User UserID
	Plan catalog.PlanID

	// Version is the release this subscription was sold. It does not move when
	// the plan later points at a new version: an existing customer keeps the
	// build they bought until they renew.
	Version catalog.VersionID

	StartedAt time.Time
	ExpiresAt time.Time

	// GraceUntil is when the instance is actually due for teardown. It is
	// stored rather than derived so that changing a plan's grace period does
	// not retroactively move the deadline for subscriptions already sold.
	GraceUntil time.Time

	// Renewals counts how many terms have been added after the first.
	Renewals int

	CancelledAt time.Time
}

// Start creates a subscription for one term of a plan.
func Start(id ID, user UserID, plan catalog.Plan, version catalog.VersionID, at time.Time) (Subscription, error) {
	if id == "" {
		return Subscription{}, fmt.Errorf("subscription: id is required")
	}
	if user == "" {
		return Subscription{}, fmt.Errorf("subscription: user is required")
	}
	if err := plan.Validate(); err != nil {
		return Subscription{}, err
	}
	if version == "" {
		return Subscription{}, fmt.Errorf("subscription: version is required")
	}
	if at.IsZero() {
		return Subscription{}, fmt.Errorf("subscription: start time is required")
	}

	expires := at.Add(plan.Term.Duration())
	return Subscription{
		ID:         id,
		User:       user,
		Plan:       plan.ID,
		Version:    version,
		StartedAt:  at,
		ExpiresAt:  expires,
		GraceUntil: expires.Add(plan.GracePeriod()),
	}, nil
}

// StateAt reports where the subscription stands at a given moment.
//
// Cancellation is checked last, not first. Cancelling means "do not renew",
// not "stop now": someone who cancels mid-term keeps what they paid for until
// it runs out, and their instance keeps running through the grace period like
// anyone else's. Only once the paid time and the grace are both gone does the
// subscription read as cancelled rather than merely expired.
func (s Subscription) StateAt(now time.Time) State {
	switch {
	case now.Before(s.ExpiresAt):
		return StateActive
	case now.Before(s.GraceUntil):
		return StateGrace
	case !s.CancelledAt.IsZero():
		return StateCancelled
	default:
		return StateExpired
	}
}

// WillRenew reports whether this subscription is still eligible to be renewed.
// It is the question cancellation actually answers.
func (s Subscription) WillRenew() bool { return s.CancelledAt.IsZero() }

// IsRunnable reports whether the instance behind this subscription should be
// running. Grace counts: that is the whole point of a grace period.
func (s Subscription) IsRunnable(now time.Time) bool {
	st := s.StateAt(now)
	return st == StateActive || st == StateGrace
}

// Renew adds one more term.
//
// The new term starts from whichever is later: the current expiry, or now.
// That one rule gives the right answer in all three cases:
//
//   - Renewing early, with ten days left: those ten days are kept and a full
//     term is added on top. Paying sooner never costs the customer time.
//   - Renewing during grace: the paid term has already lapsed, so the new term
//     runs from the renewal. The grace days were a free courtesy, not days
//     deducted from what was just bought.
//   - Renewing long after lapsing: there is no term left to extend, and
//     back-dating one would hand the customer time they never paid for.
func (s Subscription) Renew(plan catalog.Plan, now time.Time) (Subscription, error) {
	if err := plan.Validate(); err != nil {
		return s, err
	}
	if plan.ID != s.Plan {
		return s, fmt.Errorf("subscription %q: cannot renew onto a different plan (%q vs %q); sell a new subscription instead",
			s.ID, plan.ID, s.Plan)
	}
	if !plan.Renewable {
		return s, fmt.Errorf("subscription %q: plan %q is not renewable", s.ID, plan.ID)
	}
	if !s.WillRenew() {
		return s, fmt.Errorf("subscription %q was cancelled and cannot be renewed; sell a new one", s.ID)
	}

	from := s.ExpiresAt
	if now.After(from) {
		from = now
	}
	next := s
	next.ExpiresAt = from.Add(plan.Term.Duration())
	next.GraceUntil = next.ExpiresAt.Add(plan.GracePeriod())
	next.Renewals++
	return next, nil
}

// Cancel ends a subscription deliberately.
//
// The term is not shortened: someone who cancels mid-term keeps what they paid
// for until it runs out. Cancelling means "do not renew", not "stop now".
func (s Subscription) Cancel(now time.Time) (Subscription, error) {
	if !s.CancelledAt.IsZero() {
		return s, fmt.Errorf("subscription %q is already cancelled", s.ID)
	}
	next := s
	next.CancelledAt = now
	return next, nil
}

// RemainingTerm reports how long is left before expiry, or zero once it has
// passed.
func (s Subscription) RemainingTerm(now time.Time) time.Duration {
	if now.After(s.ExpiresAt) {
		return 0
	}
	return s.ExpiresAt.Sub(now)
}
