package saga_test

import (
	"context"
	"testing"

	"github.com/mrjvadi/creator/internal/packages"
	"github.com/mrjvadi/creator/internal/saga"
	"github.com/mrjvadi/creator/internal/store"
)

func TestAReleasedHoldIsNeverGrantedAsAPaidPackage(t *testing.T) {
	r := setup(t, saga.Config{})
	ctx := context.Background()
	if _, err := r.store.Pool().Exec(ctx, `truncate package_orders, packages, package_plans cascade`); err != nil {
		t.Fatal(err)
	}
	plan := packages.Plan{ID: "pp_1", Title: "Pack", Price: ton(1_000_000_000), Term: r.offer.Plan.Term,
		MaxBots: 2, RAMMB: 256, CPUMillis: 500, CreatedAt: start}
	if err := r.store.CreatePackagePlan(ctx, plan); err != nil {
		t.Fatal(err)
	}
	o := store.Order{ID: "ord_1", User: "user_1", Plan: plan.ID, Price: plan.Price, State: store.OrderRequested}
	if err := r.store.BeginOrder(ctx, o); err != nil {
		t.Fatal(err)
	}
	r.sweep(t) // requested -> held
	r.releaseBehindTheirBack(t, o.HoldID())
	r.sweep(t)

	got, err := r.store.Order(ctx, o.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.State != store.OrderFailed {
		t.Fatalf("the order is %s; a released hold must not become a package", got.State)
	}
	if _, err := r.store.Package(ctx, o.NewPackageID()); err == nil {
		t.Fatal("a package was created without payment")
	}
}
