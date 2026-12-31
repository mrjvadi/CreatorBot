package api

import (
	"context"
	"errors"
	"strings"
	"time"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
	moneyv1 "github.com/mrjvadi/platform-contracts/money/v1"

	"github.com/mrjvadi/creator/internal/catalog"
	"github.com/mrjvadi/creator/internal/instance"
	"github.com/mrjvadi/creator/internal/packages"
	"github.com/mrjvadi/creator/internal/placement"
	"github.com/mrjvadi/creator/internal/purchase"
	"github.com/mrjvadi/creator/internal/store"
	"github.com/mrjvadi/creator/internal/subscription"
)

// Packages is the slice of storage the package subjects need. It is separate
// from Store so a test double for the single-bot path need not know it.
type Packages interface {
	CreatePackagePlan(context.Context, packages.Plan) error
	PackagePlan(context.Context, packages.PlanID) (packages.Plan, error)
	PackagePlans(context.Context, bool) ([]packages.Plan, error)
	SetPackagePlanArchived(context.Context, string, bool) error
	Package(context.Context, packages.ID) (packages.Package, error)
	PackagesFor(context.Context, string) ([]packages.Package, error)
	LivePackagesOfPlan(context.Context, string, packages.PlanID, time.Time) (int, error)
	PackageUsage(context.Context, packages.ID) (packages.Usage, error)
	PackageBots(context.Context, packages.ID) ([]store.PackageBot, error)
	PackageIDsOf(context.Context, []string) (map[string]string, error)
	PackageOf(context.Context, instance.ID) (packages.ID, error)
	CancelPackageRenewal(context.Context, packages.ID, time.Time) (bool, error)
	ResumePackageRenewal(context.Context, packages.ID, time.Time) (bool, error)
	BeginOrder(context.Context, store.Order) error
	Order(context.Context, string) (store.Order, error)
	OrdersFor(context.Context, string, int) ([]store.Order, error)
	ProductQuota(context.Context, catalog.ProductID) (int, int, error)
	NewestVersion(context.Context, catalog.ProductID) (catalog.ProductVersion, error)
	BeginPackageBot(context.Context, purchase.Purchase, time.Time) error
	Want(context.Context, instance.ID, instance.Desired, time.Time) (instance.Instance, error)
	Instance(context.Context, instance.ID) (instance.Instance, error)
	Products(context.Context) ([]catalog.Product, error)
}

// OrderRunner pushes a package order one step (the saga).
type OrderRunner interface {
	AdvanceOrder(ctx context.Context, o store.Order) (store.Order, error)
}

// Teardowner removes a container; the same agent client the fleet uses.
type Teardowner interface {
	Teardown(ctx context.Context, key, server, instance string) error
}

// WithPackages turns the package subjects on. Without it they answer
// failed_precondition and the single-bot path is untouched.
func (a *API) WithPackages(p Packages, td Teardowner) *API {
	a.pkgs, a.teardown = p, td
	return a
}

func (a *API) needPackages() (Packages, error) {
	if a.pkgs == nil {
		return nil, fault(CodeFailedPrecondition, "resource packages are not enabled")
	}
	return a.pkgs, nil
}

// ── views ──────────────────────────────────────────────────────────────────

func (a *API) planView(ctx context.Context, pp Packages, p packages.Plan, products map[string]creatorv1.PackageProduct) creatorv1.PackagePlan {
	v := creatorv1.PackagePlan{
		ID: string(p.ID), Title: p.Title, Free: p.Free, TermDays: p.Term.Days, Renewable: p.Renewable,
		GraceDays: p.GraceDays, MaxBots: p.MaxBots, RAMMB: p.RAMMB, CPUMillis: p.CPUMillis, TrafficBytes: p.TrafficBytes,
		AllProducts: len(p.Products) == 0, Products: []creatorv1.PackageProduct{},
		ServerTags: nonNilTags(p.ServerTags), Archived: p.Archived,
	}
	if !p.Free {
		v.Price = creatorv1.Money{Asset: string(p.Price.Asset()), Minor: p.Price.Minor()}
	}
	if p.MaxPerUser != nil {
		v.MaxPerUser = *p.MaxPerUser
	}
	for _, id := range p.Products {
		if pr, ok := products[id]; ok {
			v.Products = append(v.Products, pr)
		}
	}
	return v
}

func (a *API) productIndex(ctx context.Context, pp Packages) map[string]creatorv1.PackageProduct {
	out := map[string]creatorv1.PackageProduct{}
	list, err := pp.Products(ctx)
	if err != nil {
		return out
	}
	for _, p := range list {
		out[string(p.ID)] = creatorv1.PackageProduct{ID: string(p.ID), Slug: p.Slug, Title: p.Title}
	}
	return out
}

// planRoom fills Full (and, for the operator, the slot counts) from the same
// placement rule the saga uses. A package's bots are placed by its tags.
func (a *API) planRoom(ctx context.Context, servers []placement.Server, serr error, p packages.Plan, v *creatorv1.PackagePlan, operator bool) {
	if serr != nil {
		return
	}
	req := placement.Requirements{Free: p.Free, Tags: p.ServerTags, Region: a.cfg.Region, MemoryMB: a.cfg.MemoryMB}
	free, total, fits := placement.FreeSlots(servers, req, a.now(), a.silence())
	v.Full = free == 0
	if operator {
		v.FreeSlots, v.TotalSlots = free, total
		v.NoServer = true
		for _, s := range servers {
			if s.Role != "backup" && placement.TagsFit(s, p.ServerTags) {
				v.NoServer = false
				break
			}
		}
		_ = fits
	}
}

func (a *API) quotas(ctx context.Context, pp Packages) []creatorv1.ProductQuota {
	list, err := pp.Products(ctx)
	if err != nil {
		return nil
	}
	var out []creatorv1.ProductQuota
	for _, p := range list {
		if p.Archived {
			continue
		}
		mb, cpu, err := pp.ProductQuota(ctx, p.ID)
		if err == nil {
			out = append(out, creatorv1.ProductQuota{Product: p.Slug, Title: p.Title, QuotaMB: mb, CPUMillis: cpu})
		}
	}
	return out
}

func (a *API) packageView(ctx context.Context, pp Packages, pk packages.Package, plan packages.Plan, products map[string]creatorv1.PackageProduct) (creatorv1.Package, error) {
	used, err := pp.PackageUsage(ctx, pk.ID)
	if err != nil {
		return creatorv1.Package{}, err
	}
	bots, err := pp.PackageBots(ctx, pk.ID)
	if err != nil {
		return creatorv1.Package{}, err
	}
	out := creatorv1.Package{
		ID: string(pk.ID), User: pk.User, Plan: a.planView(ctx, pp, plan, products), State: string(pk.StateAt(a.now())),
		StartedAt: pk.StartedAt, ExpiresAt: pk.ExpiresAt, GraceUntil: pk.GraceUntil, Cancelled: !pk.WillRenew(),
		Renewals: pk.Renewals, Used: creatorv1.PackageUsage{Bots: used.Bots, RAMMB: used.RAMMB, CPUMillis: used.CPUMillis},
		Bots: []creatorv1.PackageBot{},
	}
	for _, b := range bots {
		out.Bots = append(out.Bots, creatorv1.PackageBot{Instance: b.Instance, PublicID: b.PublicID, Title: b.Title,
			Username: b.Username, Product: b.Product, Observed: b.Observed, QuotaMB: b.QuotaMB, Creating: b.Creating})
	}
	// The first limit that stops one more bot of the cheapest kind: what the
	// create flow names when it offers the next package.
	switch {
	case used.Bots >= plan.MaxBots:
		out.Full = "bots"
	case used.RAMMB+60 > plan.RAMMB:
		out.Full = "ram"
	case used.CPUMillis+100 > plan.CPUMillis:
		out.Full = "cpu"
	}
	return out, nil
}

func (a *API) orderView(ctx context.Context, pp Packages, o store.Order) creatorv1.PackageOrder {
	v := creatorv1.PackageOrder{ID: o.ID, User: o.User, Plan: string(o.Plan), Renewal: o.Renewal, Free: o.Free,
		State: string(o.State), Package: string(o.Package), Failure: o.Failure, CreatedAt: o.CreatedAt}
	if !o.Free {
		v.Price = creatorv1.Money{Asset: string(o.Price.Asset()), Minor: o.Price.Minor()}
	}
	if pl, err := pp.PackagePlan(ctx, o.Plan); err == nil {
		v.PlanTitle = pl.Title
	}
	return v
}

// ── customer subjects ──────────────────────────────────────────────────────

func (a *API) PackageCatalog(ctx context.Context, req creatorv1.CatalogRequest) (creatorv1.PackageCatalog, error) {
	out := creatorv1.PackageCatalog{Plans: []creatorv1.PackagePlan{}}
	if err := a.service(ctx, req.Caller); err != nil {
		return out, err
	}
	pp, err := a.needPackages()
	if err != nil {
		return out, err
	}
	plans, err := pp.PackagePlans(ctx, false)
	if err != nil {
		return out, a.storeErr("package catalog", err)
	}
	servers, serr := a.store.Servers(ctx)
	idx := a.productIndex(ctx, pp)
	for _, p := range plans {
		v := a.planView(ctx, pp, p, idx)
		v.ServerTags = nil // customers do not see the operator's tags
		a.planRoom(ctx, servers, serr, p, &v, false)
		out.Plans = append(out.Plans, v)
	}
	out.ProductQuotas = a.quotas(ctx, pp)
	return out, nil
}

// PackageBuy starts a purchase of a package: the same hold/capture path as a
// bot, nothing provisioned. "Full" and the per-user cap are checked before any
// money is held.
func (a *API) PackageBuy(ctx context.Context, req creatorv1.PackageBuyRequest) (creatorv1.PackageOrder, error) {
	if err := a.service(ctx, req.Caller); err != nil {
		return creatorv1.PackageOrder{}, err
	}
	pp, err := a.needPackages()
	if err != nil {
		return creatorv1.PackageOrder{}, err
	}
	if err := req.Validate(); err != nil {
		return creatorv1.PackageOrder{}, fault(CodeInvalidArgument, "%v", err)
	}
	id := string(derivedID("ord", req.User, req.Key))
	if o, err := pp.Order(ctx, id); err == nil {
		return a.orderView(ctx, pp, o), nil
	} else if !errors.Is(err, store.ErrNotFound) {
		return creatorv1.PackageOrder{}, a.storeErr("package buy", err)
	}
	plan, err := pp.PackagePlan(ctx, packages.PlanID(req.Plan))
	if err != nil || plan.Archived {
		if err == nil || errors.Is(err, store.ErrNotFound) {
			return creatorv1.PackageOrder{}, because(CodeNotFound, ReasonNotForSale, "package plan %q is not for sale", req.Plan)
		}
		return creatorv1.PackageOrder{}, a.storeErr("package buy", err)
	}
	if plan.MaxPerUser != nil {
		n, err := pp.LivePackagesOfPlan(ctx, req.User, plan.ID, a.now())
		if err != nil {
			return creatorv1.PackageOrder{}, a.storeErr("package buy", err)
		}
		if n >= *plan.MaxPerUser {
			return creatorv1.PackageOrder{}, because(CodeFailedPrecondition, creatorv1.ReasonLimitPerUser,
				"you already hold the most packages of this plan allowed (%d)", *plan.MaxPerUser)
		}
	}
	if err := a.checkPackageRoom(ctx, plan); err != nil {
		return creatorv1.PackageOrder{}, err
	}
	o := store.Order{ID: id, User: req.User, Plan: plan.ID, Free: plan.Free, Price: plan.Price, State: store.OrderRequested}
	return a.beginOrder(ctx, pp, o)
}

// checkPackageRoom is the S4 check for a package: before money moves, some
// server must fit the package's tags and have room.
func (a *API) checkPackageRoom(ctx context.Context, plan packages.Plan) error {
	servers, err := a.store.Servers(ctx)
	if err != nil {
		return a.storeErr("package buy", err)
	}
	req := placement.Requirements{Free: plan.Free, Tags: plan.ServerTags, Region: a.cfg.Region, MemoryMB: a.cfg.MemoryMB}
	if free, _, _ := placement.FreeSlots(servers, req, a.now(), a.silence()); free > 0 {
		return nil
	}
	if plan.Free {
		return because(CodeFailedPrecondition, creatorv1.ReasonNoCapacityFree, "the free servers are full right now; try again later")
	}
	return because(CodeFailedPrecondition, creatorv1.ReasonNoCapacity, "no server has room right now; try again later")
}

func (a *API) beginOrder(ctx context.Context, pp Packages, o store.Order) (creatorv1.PackageOrder, error) {
	if err := pp.BeginOrder(ctx, o); err != nil {
		if errors.Is(err, store.ErrConflict) {
			return creatorv1.PackageOrder{}, because(CodeFailedPrecondition, ReasonPurchaseInFlight, "this package order is still in progress")
		}
		return creatorv1.PackageOrder{}, a.storeErr("begin package order", err)
	}
	stored, err := pp.Order(ctx, o.ID)
	if err != nil {
		return creatorv1.PackageOrder{}, a.storeErr("read package order", err)
	}
	if run, ok := a.runner.(OrderRunner); ok {
		// Twice: hold, then capture-and-create. The sweep finishes whatever
		// this leaves; the answer is the row as it stands.
		for i := 0; i < 2; i++ {
			next, err := run.AdvanceOrder(ctx, stored)
			if err != nil {
				a.log.Warn("package order did not advance on creation; the sweep will", "order", o.ID, "err", err)
				break
			}
			if next.State == stored.State {
				break
			}
			stored = next
		}
	}
	return a.orderView(ctx, pp, stored), nil
}

// Packages answers svc.v1.creator.packages: the customer's packages with what
// each holds, newest first, plus orders still in flight.
func (a *API) Packages(ctx context.Context, req creatorv1.ForUser) (creatorv1.PackageList, error) {
	out := creatorv1.PackageList{Items: []creatorv1.Package{}}
	if err := a.service(ctx, req.Caller); err != nil {
		return out, err
	}
	pp, err := a.needPackages()
	if err != nil {
		return out, err
	}
	if err := req.Validate(); err != nil {
		return out, fault(CodeInvalidArgument, "%v", err)
	}
	return a.userPackages(ctx, pp, req.User)
}

func (a *API) userPackages(ctx context.Context, pp Packages, user string) (creatorv1.PackageList, error) {
	out := creatorv1.PackageList{Items: []creatorv1.Package{}}
	list, err := pp.PackagesFor(ctx, user)
	if err != nil {
		return out, a.storeErr("packages", err)
	}
	idx := a.productIndex(ctx, pp)
	for _, pk := range list {
		plan, err := pp.PackagePlan(ctx, pk.Plan)
		if err != nil {
			return out, a.storeErr("packages", err)
		}
		v, err := a.packageView(ctx, pp, pk, plan, idx)
		if err != nil {
			return out, a.storeErr("packages", err)
		}
		out.Items = append(out.Items, v)
	}
	orders, err := pp.OrdersFor(ctx, user, 20)
	if err != nil {
		return out, a.storeErr("packages", err)
	}
	for _, o := range orders {
		if o.State != store.OrderCompleted {
			out.Orders = append(out.Orders, a.orderView(ctx, pp, o))
		}
	}
	return out, nil
}

// ownedPackage reads a package, refusing one the user does not own with the
// same answer as "does not exist".
func (a *API) ownedPackage(ctx context.Context, pp Packages, id, user string) (packages.Package, packages.Plan, error) {
	pk, err := pp.Package(ctx, packages.ID(id))
	if err != nil || pk.User != user {
		if err == nil || errors.Is(err, store.ErrNotFound) {
			return packages.Package{}, packages.Plan{}, fault(CodeNotFound, "package: not found")
		}
		return packages.Package{}, packages.Plan{}, a.storeErr("package", err)
	}
	plan, err := pp.PackagePlan(ctx, pk.Plan)
	if err != nil {
		return packages.Package{}, packages.Plan{}, a.storeErr("package", err)
	}
	return pk, plan, nil
}

// PackageRenew buys one more term for the whole package, bots included.
func (a *API) PackageRenew(ctx context.Context, req creatorv1.PackageRef) (creatorv1.PackageOrder, error) {
	if err := a.service(ctx, req.Caller); err != nil {
		return creatorv1.PackageOrder{}, err
	}
	pp, err := a.needPackages()
	if err != nil {
		return creatorv1.PackageOrder{}, err
	}
	if err := req.Validate(); err != nil || req.Key == "" {
		return creatorv1.PackageOrder{}, fault(CodeInvalidArgument, "user, package and key are required")
	}
	id := string(derivedID("ordr", req.User, req.Key))
	if o, err := pp.Order(ctx, id); err == nil {
		return a.orderView(ctx, pp, o), nil
	} else if !errors.Is(err, store.ErrNotFound) {
		return creatorv1.PackageOrder{}, a.storeErr("package renew", err)
	}
	pk, plan, err := a.ownedPackage(ctx, pp, req.Package, req.User)
	if err != nil {
		return creatorv1.PackageOrder{}, err
	}
	if _, err := pk.Renew(plan, a.now()); err != nil {
		return creatorv1.PackageOrder{}, because(CodeFailedPrecondition, ReasonNotRenewable, "%v", err)
	}
	if !pk.ExpiresAt.After(a.now()) && !a.now().Before(pk.GraceUntil) {
		return creatorv1.PackageOrder{}, because(CodeFailedPrecondition, ReasonTermOver, "the package has ended; buy a new one")
	}
	o := store.Order{ID: id, User: req.User, Plan: plan.ID, Renewal: true, Free: plan.Free, Price: plan.Price,
		State: store.OrderRequested, Package: pk.ID}
	return a.beginOrder(ctx, pp, o)
}

func (a *API) PackageRenewalCancel(ctx context.Context, req creatorv1.PackageRef) (creatorv1.Package, error) {
	return a.packageRenewal(ctx, req, true)
}

func (a *API) PackageRenewalResume(ctx context.Context, req creatorv1.PackageRef) (creatorv1.Package, error) {
	return a.packageRenewal(ctx, req, false)
}

func (a *API) packageRenewal(ctx context.Context, req creatorv1.PackageRef, cancel bool) (creatorv1.Package, error) {
	if err := a.service(ctx, req.Caller); err != nil {
		return creatorv1.Package{}, err
	}
	pp, err := a.needPackages()
	if err != nil {
		return creatorv1.Package{}, err
	}
	if err := req.Validate(); err != nil {
		return creatorv1.Package{}, fault(CodeInvalidArgument, "%v", err)
	}
	pk, plan, err := a.ownedPackage(ctx, pp, req.Package, req.User)
	if err != nil {
		return creatorv1.Package{}, err
	}
	now := a.now()
	if cancel {
		if pk.WillRenew() {
			if !now.Before(pk.GraceUntil) {
				return creatorv1.Package{}, because(CodeFailedPrecondition, ReasonTermOver, "the term and its grace are over")
			}
			if _, err := pp.CancelPackageRenewal(ctx, pk.ID, now); err != nil {
				return creatorv1.Package{}, a.storeErr("cancel package renewal", err)
			}
		}
	} else {
		if !plan.Renewable {
			return creatorv1.Package{}, because(CodeFailedPrecondition, ReasonNotRenewable, "plan %q is not renewable", plan.ID)
		}
		if !now.Before(pk.ExpiresAt) {
			return creatorv1.Package{}, because(CodeFailedPrecondition, ReasonTermOver, "the paid term is over; renew instead")
		}
		if !pk.WillRenew() {
			if _, err := pp.ResumePackageRenewal(ctx, pk.ID, now); err != nil {
				return creatorv1.Package{}, a.storeErr("resume package renewal", err)
			}
		}
	}
	pk, plan, err = a.ownedPackage(ctx, pp, req.Package, req.User)
	if err != nil {
		return creatorv1.Package{}, err
	}
	v, err := a.packageView(ctx, pp, pk, plan, a.productIndex(ctx, pp))
	if err != nil {
		return creatorv1.Package{}, a.storeErr("package", err)
	}
	return v, nil
}

// PackageBotCreate creates a bot inside a package. The order of checks is the
// order a customer can act on them; every refusal has a stable reason, and
// "our servers are full" is its own reason, not the customer's limit.
func (a *API) PackageBotCreate(ctx context.Context, req creatorv1.PackageBotRequest) (creatorv1.Purchase, error) {
	if err := a.service(ctx, req.Caller); err != nil {
		return creatorv1.Purchase{}, err
	}
	pp, err := a.needPackages()
	if err != nil {
		return creatorv1.Purchase{}, err
	}
	if err := req.Validate(); err != nil {
		return creatorv1.Purchase{}, fault(CodeInvalidArgument, "%v", err)
	}
	id := derivedID("pkb", req.User, req.Key)
	if p, err := a.store.Purchase(ctx, id); err == nil {
		return a.purchaseView(ctx, p), nil
	} else if !errors.Is(err, store.ErrNotFound) {
		return creatorv1.Purchase{}, a.storeErr("package bot", err)
	}
	pk, plan, err := a.ownedPackage(ctx, pp, req.Package, req.User)
	if err != nil {
		return creatorv1.Purchase{}, err
	}
	product, err := a.findProduct(ctx, pp, req.Product)
	if err != nil {
		return creatorv1.Purchase{}, err
	}
	ver, err := pp.NewestVersion(ctx, product.ID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return creatorv1.Purchase{}, because(CodeFailedPrecondition, ReasonNotForSale, "product %q has no release to install", product.Slug)
		}
		return creatorv1.Purchase{}, a.storeErr("package bot", err)
	}
	mb, cpu, err := pp.ProductQuota(ctx, product.ID)
	if err != nil {
		return creatorv1.Purchase{}, a.storeErr("package bot", err)
	}
	// An early, friendly refusal with the reason; the store repeats it under
	// the package's lock, which is what makes two tabs safe.
	used, err := pp.PackageUsage(ctx, pk.ID)
	if err != nil {
		return creatorv1.Purchase{}, a.storeErr("package bot", err)
	}
	if err := packages.Fits(plan, pk, used, product.ID, mb, cpu, a.now()); err != nil {
		return creatorv1.Purchase{}, refusalFault(err)
	}
	// Servers: before anything is reserved. Not the customer's fault.
	offer := catalog.Offer{Product: product, Version: ver,
		Plan: catalog.Plan{ID: store.BotPlanID(product.ID), Free: plan.Free, ServerTags: plan.ServerTags}}
	servers, err := a.store.Servers(ctx)
	if err != nil {
		return creatorv1.Purchase{}, a.storeErr("package bot", err)
	}
	if _, err := placement.Choose(servers, a.requirements(offer), a.now(), a.silence()); err != nil {
		var none *placement.ErrNoCapacity
		if errors.As(err, &none) {
			return creatorv1.Purchase{}, because(CodeFailedPrecondition, creatorv1.ReasonServerFull,
				"our servers are full right now; try again later")
		}
		return creatorv1.Purchase{}, fault(CodeInternal, "package bot failed")
	}
	p := purchase.Purchase{ID: id, Kind: purchase.KindNew, User: subscription.UserID(req.User),
		Plan: store.BotPlanID(product.ID), Version: ver.ID, Free: true, State: purchase.StateRequested,
		Package: string(pk.ID), QuotaMB: mb, QuotaCPU: cpu,
		Title:    strings.TrimSpace(req.Title),
		Username: strings.TrimPrefix(strings.TrimSpace(req.Username), "@"), Settings: req.Settings,
		CreatedAt: a.now(), UpdatedAt: a.now()}
	if err := pp.BeginPackageBot(ctx, p, a.now()); err != nil {
		var ref *packages.Refusal
		switch {
		case errors.As(err, &ref):
			return creatorv1.Purchase{}, refusalFault(err)
		case errors.Is(err, store.ErrBotInUse):
			return creatorv1.Purchase{}, because(CodeFailedPrecondition, creatorv1.ReasonBotAlreadyActive,
				"this bot already has a live instance or a purchase in flight")
		case errors.Is(err, store.ErrConflict):
			return creatorv1.Purchase{}, because(CodeFailedPrecondition, ReasonPurchaseInFlight,
				"another bot is still being created; try again in a moment")
		}
		return creatorv1.Purchase{}, a.storeErr("begin package bot", err)
	}
	stored, err := a.store.Purchase(ctx, p.ID)
	if err != nil {
		return creatorv1.Purchase{}, a.storeErr("read purchase", err)
	}
	pushed, err := a.runner.Advance(ctx, stored)
	if err != nil {
		a.log.Warn("package bot did not advance on creation; the sweep will", "purchase", p.ID, "err", err)
		pushed = stored
	}
	return a.purchaseView(ctx, pushed), nil
}

func (a *API) findProduct(ctx context.Context, pp Packages, ref string) (catalog.Product, error) {
	list, err := pp.Products(ctx)
	if err != nil {
		return catalog.Product{}, a.storeErr("package bot", err)
	}
	for _, p := range list {
		if (string(p.ID) == ref || p.Slug == ref) && !p.Archived {
			return p, nil
		}
	}
	return catalog.Product{}, because(CodeNotFound, ReasonNotForSale, "product %q does not exist", ref)
}

func refusalFault(err error) error {
	var ref *packages.Refusal
	if !errors.As(err, &ref) {
		return fault(CodeInternal, "package bot failed")
	}
	reason := map[packages.Reason]string{
		packages.ReasonBots:       creatorv1.ReasonPackageBots,
		packages.ReasonRAM:        creatorv1.ReasonPackageRAM,
		packages.ReasonCPU:        creatorv1.ReasonPackageCPU,
		packages.ReasonExpired:    creatorv1.ReasonPackageExpired,
		packages.ReasonNotAllowed: creatorv1.ReasonProductNotAllowed,
	}[ref.Reason]
	return because(CodeFailedPrecondition, reason, "this package cannot take another bot (%s)", ref.Reason)
}

// PackageBotRemove removes one bot from its package and frees its place. The
// request must repeat the bot's username. It is exactly what expiry does to
// the bot: the container is torn down and its data goes with it.
func (a *API) PackageBotRemove(ctx context.Context, req creatorv1.PackageBotRemoveRequest) (creatorv1.PackageBotRemoved, error) {
	if err := a.service(ctx, req.Caller); err != nil {
		return creatorv1.PackageBotRemoved{}, err
	}
	pp, err := a.needPackages()
	if err != nil {
		return creatorv1.PackageBotRemoved{}, err
	}
	if !strings.HasPrefix(req.User, "user:") || req.Instance == "" {
		return creatorv1.PackageBotRemoved{}, fault(CodeInvalidArgument, "user and instance are required")
	}
	if a.teardown == nil {
		return creatorv1.PackageBotRemoved{}, fault(CodeFailedPrecondition, "removing bots is not enabled")
	}
	o, err := a.owned(ctx, req.Instance, req.User)
	if err != nil {
		return creatorv1.PackageBotRemoved{}, err
	}
	pkID, err := pp.PackageOf(ctx, o.Instance.ID)
	if err != nil {
		return creatorv1.PackageBotRemoved{}, a.storeErr("remove bot", err)
	}
	if pkID == "" {
		return creatorv1.PackageBotRemoved{}, because(CodeFailedPrecondition, ReasonNotRenewable, "only a bot inside a package can be removed here")
	}
	if !strings.EqualFold(strings.TrimPrefix(strings.TrimSpace(req.Username), "@"), o.Instance.Username) {
		return creatorv1.PackageBotRemoved{}, fault(CodeInvalidArgument, "type the bot's @username to confirm")
	}
	if o.Instance.Desired == instance.DesiredRemoved {
		return creatorv1.PackageBotRemoved{Instance: req.Instance, Removed: true}, nil
	}
	// Tear down first, record second: a failed teardown leaves the bot (and its
	// place) where it was and can be retried.
	if o.Instance.Server != "" {
		if err := a.teardown.Teardown(ctx, "remove:"+string(o.Instance.ID), string(o.Instance.Server), string(o.Instance.ID)); err != nil {
			a.log.Error("package bot could not be torn down", "instance", o.Instance.ID, "err", err)
			return creatorv1.PackageBotRemoved{}, fault(CodeUnavailable, "the bot could not be removed right now; try again")
		}
	}
	if _, err := pp.Want(ctx, o.Instance.ID, instance.DesiredRemoved, a.now()); err != nil {
		return creatorv1.PackageBotRemoved{}, a.storeErr("remove bot", err)
	}
	return creatorv1.PackageBotRemoved{Instance: req.Instance, Removed: true}, nil
}

// ── operator subjects ──────────────────────────────────────────────────────

func (a *API) AdminPackagePlans(ctx context.Context, req creatorv1.AdminRequest) (creatorv1.PackagePlanList, error) {
	out := creatorv1.PackagePlanList{Items: []creatorv1.PackagePlan{}}
	if err := a.operator(ctx, req.Caller); err != nil {
		return out, err
	}
	pp, err := a.needPackages()
	if err != nil {
		return out, err
	}
	plans, err := pp.PackagePlans(ctx, true)
	if err != nil {
		return out, a.storeErr("package plans", err)
	}
	servers, serr := a.store.Servers(ctx)
	idx := a.productIndex(ctx, pp)
	for _, p := range plans {
		v := a.planView(ctx, pp, p, idx)
		a.planRoom(ctx, servers, serr, p, &v, true)
		out.Items = append(out.Items, v)
	}
	out.ProductQuotas = a.quotas(ctx, pp)
	return out, nil
}

func (a *API) AdminPackagePlanCreate(ctx context.Context, req creatorv1.AdminPackagePlanCreate) (creatorv1.CatalogChange, error) {
	out := creatorv1.CatalogChange{}
	if err := a.operator(ctx, req.Caller); err != nil {
		return out, err
	}
	pp, err := a.needPackages()
	if err != nil {
		return out, err
	}
	title := strings.TrimSpace(req.Title)
	if len(title) > 320 || len(req.Key) < 8 || len(req.Key) > 128 || req.PriceMinor > 9007199254740991 ||
		(req.Free && req.PriceMinor != 0) || len(req.Products) > 50 || len(req.ServerTags) > 8 {
		return out, fault(CodeInvalidArgument, "invalid package title, price or request key")
	}
	id := string(derivedID("pplan", "package", req.Key))
	plan := packages.Plan{ID: packages.PlanID(id), Title: title, Free: req.Free, Term: catalog.Term{Days: req.TermDays},
		Renewable: req.Renewable, GraceDays: req.GraceDays, MaxBots: req.MaxBots, RAMMB: req.RAMMB, CPUMillis: req.CPUMillis, TrafficBytes: req.TrafficBytes,
		Products: cleanTags(req.Products), ServerTags: cleanTags(req.ServerTags), MaxPerUser: req.MaxPerUser, CreatedAt: a.now()}
	if req.MaxPerUser != nil && (*req.MaxPerUser < 1 || *req.MaxPerUser > 1000) {
		return out, fault(CodeInvalidArgument, "invalid per-user limit")
	}
	if !req.Free {
		plan.Price, err = moneyv1.NewPositive(moneyv1.AssetTON, req.PriceMinor)
		if err != nil {
			return out, fault(CodeInvalidArgument, "a paid package needs a positive TON price")
		}
	}
	if err := plan.Validate(); err != nil {
		return out, fault(CodeInvalidArgument, "%v", err)
	}
	if err := pp.CreatePackagePlan(ctx, plan); err != nil {
		return out, a.storeErr("create package plan", err)
	}
	return creatorv1.CatalogChange{ID: id}, nil
}

func (a *API) AdminUserPackages(ctx context.Context, req creatorv1.AdminUserPackagesRequest) (creatorv1.PackageList, error) {
	if err := a.operator(ctx, req.Caller); err != nil {
		return creatorv1.PackageList{}, err
	}
	pp, err := a.needPackages()
	if err != nil {
		return creatorv1.PackageList{}, err
	}
	if !telegramUserID(req.User) {
		return creatorv1.PackageList{}, fault(CodeInvalidArgument, "a valid user is required")
	}
	return a.userPackages(ctx, pp, req.User)
}

// notInPackage refuses per-bot renewal: a package's bots share its term and
// renew, cancel and resume together through the package.
func (a *API) notInPackage(ctx context.Context, id instance.ID) error {
	if a.pkgs == nil {
		return nil
	}
	pk, err := a.pkgs.PackageOf(ctx, id)
	if err != nil {
		return a.storeErr("instance", err)
	}
	if pk != "" {
		return because(CodeFailedPrecondition, creatorv1.ReasonPackageManaged, "this bot is part of a package; renew or cancel the package")
	}
	return nil
}

// markListPackages and markPackage add the package an instance lives in, so a
// console can show the term as the package's and hide per-bot renewal.
func (a *API) markListPackages(ctx context.Context, l creatorv1.InstanceList) creatorv1.InstanceList {
	if a.pkgs == nil || len(l.Items) == 0 {
		return l
	}
	ids := make([]string, len(l.Items))
	for i, it := range l.Items {
		ids[i] = it.ID
	}
	m, err := a.pkgs.PackageIDsOf(ctx, ids)
	if err != nil {
		a.log.Warn("packages of instances not read", "err", err)
		return l
	}
	for i := range l.Items {
		l.Items[i].Package = m[l.Items[i].ID]
	}
	return l
}

func (a *API) markPackage(ctx context.Context, v creatorv1.Instance) creatorv1.Instance {
	if a.pkgs == nil {
		return v
	}
	if pk, err := a.pkgs.PackageOf(ctx, instance.ID(v.ID)); err == nil {
		v.Package = string(pk)
	}
	return v
}
