package api_test

import (
	"context"
	"testing"
	"time"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
)

// What a customer sees of dev and withdrawn releases.

func (r *rig) listFor(t *testing.T, c creatorv1.Caller, user string, admin bool) creatorv1.InstanceVersions {
	t.Helper()
	v, err := r.api.InstanceVersions(context.Background(), creatorv1.InstanceRequest{Caller: c, User: user, Instance: "inst:a", PlatformAdmin: admin})
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func hasVersion(v creatorv1.InstanceVersions, id string) bool {
	for _, o := range v.Versions {
		if o.ID == id {
			return true
		}
	}
	return false
}

func devRig(t *testing.T) *rig {
	r := setup(t)
	r.addRelease(t, "ver_dev", "2.0.0", start.Add(time.Hour))
	r.addRelease(t, "ver_bad", "1.5.0", start.Add(30*time.Minute))
	r.addInstance(t, "inst:a", "ver_1")
	if _, err := r.store.Pool().Exec(context.Background(), `update servers set images = images || array['r/u@sha256:ver_dev', 'r/u@sha256:ver_bad']`); err != nil {
		t.Fatal(err)
	}
	if _, err := r.setState(creatorv1.VersionDev, "ver_dev", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := r.setState(creatorv1.VersionWithdrawn, "ver_bad", "crashes"); err != nil {
		t.Fatal(err)
	}
	return r
}

func TestADevReleaseIsSeenOnlyByAPlatformAdminOnTheirOwnBot(t *testing.T) {
	r := devRig(t)
	if hasVersion(r.listFor(t, r.hub, "user:77", false), "ver_dev") {
		t.Fatal("a customer saw a dev release")
	}
	// The claim is ignored from a caller that is not an operator.
	if hasVersion(r.listFor(t, r.ads, "user:77", true), "ver_dev") {
		t.Fatal("a non-operator vouched for an admin")
	}
	got := r.listFor(t, r.hub, "user:77", true)
	if !hasVersion(got, "ver_dev") || got.Versions[0].State != creatorv1.VersionDev || got.Versions[0].IsLatest {
		t.Fatalf("an admin owner's list: %+v", got.Versions)
	}
	// An admin who does not own the bot gets no more than anyone.
	if _, err := r.api.InstanceVersions(context.Background(), creatorv1.InstanceRequest{Caller: r.hub, User: "user:99", Instance: "inst:a", PlatformAdmin: true}); err == nil {
		t.Fatal("an admin read someone else's bot")
	}
	set := creatorv1.SetInstanceVersion{Caller: r.hub, User: "user:77", Instance: "inst:a", VersionID: "ver_dev", Key: "k1"}
	_, err := r.api.InstanceVersionSet(context.Background(), set)
	wantRefusal(t, err, creatorv1.ReasonUnknownVersion)
	set.PlatformAdmin = true
	if out, err := r.api.InstanceVersionSet(context.Background(), set); err != nil || out.InFlight == nil || out.InFlight.To.Version != "2.0.0" {
		t.Fatalf("an admin installing dev on their bot: %+v %v", out, err)
	}
}

func TestAWithdrawnReleaseIsGoneFromListsAndRefusedInSet(t *testing.T) {
	r := devRig(t)
	for _, admin := range []bool{false, true} {
		if hasVersion(r.listFor(t, r.hub, "user:77", admin), "ver_bad") {
			t.Fatalf("admin=%v saw a withdrawn release", admin)
		}
	}
	set := creatorv1.SetInstanceVersion{Caller: r.hub, User: "user:77", Instance: "inst:a", VersionID: "ver_bad", Key: "k1", PlatformAdmin: true}
	_, err := r.api.InstanceVersionSet(context.Background(), set)
	wantRefusal(t, err, creatorv1.ReasonVersionWithdrawn)
}

func TestABotOnAWithdrawnReleaseSeesItAsWithdrawnWithTheReason(t *testing.T) {
	r := devRig(t)
	if _, err := r.store.Pool().Exec(context.Background(), `update instances set version_id = 'ver_bad' where id = 'inst:a'`); err != nil {
		t.Fatal(err)
	}
	cur := r.listFor(t, r.hub, "user:77", false).Current
	if cur.State != creatorv1.VersionWithdrawn || cur.WithdrawnReason != "crashes" {
		t.Fatalf("current: %+v", cur)
	}
}

func TestANewPurchaseNeverLandsOnAReleaseThatIsNotReleased(t *testing.T) {
	r := setup(t)
	for _, state := range []string{"released = false", "released = false, withdrawn_at = now(), withdrawn_reason = 'x'"} {
		if _, err := r.store.Pool().Exec(context.Background(), `update product_versions set `+state+` where id = 'ver_1'`); err != nil {
			t.Fatal(err)
		}
		_, err := r.api.Purchase(context.Background(), creatorv1.PurchaseRequest{Caller: r.hub, User: "user:5", Plan: "plan_free", Title: "x", Key: "buy-" + state[:8]})
		wantRefusal(t, err, "not_for_sale")
		cat, err := r.api.Catalog(context.Background(), creatorv1.CatalogRequest{Caller: r.hub})
		if err != nil || len(cat.Products) != 0 && len(cat.Products[0].Plans) != 0 {
			t.Fatalf("catalog shows plans of a hidden release: %+v %v", cat, err)
		}
	}
}
