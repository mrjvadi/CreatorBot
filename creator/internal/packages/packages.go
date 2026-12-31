// Package packages is the pure part of resource packages (PACKAGES.md): what a
// package plan is, a bought package's term, and the one rule that decides
// whether another bot fits. No database, no network, no clock of its own.
package packages

import (
	"errors"
	"fmt"
	"time"

	moneyv1 "github.com/mrjvadi/platform-contracts/money/v1"

	"github.com/mrjvadi/creator/internal/catalog"
	"github.com/mrjvadi/creator/internal/subscription"
)

type PlanID string
type ID string

// Plan is a package for sale. Price (TON, or free), term and limits never
// change after publishing, like a bot plan's price.
type Plan struct {
	ID        PlanID
	Title     string
	Free      bool
	Price     moneyv1.Positive
	Term      catalog.Term
	Renewable bool
	GraceDays int

	MaxBots   int
	RAMMB     int
	CPUMillis int
	// TrafficBytes is added to the customer's account balance on buy/renew.
	TrafficBytes int64

	// Products are the product ids a bot of this package may be; empty is all.
	Products []string
	// ServerTags are the server tags its bots install on (S2).
	ServerTags []string
	// MaxPerUser bounds how many live packages of this plan one user holds (S3).
	MaxPerUser *int

	Archived  bool
	CreatedAt time.Time
}

func (p Plan) Validate() error {
	switch {
	case p.ID == "":
		return errors.New("packages: plan id is required")
	case p.Title == "":
		return fmt.Errorf("packages: plan %q: title is required", p.ID)
	case p.MaxBots < 1 || p.MaxBots > 1000:
		return fmt.Errorf("packages: plan %q: bots must be 1 to 1000", p.ID)
	case p.TrafficBytes < 0:
		return fmt.Errorf("packages: plan %q: traffic cannot be negative", p.ID)
	case p.RAMMB < 1 || p.CPUMillis < 1:
		return fmt.Errorf("packages: plan %q: RAM and CPU must be positive", p.ID)
	case p.GraceDays < 0 || p.GraceDays > 90:
		return fmt.Errorf("packages: plan %q: grace must be 0 to 90 days", p.ID)
	case p.MaxPerUser != nil && *p.MaxPerUser < 1:
		return fmt.Errorf("packages: plan %q: the per-user limit must be at least 1", p.ID)
	}
	if err := p.Term.Validate(); err != nil {
		return fmt.Errorf("packages: plan %q: %w", p.ID, err)
	}
	if p.Free {
		if p.Price.Validate() == nil {
			return fmt.Errorf("packages: plan %q: a free package cannot carry a price", p.ID)
		}
	} else if p.Price.Validate() != nil || p.Price.Asset() != moneyv1.AssetTON {
		return fmt.Errorf("packages: plan %q: a paid package is priced in TON", p.ID)
	}
	return nil
}

// Allows says whether a bot of this product may live in the package.
func (p Plan) Allows(product catalog.ProductID) bool {
	if len(p.Products) == 0 {
		return true
	}
	for _, id := range p.Products {
		if id == string(product) {
			return true
		}
	}
	return false
}

func (p Plan) grace() time.Duration { return time.Duration(p.GraceDays) * 24 * time.Hour }

// Package is a bought package: a term and no instance of its own.
type Package struct {
	ID          ID
	User        string
	Plan        PlanID
	StartedAt   time.Time
	ExpiresAt   time.Time
	GraceUntil  time.Time
	Renewals    int
	CancelledAt time.Time
}

func Start(id ID, user string, plan Plan, at time.Time) (Package, error) {
	if id == "" || user == "" || at.IsZero() {
		return Package{}, errors.New("packages: id, user and start time are required")
	}
	if err := plan.Validate(); err != nil {
		return Package{}, err
	}
	exp := at.Add(plan.Term.Duration())
	return Package{ID: id, User: user, Plan: plan.ID, StartedAt: at, ExpiresAt: exp, GraceUntil: exp.Add(plan.grace())}, nil
}

// asSubscription lets the package use subscription's single definition of
// active/grace/expired/cancelled, so a package and its bots can never disagree.
func (p Package) asSubscription() subscription.Subscription {
	return subscription.Subscription{ID: subscription.ID(p.ID), StartedAt: p.StartedAt, ExpiresAt: p.ExpiresAt,
		GraceUntil: p.GraceUntil, CancelledAt: p.CancelledAt}
}

func (p Package) StateAt(now time.Time) subscription.State { return p.asSubscription().StateAt(now) }

// Active is the only state in which a new bot may be created: a package in
// grace still runs its bots but takes no new ones.
func (p Package) Active(now time.Time) bool { return p.StateAt(now) == subscription.StateActive }

func (p Package) WillRenew() bool { return p.CancelledAt.IsZero() }

// Renew extends the term from the later of the old expiry and now.
func (p Package) Renew(plan Plan, now time.Time) (Package, error) {
	switch {
	case plan.ID != p.Plan:
		return p, fmt.Errorf("packages: %q cannot renew onto a different plan", p.ID)
	case !plan.Renewable:
		return p, fmt.Errorf("packages: plan %q is not renewable", plan.ID)
	case !p.WillRenew():
		return p, fmt.Errorf("packages: %q was cancelled and cannot be renewed", p.ID)
	}
	from := p.ExpiresAt
	if now.After(from) {
		from = now
	}
	next := p
	next.ExpiresAt = from.Add(plan.Term.Duration())
	next.GraceUntil = next.ExpiresAt.Add(plan.grace())
	next.Renewals++
	return next, nil
}

// Usage is what the package's bots already count for, live ones plus bots
// still being created.
type Usage struct {
	Bots      int
	RAMMB     int
	CPUMillis int
}

// Reason is the stable name of why a bot was refused.
type Reason string

const (
	ReasonBots       Reason = "package_bots_limit"
	ReasonRAM        Reason = "package_ram_limit"
	ReasonCPU        Reason = "package_cpu_limit"
	ReasonExpired    Reason = "package_expired"
	ReasonNotAllowed Reason = "product_not_allowed"
)

// Refusal is a refused bot: which limit, and what the package holds.
type Refusal struct {
	Reason Reason
	Usage  Usage
	Plan   Plan
}

func (r *Refusal) Error() string { return "packages: bot refused: " + string(r.Reason) }

// Fits decides whether one more bot (product, counted RAM and CPU) fits. The
// first failing check wins, in the order a customer can act on: expired, then
// product, then bots, RAM, CPU.
func Fits(plan Plan, pk Package, used Usage, product catalog.ProductID, quotaMB, quotaCPU int, now time.Time) error {
	refuse := func(r Reason) error { return &Refusal{Reason: r, Usage: used, Plan: plan} }
	switch {
	case !pk.Active(now):
		return refuse(ReasonExpired)
	case !plan.Allows(product):
		return refuse(ReasonNotAllowed)
	case used.Bots+1 > plan.MaxBots:
		return refuse(ReasonBots)
	case used.RAMMB+quotaMB > plan.RAMMB:
		return refuse(ReasonRAM)
	case used.CPUMillis+quotaCPU > plan.CPUMillis:
		return refuse(ReasonCPU)
	}
	return nil
}
