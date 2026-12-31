package api

import (
	"context"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
	moneyv1 "github.com/mrjvadi/platform-contracts/money/v1"

	"github.com/mrjvadi/creator/internal/catalog"
	"github.com/mrjvadi/creator/internal/domains"
	"github.com/mrjvadi/creator/internal/instance"
	"github.com/mrjvadi/creator/internal/purchase"
	"github.com/mrjvadi/creator/internal/store"
)

// How creator's domain looks on the wire. Views carry no secrets: a
// purchase's settings and an instance's admin URL for a non-operator are
// left out here, not filtered later.

// Health words. They are the console's, not the reconciler's: a person asks
// "is my bot up", not "has observed converged with desired".
const (
	HealthHealthy   = "healthy"
	HealthStarting  = "starting"
	HealthUnhealthy = "unhealthy"
	HealthStopped   = "stopped"
	HealthUnknown   = "unknown"
)

func money(p moneyv1.Positive, free bool) creatorv1.Money {
	if free {
		return creatorv1.Money{}
	}
	return creatorv1.Money{Asset: string(p.Asset()), Minor: p.Minor()}
}

func planView(p catalog.Plan, v catalog.ProductVersion, maxDomains int) creatorv1.Plan {
	slots := 0
	if p.Free {
		slots = 1
	}
	return creatorv1.Plan{
		ID: string(p.ID), Title: p.Title, Free: p.Free, Price: money(p.Price, p.Free),
		TermDays: p.Term.Days, Renewable: p.Renewable, GraceDays: p.GracePeriodDays,
		Version: v.Version, PlatformSlots: slots, MaxDomains: maxDomains, TrafficBytes: p.TrafficBytes,
	}
}

// titles resolves plan and product titles once per call, not once per row.
type titles struct {
	a     *API
	plans map[catalog.PlanID]catalog.Plan
	prods map[catalog.ProductID]catalog.Product
}

func (a *API) titles() *titles {
	return &titles{a: a, plans: map[catalog.PlanID]catalog.Plan{}, prods: map[catalog.ProductID]catalog.Product{}}
}

func (t *titles) plan(ctx context.Context, id catalog.PlanID) (catalog.Plan, catalog.Product) {
	pl, ok := t.plans[id]
	if !ok {
		pl, _ = t.a.store.Plan(ctx, id) // a missing title is blank, not a failed listing
		t.plans[id] = pl
	}
	pr, ok := t.prods[pl.Product]
	if !ok && pl.Product != "" {
		pr, _ = t.a.store.Product(ctx, pl.Product)
		t.prods[pl.Product] = pr
	}
	return pl, pr
}

func (a *API) purchaseView(ctx context.Context, p purchase.Purchase) creatorv1.Purchase {
	return a.titles().purchase(ctx, p)
}

func (t *titles) purchase(ctx context.Context, p purchase.Purchase) creatorv1.Purchase {
	pl, pr := t.plan(ctx, p.Plan)
	return creatorv1.Purchase{
		ID: string(p.ID), Kind: string(p.Kind), User: string(p.User),
		Plan: string(p.Plan), PlanTitle: pl.Title, Product: pr.Slug, ProductTitle: pr.Title,
		Free: p.Free, Price: money(p.Price, p.Free), State: string(p.State), Failure: p.Failure,
		Instance: p.Instance, Title: p.Title, Username: p.Username,
		CreatedAt: p.CreatedAt, UpdatedAt: p.UpdatedAt,
	}
}

func (a *API) purchaseList(ctx context.Context, list []purchase.Purchase, total int) creatorv1.PurchaseList {
	t := a.titles()
	out := creatorv1.PurchaseList{Items: make([]creatorv1.Purchase, 0, len(list)), Total: total}
	for _, p := range list {
		out.Items = append(out.Items, t.purchase(ctx, p))
	}
	return out
}

func (a *API) instanceView(o store.Owned) creatorv1.Instance {
	i, s, pl := o.Instance, o.Subscription, o.Plan
	return creatorv1.Instance{
		ID: string(i.ID), PublicID: i.PublicID, User: string(s.User),
		Product: o.Product.Slug, ProductTitle: o.Product.Title,
		Plan: string(pl.ID), PlanTitle: pl.Title, Free: i.Free,
		Version: o.Version.Version, PlanVersion: planVersion(o),
		PrevVersion: o.PrevVersion, Upgrade: o.Upgrade,
		Title: i.Title, Username: i.Username,
		Desired: string(i.Desired), Observed: string(i.Observed), Health: health(i, a),
		Failure:   i.FailureReason,
		ExpiresAt: s.ExpiresAt, GraceUntil: s.GraceUntil, Cancelled: !s.CancelledAt.IsZero(),
		Renewable: pl.Renewable && s.WillRenew(), Renewals: s.Renewals, Price: money(pl.Price, pl.Free),
		PlatformSlots: i.PlatformSlots, AdminURL: i.AdminURL, PublicURL: domains.PublicURL(o.PublicHost),
		Server: string(i.Server), CreatedAt: i.CreatedAt,
	}
}

// planVersion is what the plan sells today; the Owned join reads the
// instance's version, so the plan's is looked up only when it differs.
func planVersion(o store.Owned) string {
	if o.Plan.Version == o.Version.ID {
		return o.Version.Version
	}
	return string(o.Plan.Version) // the version id; the console shows "an update is available"
}

func health(i instance.Instance, a *API) string {
	if i.Desired == instance.DesiredStopped || i.Desired == instance.DesiredRemoved {
		return HealthStopped
	}
	switch i.Health(a.now(), 2*a.cfg.MaxSilence) {
	case instance.HealthConverged:
		return HealthHealthy
	case instance.HealthConverging:
		return HealthStarting
	case instance.HealthStale:
		return HealthUnknown
	default:
		return HealthUnhealthy
	}
}

func (a *API) instanceList(owned []store.Owned, total int) creatorv1.InstanceList {
	out := creatorv1.InstanceList{Items: make([]creatorv1.Instance, 0, len(owned)), Total: total}
	for _, o := range owned {
		out.Items = append(out.Items, a.instanceView(o))
	}
	return out
}

func topupView(t store.Topup) creatorv1.Topup {
	return creatorv1.Topup{
		ID: t.ID, User: string(t.User), Amount: money(t.Amount, false), Method: t.Method,
		Reference: t.Reference, Memo: t.Memo, State: t.State, Note: t.Note, DecidedBy: t.DecidedBy,
		DecidedAt: t.DecidedAt, CreatedAt: t.CreatedAt,
	}
}

func topupList(list []store.Topup) creatorv1.TopupList {
	out := creatorv1.TopupList{Items: make([]creatorv1.Topup, 0, len(list))}
	for _, t := range list {
		out.Items = append(out.Items, topupView(t))
	}
	return out
}
