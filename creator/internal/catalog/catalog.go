// Package catalog is what creator sells.
//
// The chain is Product → ProductVersion → Plan, and each link exists for a
// reason worth stating, because botpay's CreatorBotV3 collapsed them and the
// collapse is what made "which build is that customer actually running?"
// unanswerable:
//
//   - A Product is the thing conceptually: "uploader bot".
//   - A ProductVersion is one buildable release of it, pinned to one artifact
//     in the image registry. A subscription remembers the version it was sold,
//     so releasing v2 does not silently change what an existing customer runs.
//   - A Plan is one way to buy a product: a price and a term. Several plans can
//     point at the same product, and a plan's price never changes in place —
//     changing a price means a new plan, so an old subscription can still say
//     what it was sold at.
//
// Creator sells products the team builds. It is not a generic bot builder for
// customers to author their own products in (CB-00).
package catalog

import (
	"fmt"
	"strings"
	"time"

	moneyv1 "github.com/mrjvadi/platform-contracts/money/v1"

	"github.com/mrjvadi/creator/internal/versionpolicy"
)

// ProductID identifies a product.
type ProductID string

// VersionID identifies one release of a product.
type VersionID string

// PlanID identifies one way to buy a product.
type PlanID string

// Product is a thing the team builds and rents out.
type Product struct {
	ID ProductID

	// Slug is the stable, human-readable name used in deep links and admin
	// tooling, e.g. "uploader-bot".
	Slug string

	Title string

	// Description is the console's blurb: what the product does, in a
	// sentence or two, for someone deciding whether to rent it.
	Description string

	// Archived products cannot be bought. Existing subscriptions to them keep
	// running: withdrawing something from sale is not the same as taking it
	// away from the people who already paid.
	Archived bool

	CreatedAt time.Time
}

// Validate checks a product is usable.
func (p Product) Validate() error {
	switch {
	case p.ID == "":
		return fmt.Errorf("catalog: product id is required")
	case p.Slug == "":
		return fmt.Errorf("catalog: product %q: slug is required", p.ID)
	case p.Slug != strings.ToLower(p.Slug):
		return fmt.Errorf("catalog: product %q: slug %q must be lowercase", p.ID, p.Slug)
	case strings.ContainsAny(p.Slug, " ._/"):
		return fmt.Errorf("catalog: product %q: slug %q must not contain spaces, dots, underscores or slashes", p.ID, p.Slug)
	case p.Title == "":
		return fmt.Errorf("catalog: product %q: title is required", p.ID)
	}
	return nil
}

// ProductVersion is one buildable release, pinned to one artifact.
type ProductVersion struct {
	ID      VersionID
	Product ProductID

	// Version is the release name, e.g. "1.4.0".
	Version string

	// ArtifactRef names the approved image in the registry. Creator only ever
	// references an artifact; it does not build, store or approve one, and it
	// never decides what a Docker image contains (CB-03).
	ArtifactRef string

	// MemoryMB is what an instance of this build needs from its host. It
	// belongs to the build, not to the deployment: a game server and an
	// uploader bot differ here. Zero means the service default.
	MemoryMB int64

	// Released versions can be sold; a draft cannot.
	Released bool

	// Security marks a release that fixes a security problem. It is the only
	// kind the platform rolls out to every instance by itself, and releasing
	// one raises the product's security floor to it (UPGRADE-CHOICE.md R4).
	Security bool

	// Fix marks a bug-fix release: once released, creator installs it on
	// every older bot of its X.Y line. Its label is X.Y.Z.
	Fix bool

	// Notes is the release note a customer reads before choosing it.
	Notes string

	CreatedAt time.Time
}

// MaxNotes is the longest release note, in bytes (the database says the same).
const MaxNotes = 2000

// Validate checks a version is usable.
func (v ProductVersion) Validate() error {
	switch {
	case v.ID == "":
		return fmt.Errorf("catalog: version id is required")
	case v.Product == "":
		return fmt.Errorf("catalog: version %q: product is required", v.ID)
	case v.Version == "":
		return fmt.Errorf("catalog: version %q: version string is required", v.ID)
	case v.ArtifactRef == "":
		return fmt.Errorf("catalog: version %q: an artifact reference is required — creator sells a pinned build, not a moving tag", v.ID)
	case v.MemoryMB < 0:
		return fmt.Errorf("catalog: version %q: memory cannot be negative", v.ID)
	case v.Fix && !v.Security && !versionpolicy.FixLabel(v.Version):
		return fmt.Errorf("catalog: version %q: a fix is labelled X.Y.Z", v.ID)
	case len(v.Notes) > MaxNotes:
		return fmt.Errorf("catalog: version %q: notes are longer than %d bytes", v.ID, MaxNotes)
	}
	return nil
}

// Term is how long one purchase of a plan lasts.
type Term struct {
	Days int
}

// Validate rejects a term that is not a real span of time.
func (t Term) Validate() error {
	if t.Days <= 0 {
		return fmt.Errorf("catalog: term must be at least one day, got %d", t.Days)
	}
	if t.Days > 3650 {
		return fmt.Errorf("catalog: term of %d days is longer than ten years; that is almost certainly a mistake", t.Days)
	}
	return nil
}

// Duration returns the term as a duration.
func (t Term) Duration() time.Duration { return time.Duration(t.Days) * 24 * time.Hour }

// Plan is one way to buy a product: a price, a term, and the version it sells.
type Plan struct {
	ID      PlanID
	Product ProductID

	// Version is the release this plan sells. A plan sells exactly one, so a
	// buyer always knows what they got.
	Version VersionID

	Title string

	// Region pins instances bought on this plan to servers in it. Where an
	// instance runs is a commercial decision, so it is the plan's. Empty means
	// the service default.
	Region string

	// Price is what one term costs. It is a positive amount in a named asset —
	// a paid plan is never priced at zero and never in a bare number. A free
	// plan has no price at all: Free is set and Price is the zero value.
	Price moneyv1.Positive

	// Free marks a plan that costs nothing. What a free instance pays with
	// instead is the platform's button: it always carries at least one
	// platform-owned membership slot (productv1.EnvFree), which the ads
	// service fills with the platform's main sponsor.
	Free bool

	Term Term

	// Renewable plans can be extended; a non-renewable one runs its term and
	// stops. Both are fixed-term: creator does not sell perpetual licences.
	Renewable bool

	// GracePeriodDays is how long an expired subscription keeps its instance
	// before it is torn down, so a late renewal does not cost the customer
	// their data. Zero means the instance stops the moment the term ends.
	GracePeriodDays int

	// Archived plans cannot be bought. Existing subscriptions keep renewing at
	// the price they were sold at, which is the reason a price is never edited
	// in place: archive the old plan and publish a new one.
	Archived bool

	// MaxDomains is how many custom domains an instance on this plan may add.
	// Nil means the platform's default (DOMAINS_PER_INSTANCE); 0 means custom
	// domains are not part of this plan. Lowering it never removes domains an
	// instance already has: it only blocks adding more.
	MaxDomains *int

	// ServerTags are the server tags this plan may be installed on; empty
	// means only servers that accept untagged plans (PACKAGES.md S2).
	ServerTags []string

	// MaxPerUser bounds one user's live bots of this plan; nil is no limit.
	MaxPerUser *int

	// TrafficBytes is added to the buyer's one account traffic balance on
	// purchase and renewal. The owner enters it when adding the plan; there
	// is no platform default and it is never a per-bot allowance.
	TrafficBytes int64

	CreatedAt time.Time
}

// Validate checks a plan is sellable.
func (p Plan) Validate() error {
	switch {
	case p.ID == "":
		return fmt.Errorf("catalog: plan id is required")
	case p.Product == "":
		return fmt.Errorf("catalog: plan %q: product is required", p.ID)
	case p.Version == "":
		return fmt.Errorf("catalog: plan %q: version is required — a plan sells one pinned release", p.ID)
	case p.Title == "":
		return fmt.Errorf("catalog: plan %q: title is required", p.ID)
	case p.MaxDomains != nil && *p.MaxDomains < 0:
		return fmt.Errorf("catalog: plan %q: the domain limit cannot be negative", p.ID)
	case p.GracePeriodDays < 0:
		return fmt.Errorf("catalog: plan %q: grace period cannot be negative", p.ID)
	case p.TrafficBytes < 0:
		return fmt.Errorf("catalog: plan %q: traffic cannot be negative", p.ID)
	case p.GracePeriodDays > 90:
		return fmt.Errorf("catalog: plan %q: a grace period of %d days is longer than most terms", p.ID, p.GracePeriodDays)
	}
	if p.Free {
		if p.Price.Validate() == nil {
			return fmt.Errorf("catalog: plan %q: a free plan cannot also carry a price", p.ID)
		}
	} else if err := p.Price.Validate(); err != nil {
		return fmt.Errorf("catalog: plan %q: price: %w", p.ID, err)
	}
	if err := p.Term.Validate(); err != nil {
		return fmt.Errorf("catalog: plan %q: %w", p.ID, err)
	}
	return nil
}

// GracePeriod returns the grace period as a duration.
func (p Plan) GracePeriod() time.Duration {
	return time.Duration(p.GracePeriodDays) * 24 * time.Hour
}

// Offer is a plan together with the product and version it sells, resolved.
// It is what a buyer is shown and what a purchase is checked against, so that
// "can this be bought right now" is one question with one answer rather than
// three lookups a caller might forget one of.
type Offer struct {
	Product Product
	Version ProductVersion
	Plan    Plan
}

// Sellable reports why an offer cannot be bought, or nil if it can.
//
// Every reason is checked, not just the first, because the three archived flags
// are independent and an operator fixing one wants to know about the others.
func (o Offer) Sellable() error {
	var reasons []string
	if o.Product.Archived {
		reasons = append(reasons, fmt.Sprintf("product %q is archived", o.Product.Slug))
	}
	if o.Plan.Archived {
		reasons = append(reasons, fmt.Sprintf("plan %q is archived", o.Plan.ID))
	}
	if !o.Version.Released {
		reasons = append(reasons, fmt.Sprintf("version %q is not released", o.Version.Version))
	}
	if o.Plan.Product != o.Product.ID {
		reasons = append(reasons, fmt.Sprintf("plan %q belongs to product %q, not %q", o.Plan.ID, o.Plan.Product, o.Product.ID))
	}
	if o.Version.Product != o.Product.ID {
		reasons = append(reasons, fmt.Sprintf("version %q belongs to product %q, not %q", o.Version.ID, o.Version.Product, o.Product.ID))
	}
	if o.Plan.Version != o.Version.ID {
		reasons = append(reasons, fmt.Sprintf("plan %q sells version %q, not %q", o.Plan.ID, o.Plan.Version, o.Version.ID))
	}
	if len(reasons) > 0 {
		return fmt.Errorf("catalog: not for sale: %s", strings.Join(reasons, "; "))
	}
	return nil
}
