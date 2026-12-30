package api_test

import (
	"context"
	"testing"

	creator "github.com/mrjvadi/platform-contracts/creator/v1"
)

func TestAdminCatalogPublishesFreePlanAndControlsVisibility(t *testing.T) {
	r := setup(t)
	ctx := context.Background()
	req := creator.AdminPlanCreate{Caller: r.ads, Key: "free-plan-creation", Product: "prod_1",
		Version: "ver_1", Title: "Starter", Free: true, TermDays: 15}
	if _, err := r.api.AdminPlanCreate(ctx, req); err == nil {
		t.Fatal("non-operator created a catalog plan")
	}
	req.Caller = r.hub
	plan, err := r.api.AdminPlanCreate(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if replay, err := r.api.AdminPlanCreate(ctx, req); err != nil || replay != plan {
		t.Fatalf("replayed create: %+v %v", replay, err)
	}
	req.Title = "Different plan"
	if _, err := r.api.AdminPlanCreate(ctx, req); err == nil {
		t.Fatal("a replay with different terms succeeded")
	}
	admin, err := r.api.AdminCatalog(ctx, creator.AdminRequest{Caller: r.hub})
	if err != nil || len(admin.Items) != 1 || len(admin.Items[0].Versions) != 1 || len(admin.Items[0].Plans) != 3 {
		t.Fatalf("admin catalog: %+v %v", admin, err)
	}
	visible := func(want bool) {
		t.Helper()
		list, err := r.api.Catalog(ctx, creator.CatalogRequest{Caller: r.hub})
		if err != nil {
			t.Fatal(err)
		}
		count := 0
		for _, product := range list.Products {
			for _, entry := range product.Plans {
				if entry.ID == plan.ID && entry.Free && entry.TermDays == 15 {
					count++
				}
			}
		}
		if (count == 1) != want {
			t.Fatalf("visible free plans matching %q: %d", plan.ID, count)
		}
	}
	visible(true)
	for _, target := range []struct{ kind, id string }{{"plan", plan.ID}, {"product", req.Product}} {
		for _, hide := range []bool{true, false} {
			change := creator.AdminCatalogVisibility{Caller: r.hub, Kind: target.kind, ID: target.id, Archived: &hide}
			if _, err := r.api.AdminCatalogVisibility(ctx, change); err != nil {
				t.Fatal(err)
			}
			visible(!hide)
		}
	}
}
