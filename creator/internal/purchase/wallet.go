package purchase

import (
	"context"
	"encoding/json"
	"errors"
	agentv1 "github.com/mrjvadi/platform-contracts/agent/v1"
	"time"

	moneyv1 "github.com/mrjvadi/platform-contracts/money/v1"

	"github.com/mrjvadi/creator/internal/instance"
)

// Wallet is the slice of the wallet service creator needs.
//
// It is an interface declared here, by the consumer, rather than imported from
// the wallet. Creator has no business knowing what a ledger entry is, and the
// wallet has no business exporting a type shaped around creator's saga. When
// the NATS client lands it implements this; a test implements it in twenty
// lines. Neither module imports the other.
//
// Every method takes an idempotency key and every one of them must be safe to
// call twice with the same key. That is not a hope about the implementation —
// it is the contract, and the wallet's Post enforces it by replaying.
type Wallet interface {
	// PlaceHold reserves price against the buyer, moving it out of their
	// spendable balance without charging it.
	//
	// It returns ErrInsufficientFunds when the buyer cannot cover the price.
	// That is a normal outcome of a purchase, not a failure of the system, and
	// the saga turns it into a refused purchase rather than an error.
	PlaceHold(ctx context.Context, key, holdID, user string, price moneyv1.Positive) error

	// Capture takes the held amount, or part of it, and moves it to the
	// platform. Any remainder returns to the buyer.
	Capture(ctx context.Context, key, holdID, destination string, amount moneyv1.Positive) error

	// Release cancels a hold and returns the full amount to the buyer.
	Release(ctx context.Context, key, holdID string) error
}

// ErrInsufficientFunds reports that the buyer cannot cover the price.
//
// It is defined here, in creator's vocabulary, so the saga does not have to
// pattern-match on a string from another service. The NATS client maps the
// wallet's error code onto it — which is what errors/v1's stable codes are for.
var ErrInsufficientFunds = errors.New("purchase: the buyer cannot cover the price")

// Provisioner is the slice of agentmanager creator needs.
//
// Creator asks for an instance and is told, later, whether it came up. It does
// not pull images, set memory limits or start containers, and nothing in this
// interface would let it (CB-03).
type Provisioner interface {
	// Provision asks for an instance to be created on a server. It returns as
	// soon as the request is accepted; whether the instance actually came up
	// arrives later as a report.
	Provision(ctx context.Context, key string, req ProvisionRequest) error

	// Teardown asks for an instance to be removed from the server it was
	// placed on.
	Teardown(ctx context.Context, key, serverID, instanceID string) error

	// Status reports what the provisioner currently observes an instance to be
	// doing.
	//
	// The saga asks rather than waiting to be told, and it does so for one
	// specific reason: between asking for an instance and completing the
	// purchase, creator has no instance row for a report to land in. The
	// instances table hangs off subscriptions, and there is no subscription
	// until the purchase completes — because a subscription that exists before
	// the money is captured is a thing the customer has not paid for.
	//
	// Once the purchase completes, the instance is a row like any other and
	// reports drive it. This method covers the window before that, and only
	// that window.
	//
	// An instance the provisioner has never heard of is ObservedUnknown with no
	// error: asking about something that was never created is a normal thing
	// for a resumed saga to do.
	Status(ctx context.Context, serverID, instanceID string) (Status, error)
}

// Status is what the provisioner observes about an instance.
type Status struct {
	Observed instance.Observed

	// Reason is why, when Observed is failed.
	Reason string

	// AdminURL is where the instance's admin panel listens, once it is
	// running. Internal network only; the hub proxies to it.
	AdminURL string

	// PublicUpstream is where the instance's public surface listens, as the
	// edge reaches it; empty for a product with none. Internal network only.
	PublicUpstream string

	// ObservedAt is when the provisioner saw this, by the provisioner's clock.
	// Every observed_at comes from the observer's clock: a later report from
	// the same agent is compared against it, and creator's own clock may be
	// ahead of the agent's (REVIEW 3.2).
	ObservedAt time.Time
}

// ProvisionRequest is what creator asks agentmanager for.
type ProvisionRequest struct {
	InstanceID string
	ServerID   string

	// ArtifactRef is the approved image, resolved from the pinned version.
	// Creator passes it through; it never chooses or builds one.
	ArtifactRef string

	// Owner is who the instance belongs to, for agentmanager's own labelling.
	Owner string

	// What the product needs to be told about itself (product/v1).
	Product       string
	Version       string
	Subscription  string
	Settings      json.RawMessage
	Free          bool
	PlatformSlots int
	Title         string

	// MemoryMB is the container's memory limit: the same number placement
	// checked a server against. Zero means the agent's default.
	MemoryMB int64

	// PublicURL is the instance's canonical public base at birth — its default
	// subdomain, https://<slug>.<BOTS_DOMAIN> — which becomes the product's
	// PRODUCT_PUBLIC_URL. Empty when custom domains are off. It is derived
	// from the purchase id, so a resumed saga sends it unchanged.
	PublicURL string

	// Egress is how the instance reaches the outside; nil means directly.
	Egress *agentv1.Egress
}
