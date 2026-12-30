// Package purchase is the two-phase buy: reserve the money, build the thing,
// then either take the money or give it back.
//
// # Why two phases
//
// Buying involves two systems that cannot commit together: the wallet, which
// holds the money, and agentmanager, which starts the container. Any single
// ordering of "charge" and "provision" has a window where one has happened and
// the other has not — the customer is charged for a bot that never started, or
// runs a bot they never paid for.
//
// A hold closes that window. The money leaves the buyer's spendable balance
// immediately, so it cannot be spent twice while provisioning runs, but it does
// not reach the platform until the instance is actually up. If provisioning
// fails, the hold is released and the buyer is whole again. Nothing is ever
// charged for a service that does not exist.
//
// # Why every step is resumable
//
// A saga that crosses processes will be interrupted: a redeploy, a lost NATS
// reply, an operator restarting the service. So the saga stores its state after
// every step and can be resumed from any of them.
//
// The part that makes resuming safe is that every command it sends to the
// wallet carries a key derived from the purchase id — never a fresh random one.
// A resumed saga re-sends the identical command, and the wallet recognises the
// key and replays its original answer instead of charging again. The two pieces
// were designed for each other: the wallet's replay semantics exist so this
// saga can be dumb enough to simply retry.
package purchase

import (
	"encoding/json"
	"fmt"
	"time"

	moneyv1 "github.com/mrjvadi/platform-contracts/money/v1"

	"github.com/mrjvadi/creator/internal/catalog"
	"github.com/mrjvadi/creator/internal/subscription"
)

// ID identifies a purchase.
type ID string

// State is where a purchase stands.
type State string

const (
	// StateRequested — created, nothing has been asked of any other service.
	StateRequested State = "requested"

	// StateHeld — the wallet is holding the price. Nothing is charged yet.
	StateHeld State = "held"

	// StateProvisioning — an instance has been asked for. The hold still
	// stands.
	StateProvisioning State = "provisioning"

	// StateCompleted — the instance is up and the hold has been captured. This
	// is the only state in which the platform has the money.
	StateCompleted State = "completed"

	// StateRefused — the wallet would not hold the price, usually because the
	// buyer cannot cover it. Nothing moved.
	StateRefused State = "refused"

	// StateFailed — provisioning failed and the hold was released. The buyer
	// is whole; nothing was charged.
	StateFailed State = "failed"
)

// IsTerminal reports whether a purchase has finished, one way or another.
func (s State) IsTerminal() bool {
	return s == StateCompleted || s == StateRefused || s == StateFailed
}

// Kind says what a purchase buys: a new instance, or another term for one
// that exists.
type Kind string

const (
	// KindNew — a new subscription and a new instance.
	KindNew Kind = "new"

	// KindRenewal — one more term on an existing subscription. No instance is
	// provisioned; the money path is hold → capture, and the term is
	// extended in the same transaction as the capture is recorded.
	KindRenewal Kind = "renewal"
)

// Purchase is one attempt to buy one term of one plan.
type Purchase struct {
	ID   ID
	Kind Kind
	User subscription.UserID
	Plan catalog.PlanID

	// Free marks a purchase of a free plan: the saga skips the wallet. Price
	// is the zero value then.
	Free bool

	// Renews is the subscription a renewal extends. Empty for a new purchase.
	Renews subscription.ID

	// Package is the resource package this bot is created inside (empty for
	// an ordinary purchase). QuotaMB and QuotaCPU are what the bot counts for
	// in it, copied from the product when the bot was reserved.
	Package  string
	QuotaMB  int
	QuotaCPU int

	// Title and Username describe the bot the buyer is setting up, for
	// display: the title they typed and the bot's Telegram @username, which
	// the console resolved from the token before the purchase was created.
	Title    string
	Username string

	// Settings is the renter's product configuration (the bot token among
	// them), passed to the provisioner and never read here. The store
	// encrypts it at rest.
	Settings json.RawMessage

	// Version is pinned at the moment of purchase, so a release that lands
	// mid-provisioning does not change what the buyer receives.
	Version catalog.VersionID

	// Price is what was quoted when the purchase was created. It is stored
	// rather than re-read from the plan, so a price change between the quote
	// and the capture cannot charge the buyer something they did not agree to.
	Price moneyv1.Positive

	State State

	// Subscription is set once the purchase completes.
	Subscription subscription.ID

	// Instance is set once provisioning has been asked for.
	Instance string

	// Server is the machine this purchase was placed on, pinned at the moment
	// provisioning was asked for.
	//
	// It is stored rather than re-derived because a retry must re-send the
	// *identical* request. Running placement again on resume could pick a
	// different machine, and a provisioner that deduplicates on the request
	// rather than on the key would then have two containers for one purchase.
	// Pinning is what keeps the retry byte-identical, which is the same reason
	// the wallet keys below are derived rather than generated.
	Server string

	// Failure records why a refused or failed purchase ended that way, for the
	// buyer and for support. It is never a raw internal error.
	Failure string

	CreatedAt time.Time
	UpdatedAt time.Time
}

// New creates a purchase in the requested state, from an offer that has already
// been checked as sellable.
func New(id ID, user subscription.UserID, offer catalog.Offer, at time.Time) (Purchase, error) {
	if id == "" {
		return Purchase{}, fmt.Errorf("purchase: id is required")
	}
	if user == "" {
		return Purchase{}, fmt.Errorf("purchase: user is required")
	}
	if at.IsZero() {
		return Purchase{}, fmt.Errorf("purchase: time is required")
	}
	if err := offer.Sellable(); err != nil {
		return Purchase{}, err
	}
	return Purchase{
		ID:        id,
		Kind:      KindNew,
		User:      user,
		Plan:      offer.Plan.ID,
		Version:   offer.Version.ID,
		Price:     offer.Plan.Price,
		Free:      offer.Plan.Free,
		State:     StateRequested,
		CreatedAt: at,
		UpdatedAt: at,
	}, nil
}

// NewRenewal creates a purchase of one more term for an existing
// subscription. The plan is the subscription's own — a renewal never moves a
// customer to another plan — and the version is the plan's current one:
// renewing is the one moment an instance moves to a newer release.
func NewRenewal(id ID, sub subscription.Subscription, offer catalog.Offer, at time.Time) (Purchase, error) {
	p, err := New(id, sub.User, offer, at)
	if err != nil {
		return Purchase{}, err
	}
	switch {
	case sub.ID == "":
		return Purchase{}, fmt.Errorf("purchase: a renewal needs a subscription")
	case sub.Plan != offer.Plan.ID:
		return Purchase{}, fmt.Errorf("purchase: subscription %q is on plan %q, not %q", sub.ID, sub.Plan, offer.Plan.ID)
	case !offer.Plan.Renewable:
		return Purchase{}, fmt.Errorf("purchase: plan %q is not renewable", offer.Plan.ID)
	case !sub.WillRenew():
		return Purchase{}, fmt.Errorf("purchase: subscription %q was cancelled", sub.ID)
	}
	p.Kind = KindRenewal
	p.Renews = sub.ID
	return p, nil
}

// ── the keys that make a retry safe ────────────────────────────────────────

// HoldID is the reservation this purchase owns in the wallet.
//
// Derived from the purchase id, never generated: a resumed saga must ask about
// the same hold it placed, not open a second one.
func (p Purchase) HoldID() string { return "purchase:" + string(p.ID) }

// HoldKey, CaptureKey and ReleaseKey are the idempotency keys for the three
// commands this saga sends to the wallet.
//
// Each is a pure function of the purchase id and the step, so re-sending a
// command after a crash sends a byte-identical request. The wallet sees a key
// it has already honoured and replays its original answer. That is the entire
// mechanism protecting a buyer from being charged twice by a retry — and it
// only works because these are derived, not random.
func (p Purchase) HoldKey() string    { return "purchase:" + string(p.ID) + ":hold" }
func (p Purchase) CaptureKey() string { return "purchase:" + string(p.ID) + ":capture" }
func (p Purchase) ReleaseKey() string { return "purchase:" + string(p.ID) + ":release" }

// ── transitions ────────────────────────────────────────────────────────────

// transitions lists, for each state, the states it may move to. Keeping the
// map explicit means an illegal move is caught by the machine rather than by
// whichever caller forgot to check.
var transitions = map[State][]State{
	StateRequested:    {StateHeld, StateRefused},
	StateHeld:         {StateProvisioning, StateCompleted, StateFailed}, // completed only for a renewal
	StateProvisioning: {StateCompleted, StateFailed},
	StateCompleted:    {},
	StateRefused:      {},
	StateFailed:       {},
}

func (p Purchase) canMoveTo(next State) bool {
	for _, allowed := range transitions[p.State] {
		if allowed == next {
			return true
		}
	}
	return false
}

func (p Purchase) moveTo(next State, at time.Time) (Purchase, error) {
	if !p.canMoveTo(next) {
		return p, fmt.Errorf("purchase %q: cannot move from %s to %s", p.ID, p.State, next)
	}
	out := p
	out.State = next
	out.UpdatedAt = at
	return out, nil
}

// Held records that the wallet accepted the hold.
func (p Purchase) Held(at time.Time) (Purchase, error) {
	return p.moveTo(StateHeld, at)
}

// Refused records that the wallet would not hold the price. Nothing moved, so
// there is nothing to release.
func (p Purchase) Refused(reason string, at time.Time) (Purchase, error) {
	out, err := p.moveTo(StateRefused, at)
	if err != nil {
		return p, err
	}
	out.Failure = reason
	return out, nil
}

// Provisioning records that an instance has been asked for, on a named server.
// The hold stands until the answer comes back.
//
// Both ids are required. An instance with no server is a request nobody can
// fulfil, and a server recorded nowhere is a placement a resumed saga would
// have to guess at.
func (p Purchase) Provisioning(instance, server string, at time.Time) (Purchase, error) {
	if instance == "" {
		return p, fmt.Errorf("purchase %q: an instance id is required to enter provisioning", p.ID)
	}
	if server == "" {
		return p, fmt.Errorf("purchase %q: a server id is required to enter provisioning", p.ID)
	}
	out, err := p.moveTo(StateProvisioning, at)
	if err != nil {
		return p, err
	}
	out.Instance = instance
	out.Server = server
	return out, nil
}

// ProvisionKey is the idempotency key for the one provision request this
// purchase sends, derived like the wallet keys above so a resumed saga asks
// for the same instance rather than a second one.
func (p Purchase) ProvisionKey() string { return "purchase:" + string(p.ID) + ":provision" }

// TeardownKey is the idempotency key for removing that instance again. It is
// not ProvisionKey: an agent that deduplicates on the key would otherwise
// answer a teardown with what it did for the provision.
func (p Purchase) TeardownKey() string { return "purchase:" + string(p.ID) + ":teardown" }

// InstanceID is the instance this purchase will own.
//
// Derived, not generated, for the same reason as HoldID: a runner that crashed
// between minting an id and storing it must arrive at the same id on resume.
func (p Purchase) InstanceID() string { return "inst:" + string(p.ID) }

// SubscriptionID is the subscription this purchase will create.
//
// Derived for the same reason again. A random id would mean that two attempts
// at the same completion build two different subscriptions, and the only thing
// stopping both from existing would be that the first one happened to commit.
func (p Purchase) SubscriptionID() subscription.ID { return subscription.ID("sub:" + string(p.ID)) }

// Completed records that the instance is up and the hold has been captured.
//
// It takes the subscription id because a completed purchase without one is a
// customer who paid and holds nothing — the state and the thing it bought have
// to arrive together.
func (p Purchase) Completed(sub subscription.ID, at time.Time) (Purchase, error) {
	if sub == "" {
		return p, fmt.Errorf("purchase %q: a subscription id is required to complete", p.ID)
	}
	if p.State == StateHeld && p.Kind != KindRenewal {
		return p, fmt.Errorf("purchase %q: a new purchase cannot complete without provisioning", p.ID)
	}
	out, err := p.moveTo(StateCompleted, at)
	if err != nil {
		return p, err
	}
	out.Subscription = sub
	return out, nil
}

// Failed records that the purchase could not be fulfilled and the hold was
// released. Reaching this state means the buyer was not charged.
func (p Purchase) Failed(reason string, at time.Time) (Purchase, error) {
	out, err := p.moveTo(StateFailed, at)
	if err != nil {
		return p, err
	}
	out.Failure = reason
	return out, nil
}

// ── resuming ───────────────────────────────────────────────────────────────

// Action is what a saga runner should do next for a purchase it has picked up.
type Action string

const (
	// ActionNothing — the purchase is finished.
	ActionNothing Action = "nothing"

	// ActionPlaceHold — ask the wallet to reserve the price.
	ActionPlaceHold Action = "place_hold"

	// ActionProvision — ask for the instance.
	ActionProvision Action = "provision"

	// ActionSettle — the instance is up or has failed; capture or release.
	ActionSettle Action = "settle"
)

// Next says what to do for a purchase in its current state.
//
// A runner that crashed mid-flight calls this on every unfinished purchase it
// finds and simply does what it says. Because the wallet commands are keyed by
// purchase id, doing a step that already happened is harmless: the wallet
// replays and the state machine moves on.
func (p Purchase) Next() Action {
	switch p.State {
	case StateRequested:
		return ActionPlaceHold
	case StateHeld:
		if p.Kind == KindRenewal {
			// Nothing to build: the instance exists. Straight to settling.
			return ActionSettle
		}
		return ActionProvision
	case StateProvisioning:
		return ActionSettle
	default:
		return ActionNothing
	}
}

// Stale reports whether a purchase has been stuck in a non-terminal state for
// longer than the limit.
//
// This is what a sweeper uses to find purchases whose reply never came back.
// A stuck purchase is money held and not settled, which is worse than either
// outcome: the buyer can neither use the thing nor spend the funds. Finding
// them is not optional.
func (p Purchase) Stale(now time.Time, limit time.Duration) bool {
	if p.State.IsTerminal() {
		return false
	}
	return now.Sub(p.UpdatedAt) > limit
}
