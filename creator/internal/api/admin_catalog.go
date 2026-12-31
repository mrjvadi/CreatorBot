package api

import (
	"context"
	"strings"

	"github.com/mrjvadi/creator/internal/catalog"
	"github.com/mrjvadi/creator/internal/placement"
	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
	moneyv1 "github.com/mrjvadi/platform-contracts/money/v1"
)

func (a *API) AdminCatalog(ctx context.Context, req creatorv1.AdminRequest) (creatorv1.AdminCatalogList, error) {
	if err := a.operator(ctx, req.Caller); err != nil {
		return creatorv1.AdminCatalogList{}, err
	}
	items, err := a.store.AdminCatalog(ctx)
	if err != nil {
		return creatorv1.AdminCatalogList{}, a.storeErr("list catalog", err)
	}
	if items == nil {
		items = []creatorv1.AdminCatalogProduct{}
	}
	a.fillPlanRoom(ctx, items)
	return creatorv1.AdminCatalogList{Items: items}, nil
}

func (a *API) AdminPlanCreate(ctx context.Context, req creatorv1.AdminPlanCreate) (creatorv1.CatalogChange, error) {
	out := creatorv1.CatalogChange{}
	if err := a.operator(ctx, req.Caller); err != nil {
		return out, err
	}
	title := strings.TrimSpace(req.Title)
	if len(title) > 320 || len(req.Key) < 8 || len(req.Key) > 128 ||
		req.PriceMinor > 9007199254740991 || (req.Free && req.PriceMinor != 0) {
		return out, fault(CodeInvalidArgument, "invalid plan title, price or request key")
	}
	id := string(derivedID("plan", req.Product, req.Key))
	plan := catalog.Plan{ID: catalog.PlanID(id), Product: catalog.ProductID(req.Product), Version: catalog.VersionID(req.Version),
		Title: title, Free: req.Free, Term: catalog.Term{Days: req.TermDays}, Renewable: req.Renewable,
		GracePeriodDays: req.GraceDays, MaxDomains: req.MaxDomains, TrafficBytes: req.TrafficBytes, CreatedAt: a.now(),
		ServerTags: cleanTags(req.ServerTags), MaxPerUser: req.MaxPerUser}
	if !req.Free {
		var err error
		plan.Price, err = moneyv1.NewPositive(moneyv1.AssetTON, req.PriceMinor)
		if err != nil {
			return out, fault(CodeInvalidArgument, "a paid plan needs a positive TON price")
		}
	}
	if err := plan.Validate(); err != nil {
		return out, fault(CodeInvalidArgument, "%v", err)
	}
	if len(req.ServerTags) > 8 || len(plan.ServerTags) != len(req.ServerTags) ||
		(req.MaxPerUser != nil && (*req.MaxPerUser < 1 || *req.MaxPerUser > 1000)) {
		return out, fault(CodeInvalidArgument, "invalid server tags or per-user limit")
	}
	if err := a.store.CreateCatalogPlan(ctx, plan); err != nil {
		return out, a.storeErr("create plan", err)
	}
	return creatorv1.CatalogChange{ID: id}, nil
}

func (a *API) AdminCatalogVisibility(ctx context.Context, req creatorv1.AdminCatalogVisibility) (creatorv1.CatalogChange, error) {
	out := creatorv1.CatalogChange{}
	if err := a.operator(ctx, req.Caller); err != nil {
		return out, err
	}
	if req.ID == "" || req.Archived == nil || (req.Kind != "plan" && req.Kind != "product" && req.Kind != "package_plan") {
		return out, fault(CodeInvalidArgument, "invalid catalog visibility change")
	}
	if req.Kind == "package_plan" {
		pp, err := a.needPackages()
		if err != nil {
			return out, err
		}
		if err := pp.SetPackagePlanArchived(ctx, req.ID, *req.Archived); err != nil {
			return out, a.storeErr("change package plan visibility", err)
		}
		return creatorv1.CatalogChange{ID: req.ID}, nil
	}
	if err := a.store.SetCatalogVisibility(ctx, req.Kind, req.ID, *req.Archived); err != nil {
		return out, a.storeErr("change catalog visibility", err)
	}
	return creatorv1.CatalogChange{ID: req.ID}, nil
}

// cleanTags trims, drops empties and duplicates, and bounds each tag.
func cleanTags(in []string) []string {
	out := []string{}
	seen := map[string]bool{}
	for _, t := range in {
		t = strings.TrimSpace(t)
		if t == "" || len(t) > 32 || seen[t] {
			continue
		}
		seen[t] = true
		out = append(out, t)
	}
	return out
}

// fillPlanRoom adds, to each plan, how many places its tags give right now and
// whether no server could ever host it (PACKAGES.md S5).
func (a *API) fillPlanRoom(ctx context.Context, items []creatorv1.AdminCatalogProduct) {
	servers, err := a.store.Servers(ctx)
	if err != nil {
		a.log.Warn("plan room not computed", "err", err)
		return
	}
	for i := range items {
		for j := range items[i].Plans {
			p := &items[i].Plans[j]
			req := placement.Requirements{Free: p.Free, Tags: p.ServerTags, Region: p.Region}
			p.FreeSlots, p.TotalSlots, _ = placement.FreeSlots(servers, req, a.now(), a.silence())
			p.NoServer = true
			for _, s := range servers {
				if s.Role != "backup" && placement.TagsFit(s, p.ServerTags) {
					p.NoServer = false
					break
				}
			}
		}
	}
}
