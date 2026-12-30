// Package instance is one running copy of a product, owned by one subscriber.
//
// Creator owns the instance's lifecycle — what state it should be in and why.
// It does not own the container. Pulling an image, starting it, setting its
// memory limit and watching it are agentmanager's job, and creator never makes
// a Docker decision (CB-03). What creator says is "this instance should be
// running on that server"; what agentmanager reports back is whether it is.
//
// That split is why the state here has two halves: a desired state creator
// sets, and an observed state agentmanager reports. They disagree all the time
// — during provisioning, during a restart, whenever a server is down — and the
// disagreement is exactly the information a reconciler needs.
package instance

import (
	"fmt"
	"time"

	"github.com/mrjvadi/creator/internal/catalog"
	"github.com/mrjvadi/creator/internal/subscription"
)

// ID identifies an instance.
type ID string

// ServerID identifies the machine an instance is placed on.
type ServerID string

// Desired is the state creator wants the instance to be in.
type Desired string

const (
	// DesiredRunning — it should be up.
	DesiredRunning Desired = "running"

	// DesiredStopped — it should be down but kept, with its data intact. An
	// operator suspension lands here. A subscription in its grace period does
	// not: grace means the service keeps working while the customer pays late,
	// so a grace-period instance stays running.
	DesiredStopped Desired = "stopped"

	// DesiredRemoved — it should be gone, data included.
	DesiredRemoved Desired = "removed"
)

// Observed is what agentmanager last reported.
type Observed string

const (
	// ObservedUnknown — nothing has been heard yet, or the report is stale.
	// It is the zero value on purpose: never having heard from a server must
	// not read as "fine".
	ObservedUnknown Observed = "unknown"

	// ObservedProvisioning — being created.
	ObservedProvisioning Observed = "provisioning"

	// ObservedRunning — up.
	ObservedRunning Observed = "running"

	// ObservedStopped — down, still present.
	ObservedStopped Observed = "stopped"

	// ObservedFailed — it could not be started, or it died and did not come
	// back.
	ObservedFailed Observed = "failed"

	// ObservedGone — no longer present on the server.
	ObservedGone Observed = "gone"
)

// Instance is one deployed copy of a product version.
type Instance struct {
	ID           ID
	Subscription subscription.ID
	Product      catalog.ProductID

	// Version is what this instance actually runs. It changes only when the
	// owner renews onto a newer release — never underneath them.
	Version catalog.VersionID

	// Server is where it is placed. Empty until placement has chosen one.
	Server ServerID

	Desired  Desired
	Observed Observed

	// ObservedAt is when the report arrived. A report old enough to be
	// meaningless is treated as no report at all — see Health.
	ObservedAt time.Time

	// FailureReason carries the last failure agentmanager reported, for an
	// operator to read.
	FailureReason string

	// Title and Username are what the renter calls it and the bot's @name:
	// display, nothing else.
	Title    string
	Username string

	// Free is whether the plan it was sold on is free; PlatformSlots is how
	// many membership buttons the platform owns on it. A free instance
	// keeps at least one (the main sponsor); an operator may raise either.
	Free          bool
	PlatformSlots int

	// AdminURL is where the instance's admin panel listens, as reported by
	// agentmanager. Internal network only.
	AdminURL string

	// PublicUpstream is where the instance's public surface listens, as the
	// edge reaches it. Internal network only; empty for a product with none.
	PublicUpstream string

	// PublicID is the instance's uuid for everything a customer sees; ID is
	// the platform's own and is never shown to them. Set only on the Owned
	// read; random, never changes.
	PublicID string

	CreatedAt time.Time
	UpdatedAt time.Time
}

// New creates an instance that should be running but has not been placed yet.
func New(id ID, sub subscription.ID, product catalog.ProductID, version catalog.VersionID, at time.Time) (Instance, error) {
	switch {
	case id == "":
		return Instance{}, fmt.Errorf("instance: id is required")
	case sub == "":
		return Instance{}, fmt.Errorf("instance: subscription is required")
	case product == "":
		return Instance{}, fmt.Errorf("instance: product is required")
	case version == "":
		return Instance{}, fmt.Errorf("instance: version is required")
	case at.IsZero():
		return Instance{}, fmt.Errorf("instance: time is required")
	}
	return Instance{
		ID:           id,
		Subscription: sub,
		Product:      product,
		Version:      version,
		Desired:      DesiredRunning,
		Observed:     ObservedUnknown,
		CreatedAt:    at,
		UpdatedAt:    at,
	}, nil
}

// PlaceOn records which server the instance belongs to.
//
// An instance is placed once. Moving it to another machine is a different
// operation with its own data question — copy, or start empty? — and silently
// re-placing would answer that question by losing the data.
func (i Instance) PlaceOn(server ServerID, at time.Time) (Instance, error) {
	if server == "" {
		return i, fmt.Errorf("instance %q: server is required", i.ID)
	}
	if i.Server != "" && i.Server != server {
		return i, fmt.Errorf("instance %q is already placed on %q; moving it is a separate operation", i.ID, i.Server)
	}
	out := i
	out.Server = server
	out.UpdatedAt = at
	return out, nil
}

// Want sets the desired state.
//
// Removal is final: once creator has said an instance should be gone, asking
// for it back would mean reviving something whose data may already have been
// deleted. A new instance is the honest answer.
func (i Instance) Want(d Desired, at time.Time) (Instance, error) {
	switch d {
	case DesiredRunning, DesiredStopped, DesiredRemoved:
	default:
		return i, fmt.Errorf("instance %q: unknown desired state %q", i.ID, d)
	}
	if i.Desired == DesiredRemoved && d != DesiredRemoved {
		return i, fmt.Errorf("instance %q was removed; create a new instance instead of reviving it", i.ID)
	}
	out := i
	out.Desired = d
	out.UpdatedAt = at
	return out, nil
}

// Report records what agentmanager observed.
func (i Instance) Report(o Observed, reason string, at time.Time) (Instance, error) {
	switch o {
	case ObservedUnknown, ObservedProvisioning, ObservedRunning, ObservedStopped, ObservedFailed, ObservedGone:
	default:
		return i, fmt.Errorf("instance %q: unknown observed state %q", i.ID, o)
	}
	// An out-of-order report is dropped rather than applied. Reports arrive
	// over a message bus, so a slow one can land after a newer one, and
	// applying it would make a running instance look failed again.
	if !i.ObservedAt.IsZero() && at.Before(i.ObservedAt) {
		return i, nil
	}
	out := i
	out.Observed = o
	out.ObservedAt = at
	out.FailureReason = reason
	out.UpdatedAt = at
	return out, nil
}

// Health is a reconciler's verdict about one instance.
type Health string

const (
	// HealthConverged — observed matches desired.
	HealthConverged Health = "converged"

	// HealthConverging — the two differ but the instance is on its way, e.g.
	// provisioning toward running.
	HealthConverging Health = "converging"

	// HealthDiverged — the two differ and nothing is moving them together.
	// This is the state that needs an action.
	HealthDiverged Health = "diverged"

	// HealthStale — no recent report. Not the same as diverged: the instance
	// may be perfectly fine and the server merely quiet. Saying so plainly
	// keeps a reporting outage from being read as a fleet-wide failure.
	HealthStale Health = "stale"
)

// Health compares desired with observed, treating a report older than maxAge as
// no report at all.
func (i Instance) Health(now time.Time, maxAge time.Duration) Health {
	if i.Observed == ObservedUnknown || i.ObservedAt.IsZero() {
		return HealthStale
	}
	if now.Sub(i.ObservedAt) > maxAge {
		return HealthStale
	}

	switch i.Desired {
	case DesiredRunning:
		switch i.Observed {
		case ObservedRunning:
			return HealthConverged
		case ObservedProvisioning:
			return HealthConverging
		default:
			return HealthDiverged
		}
	case DesiredStopped:
		switch i.Observed {
		case ObservedStopped, ObservedGone:
			return HealthConverged
		default:
			return HealthDiverged
		}
	case DesiredRemoved:
		if i.Observed == ObservedGone {
			return HealthConverged
		}
		return HealthDiverged
	}
	return HealthDiverged
}

// DesiredFor returns the state an instance should be in given its
// subscription, which is the only thing that decides it.
//
// Creator derives this rather than letting a caller set it by hand, so that
// "why is this bot off?" always has the same answer: because its subscription
// says so.
func DesiredFor(s subscription.Subscription, now time.Time) Desired {
	switch s.StateAt(now) {
	case subscription.StateActive, subscription.StateGrace:
		return DesiredRunning
	case subscription.StateExpired, subscription.StateCancelled:
		return DesiredRemoved
	default:
		return DesiredStopped
	}
}
