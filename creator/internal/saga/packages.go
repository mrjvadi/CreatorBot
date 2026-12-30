package saga

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/mrjvadi/creator/internal/catalog"
	"github.com/mrjvadi/creator/internal/instance"
	"github.com/mrjvadi/creator/internal/packages"
	"github.com/mrjvadi/creator/internal/payclient"
	"github.com/mrjvadi/creator/internal/purchase"
	"github.com/mrjvadi/creator/internal/store"
	"github.com/mrjvadi/creator/internal/subscription"
)

// PackageStore is what the saga needs to run a bot created inside a package
// and to run package orders. The real store implements it; a store without it
// (older fakes) simply never sees a package purchase.
type PackageStore interface {
	PackageOffer(ctx context.Context, p purchase.Purchase) (catalog.Offer, error)
	Package(ctx context.Context, id packages.ID) (packages.Package, error)
	CompletePackageBot(ctx context.Context, p purchase.Purchase, sub subscription.Subscription, inst instance.Instance, defaultHost string) (purchase.Purchase, error)

	PackagePlan(ctx context.Context, id packages.PlanID) (packages.Plan, error)
	OpenOrders(ctx context.Context, limit int) ([]store.Order, error)
	StuckOrders(ctx context.Context, olderThan time.Duration) ([]store.Order, error)
	AdvanceOrder(ctx context.Context, id string, from, to store.OrderState, failure string) (store.Order, error)
	CompleteOrderNew(ctx context.Context, o store.Order, pk packages.Package) (store.Order, error)
	CompleteOrderRenew(ctx context.Context, o store.Order, pk packages.Package) (store.Order, error)
}

var errPackageGone = errors.New("saga: the package ended")

func (r *Runner) packages() PackageStore {
	ps, _ := r.store.(PackageStore)
	return ps
}

// offerFor is the offer a purchase is placed and provisioned with: the plan's
// for an ordinary purchase, the package's for a bot inside one.
func (r *Runner) offerFor(ctx context.Context, p purchase.Purchase) (catalog.Offer, error) {
	if p.Package != "" {
		ps := r.packages()
		if ps == nil {
			return catalog.Offer{}, fmt.Errorf("saga: purchase %q is in a package but the store has no packages", p.ID)
		}
		return ps.PackageOffer(ctx, p)
	}
	return r.store.Offer(ctx, p.Plan)
}

// startSubscription builds the bot's subscription. An ordinary bot's runs from
// its plan; a package bot's mirrors the package's term, so everything that
// reads subscriptions (expiry, notices) treats it like the package.
func (r *Runner) startSubscription(ctx context.Context, p purchase.Purchase, offer catalog.Offer, now time.Time) (subscription.Subscription, error) {
	if p.Package == "" {
		return subscription.Start(p.SubscriptionID(), p.User, offer.Plan, p.Version, now)
	}
	pk, err := r.packages().Package(ctx, packages.ID(p.Package))
	if err != nil {
		return subscription.Subscription{}, err
	}
	if !pk.ExpiresAt.After(now) {
		return subscription.Subscription{}, errPackageGone
	}
	return subscription.Subscription{ID: p.SubscriptionID(), User: p.User, Plan: p.Plan, Version: p.Version,
		StartedAt: now, ExpiresAt: pk.ExpiresAt, GraceUntil: pk.GraceUntil, Renewals: pk.Renewals, CancelledAt: pk.CancelledAt}, nil
}

// ── package orders ─────────────────────────────────────────────────────────

// SweepOrders ends the stuck package orders (releasing the hold first, like
// abandon) and moves every other open one a step. Orders provision nothing,
// so the saga is short: hold, then capture-and-create.
func (r *Runner) SweepOrders(ctx context.Context, limit int) (int, error) {
	ps := r.packages()
	if ps == nil {
		return 0, nil
	}
	stuck, err := ps.StuckOrders(ctx, r.cfg.StuckAfter)
	if err != nil {
		return 0, err
	}
	unended := map[string]bool{}
	for _, o := range stuck {
		if _, err := r.endOrder(ctx, ps, o, fmt.Sprintf("gave up after %s without an answer", r.cfg.StuckAfter)); err != nil {
			unended[string(o.ID)] = true
			r.log.Error("package order could not be abandoned", "order", o.ID, "err", err)
		}
	}
	open, err := ps.OpenOrders(ctx, limit)
	if err != nil {
		return len(stuck), err
	}
	for _, o := range open {
		if unended[string(o.ID)] {
			continue
		}
		if _, err := r.AdvanceOrder(ctx, o); err != nil {
			r.log.Error("package order did not advance", "order", o.ID, "state", o.State, "err", err)
		}
	}
	return len(stuck) + len(open), nil
}

// AdvanceOrder moves one order as far as it can go right now.
func (r *Runner) AdvanceOrder(ctx context.Context, o store.Order) (store.Order, error) {
	ps := r.packages()
	if ps == nil {
		return o, fmt.Errorf("saga: the store has no packages")
	}
	switch o.State {
	case store.OrderRequested:
		if !o.Free {
			err := r.wallet.PlaceHold(ctx, o.HoldKey(), o.HoldID(), o.User, o.Price)
			switch {
			case err == nil:
			case errors.Is(err, purchase.ErrInsufficientFunds):
				return ps.AdvanceOrder(ctx, o.ID, store.OrderRequested, store.OrderRefused, "your balance does not cover this purchase")
			default:
				return o, fmt.Errorf("saga: order %q: placing the hold: %w", o.ID, err)
			}
		}
		return ps.AdvanceOrder(ctx, o.ID, store.OrderRequested, store.OrderHeld, "")
	case store.OrderHeld:
		return r.settleOrder(ctx, ps, o)
	}
	return o, nil
}

// settleOrder captures the hold and creates (or extends) the package in one
// transaction. Capture first, write second: a crash between them replays the
// capture by key and finishes the write, never charging twice.
func (r *Runner) settleOrder(ctx context.Context, ps PackageStore, o store.Order) (store.Order, error) {
	plan, err := ps.PackagePlan(ctx, o.Plan)
	if err != nil {
		return o, fmt.Errorf("saga: order %q: reading the plan: %w", o.ID, err)
	}
	now := r.now()
	var pk packages.Package
	if o.Renewal {
		cur, err := ps.Package(ctx, o.Package)
		if err != nil {
			return o, fmt.Errorf("saga: order %q: reading the package: %w", o.ID, err)
		}
		if pk, err = cur.Renew(plan, now); err != nil {
			return r.endOrder(ctx, ps, o, err.Error())
		}
	} else if pk, err = packages.Start(o.NewPackageID(), o.User, plan, now); err != nil {
		return r.endOrder(ctx, ps, o, err.Error())
	}
	if !o.Free {
		if err := r.wallet.Capture(ctx, o.CaptureKey(), o.HoldID(), r.cfg.Revenue, o.Price); err != nil {
			if errors.Is(err, payclient.ErrHoldSettled) {
				// A replayed capture succeeds, so "settled" means released:
				// never grant an unpaid package.
				r.log.Error("capture refused: the hold was settled without a capture; not granting",
					"order", o.ID, "err", err)
				return r.endOrder(ctx, ps, o, "the hold was released before the payment was taken")
			}
			return o, fmt.Errorf("saga: order %q: capturing: %w", o.ID, err)
		}
	}
	if o.Renewal {
		return ps.CompleteOrderRenew(ctx, o, pk)
	}
	return ps.CompleteOrderNew(ctx, o, pk)
}

// endOrder releases the hold first and marks the order ended second.
func (r *Runner) endOrder(ctx context.Context, ps PackageStore, o store.Order, why string) (store.Order, error) {
	if !o.Free {
		if err := r.wallet.Release(ctx, o.ReleaseKey(), o.HoldID()); err != nil {
			switch {
			case errors.Is(err, payclient.ErrHoldNotFound):
			case errors.Is(err, payclient.ErrHoldSettled):
				return o, fmt.Errorf("saga: order %q: refusing to abandon a hold that was already captured", o.ID)
			default:
				return o, fmt.Errorf("saga: order %q: releasing: %w", o.ID, err)
			}
		}
	}
	to := store.OrderFailed
	if o.State == store.OrderRequested {
		to = store.OrderRefused
	}
	return ps.AdvanceOrder(ctx, o.ID, o.State, to, why)
}
