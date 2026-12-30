package api_test

import (
	"context"
	"testing"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"

	"github.com/mrjvadi/creator/internal/api"
	"github.com/mrjvadi/creator/internal/catalog"
)

func tagServer(t *testing.T, r *rig, id string, tags []string, accept bool) {
	t.Helper()
	_, err := r.api.AdminServerPlacement(context.Background(), creatorv1.SetServerPlacement{
		Caller: r.hub, Server: id, Operator: "user:1", Reason: "test", Tags: &tags, AcceptUntagged: &accept})
	if err != nil {
		t.Fatal(err)
	}
}

func buyBot(r *rig, user, plan, key, bot string) error {
	_, err := r.api.Purchase(context.Background(), creatorv1.PurchaseRequest{
		Caller: r.hub, User: user, Plan: plan, Key: key, Title: "b", Username: bot})
	return err
}

// S2 + S4: a plan whose tags no live server carries is refused before the
// wallet is touched, and the free pool says so in its own words.
func TestNoRoomIsRefusedBeforeAnyMoneyMoves(t *testing.T) {
	r := setup(t)
	ctx := context.Background()
	tagServer(t, r, "srv_1", []string{"free"}, false)

	// untagged paid plan: no server accepts untagged plans now
	err := buyBot(r, "user:7", "plan_pro", "k1", "probot")
	if c, reason := code(err); c != api.CodeFailedPrecondition || reason != creatorv1.ReasonNoCapacity {
		t.Fatalf("want no_capacity, got %v", err)
	}
	if r.wallet.holds != 0 {
		t.Fatal("a refused purchase held money")
	}

	// a free plan tagged for a tag no server carries
	if err := r.store.SavePlan(ctx, catalog.Plan{ID: "plan_film", Product: "prod_1", Version: "ver_1", Title: "Film", Free: true,
		Term: catalog.Term{Days: 30}, ServerTags: []string{"film"}, CreatedAt: start}); err != nil {
		t.Fatal(err)
	}
	err = buyBot(r, "user:7", "plan_film", "k2", "filmbot")
	if c, reason := code(err); c != api.CodeFailedPrecondition || reason != creatorv1.ReasonNoCapacityFree {
		t.Fatalf("want no_capacity_free, got %v", err)
	}

	// the shop window shows both as full
	cat, _ := r.api.Catalog(ctx, creatorv1.CatalogRequest{Caller: r.hub})
	full := map[string]bool{}
	for _, p := range cat.Products[0].Plans {
		full[p.ID] = p.Full
	}
	if !full["plan_pro"] || !full["plan_film"] {
		t.Fatalf("full flags: %v", full)
	}

	// a plan tagged "free" installs on the free-tagged server
	if err := r.store.SavePlan(ctx, catalog.Plan{ID: "plan_tagged", Product: "prod_1", Version: "ver_1", Title: "T", Free: true,
		Term: catalog.Term{Days: 30}, ServerTags: []string{"free", "x"}, CreatedAt: start}); err != nil {
		t.Fatal(err)
	}
	if err := buyBot(r, "user:7", "plan_tagged", "k3", "taggedbot"); err != nil {
		t.Fatalf("a tag match must install: %v", err)
	}
}

// S3: a per-user cap counts live bots and in-flight purchases; removing frees it.
func TestPerUserLimitOnAFreePlan(t *testing.T) {
	r := setup(t)
	ctx := context.Background()
	one := 1
	if err := r.store.SavePlan(ctx, catalog.Plan{ID: "plan_once", Product: "prod_1", Version: "ver_1", Title: "Once", Free: true,
		Term: catalog.Term{Days: 30}, MaxPerUser: &one, CreatedAt: start}); err != nil {
		t.Fatal(err)
	}
	if err := buyBot(r, "user:7", "plan_once", "a", "firstbot"); err != nil {
		t.Fatal(err)
	}
	err := buyBot(r, "user:7", "plan_once", "b", "secondbot")
	if c, reason := code(err); c != api.CodeFailedPrecondition || reason != creatorv1.ReasonLimitPerUser {
		t.Fatalf("want limit_per_user, got %v", err)
	}
	if err := buyBot(r, "user:8", "plan_once", "c", "otherbot"); err != nil {
		t.Fatalf("another user is not limited: %v", err)
	}
}

// S5: the operator sees tags, room per tag and a warning when no server has one.
func TestOperatorSeesTagRoomAndMissingTags(t *testing.T) {
	r := setup(t)
	ctx := context.Background()
	tagServer(t, r, "srv_1", []string{"pro", "film"}, true)
	if err := r.store.SavePlan(ctx, catalog.Plan{ID: "plan_ghost", Product: "prod_1", Version: "ver_1", Title: "Ghost", Free: true,
		Term: catalog.Term{Days: 30}, ServerTags: []string{"ghost"}, CreatedAt: start}); err != nil {
		t.Fatal(err)
	}
	servers, err := r.api.AdminServers(ctx, creatorv1.AdminRequest{Caller: r.hub})
	if err != nil || len(servers.TagSlots) != 2 || servers.TagSlots[0].Tag != "film" || servers.TagSlots[0].Total != 10 {
		t.Fatalf("tag slots: %+v %v", servers.TagSlots, err)
	}
	if got := servers.Items[0]; len(got.Tags) != 2 || !got.AcceptUntagged {
		t.Fatalf("server view: %+v", got)
	}
	list, err := r.api.AdminCatalog(ctx, creatorv1.AdminRequest{Caller: r.hub})
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range list.Items[0].Plans {
		switch p.ID {
		case "plan_ghost":
			if !p.NoServer {
				t.Fatal("a plan nobody can host must warn")
			}
		case "plan_pro":
			if p.NoServer || p.TotalSlots != 10 {
				t.Fatalf("pro plan: %+v", p)
			}
		}
	}
}
