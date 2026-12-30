package api_test

import (
	"context"
	"testing"
	"time"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
)

// The two customer subjects of UPGRADE-CHOICE.md, at the API: who may ask,
// whose bot it is, and the codes and reasons of the refusals. The rules
// themselves are tested against the runner in internal/rollout.

func TestInstanceVersionsAndSetAreForTheOwnerAndATrustedCaller(t *testing.T) {
	r := setup(t)
	ctx := context.Background()
	r.addRelease(t, "ver_2", "1.1.0", start.Add(time.Hour))
	r.addRelease(t, "ver_3", "1.2.0", start.Add(2*time.Hour))
	r.addInstance(t, "inst:a", "ver_1") // owned by user:77
	if _, err := r.store.Pool().Exec(ctx, `update servers set images = images || array['r/u@sha256:ver_2', 'r/u@sha256:ver_3']`); err != nil {
		t.Fatal(err)
	}

	ask := func(c creatorv1.Caller, user, inst string) (creatorv1.InstanceVersions, error) {
		return r.api.InstanceVersions(ctx, creatorv1.InstanceRequest{Caller: c, User: user, Instance: inst})
	}
	if _, err := ask(creatorv1.Caller{ServiceID: "panel", ServiceKey: "wrong"}, "user:77", "inst:a"); err == nil {
		t.Fatal("a wrong key was accepted")
	} else if c, _ := code(err); c != "unauthenticated" {
		t.Fatalf("code = %s", c)
	}
	// The user is required: this is the customer's decision, never an operator's.
	if _, err := ask(r.hub, "", "inst:a"); err == nil {
		t.Fatal("a listing with no user")
	} else if c, _ := code(err); c != "invalid_argument" {
		t.Fatalf("code = %s", c)
	}
	// Not yours and does not exist: one answer.
	for _, inst := range []string{"inst:a", "inst:nope"} {
		user := "user:99"
		if inst == "inst:nope" {
			user = "user:77"
		}
		if _, err := ask(r.hub, user, inst); err == nil {
			t.Fatalf("%s: answered", inst)
		} else if c, reason := code(err); c != "not_found" || reason != creatorv1.ReasonNotOwner {
			t.Fatalf("%s: %s/%s", inst, c, reason)
		}
	}
	v, err := ask(r.hub, "user:77", "inst:a")
	if err != nil || v.Current.Version != "1.0.0" || v.ChangesLimit != 5 || len(v.Versions) != 3 || !v.Versions[0].Installable {
		t.Fatalf("listing: %+v %v", v, err)
	}

	set := creatorv1.SetInstanceVersion{Caller: r.hub, User: "user:77", Instance: "inst:a", VersionID: "ver_2", Key: "k1"}
	bad := set
	bad.Key = ""
	if _, err := r.api.InstanceVersionSet(ctx, bad); err == nil {
		t.Fatal("a change with no key")
	} else if c, _ := code(err); c != "invalid_argument" {
		t.Fatalf("code = %s", c)
	}
	other := set
	other.User = "user:99"
	if _, err := r.api.InstanceVersionSet(ctx, other); err == nil {
		t.Fatal("someone else changed the version")
	} else if c, reason := code(err); c != "not_found" || reason != creatorv1.ReasonNotOwner {
		t.Fatalf("%s/%s", c, reason)
	}
	got, err := r.api.InstanceVersionSet(ctx, set)
	if err != nil || got.InFlight == nil || got.InFlight.To.Version != "1.1.0" || got.ChangesUsed != 1 {
		t.Fatalf("set: %+v %v", got, err)
	}
	// The same key again is the same answer; another key meets the change in flight.
	if again, err := r.api.InstanceVersionSet(ctx, set); err != nil || again.InFlight == nil || again.InFlight.Rollout != got.InFlight.Rollout {
		t.Fatalf("repeat: %+v %v", again, err)
	}
	set.Key, set.VersionID = "k2", "ver_3"
	if _, err := r.api.InstanceVersionSet(ctx, set); err == nil {
		t.Fatal("a second change while one runs")
	} else if c, reason := code(err); c != "failed_precondition" || reason != creatorv1.ReasonChangeInProgress {
		t.Fatalf("%s/%s", c, reason)
	}
	set.VersionID = "ver_nope"
	if _, err := r.api.InstanceVersionSet(ctx, set); err == nil {
		t.Fatal("an unknown version")
	}
	// The operator's subjects are unchanged: the customer's change is visible there.
	list, err := r.api.AdminRollouts(ctx, creatorv1.RolloutsRequest{Caller: r.hub, Kind: creatorv1.RolloutCustomer})
	if err != nil || list.Total != 1 || list.Items[0].CreatedBy != "user:77" {
		t.Fatalf("rollouts: %+v %v", list, err)
	}
}
