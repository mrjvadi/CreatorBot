package api_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
)

// The operator decides which releases customers see (dev, released,
// withdrawn), against the real store.

var vkey int

func (r *rig) setState(to creatorv1.VersionState, version, reason string) (creatorv1.VersionChanged, error) {
	vkey++
	return r.api.AdminVersionState(context.Background(), creatorv1.SetVersionState{
		Caller: r.hub, Key: fmt.Sprintf("k%d", vkey), VersionID: version, State: to, Reason: reason, By: "admin:1"})
}

func (r *rig) movePlan(plan, version string) error {
	vkey++
	_, err := r.api.AdminPlanVersion(context.Background(), creatorv1.MovePlanVersion{
		Caller: r.hub, Key: fmt.Sprintf("k%d", vkey), PlanID: plan, VersionID: version, By: "admin:1"})
	return err
}

func (r *rig) versionInfo(t *testing.T, id string) creatorv1.VersionInfo {
	t.Helper()
	l, err := r.api.AdminVersions(context.Background(), creatorv1.VersionsRequest{Caller: r.hub, Product: "uploader"})
	if err != nil || len(l.Items) != 1 {
		t.Fatalf("versions: %+v %v", l, err)
	}
	for _, v := range l.Items[0].Versions {
		if v.ID == id {
			return v
		}
	}
	t.Fatalf("version %s is not listed", id)
	return creatorv1.VersionInfo{}
}

func wantRefusal(t *testing.T, err error, reason string) {
	t.Helper()
	if err == nil {
		t.Fatalf("accepted, want refusal %q", reason)
	}
	if _, got := code(err); got != reason {
		t.Fatalf("refused with %q (%v), want %q", got, err, reason)
	}
}

func TestAReleaseMovesOnlyAlongTheStateMachine(t *testing.T) {
	r := setup(t)
	r.addRelease(t, "ver_2", "1.1.0", start.Add(time.Hour))

	if out, err := r.setState(creatorv1.VersionDev, "ver_2", ""); err != nil || out.State != creatorv1.VersionDev {
		t.Fatalf("to dev: %+v %v", out, err)
	}
	if got := r.versionInfo(t, "ver_2"); got.State != creatorv1.VersionDev || got.Released {
		t.Fatalf("listed as %+v", got)
	}
	if _, err := r.setState(creatorv1.VersionDev, "ver_2", ""); err != nil {
		t.Fatalf("dev to dev is a no-op: %v", err)
	}
	if _, err := r.setState(creatorv1.VersionReleased, "ver_2", ""); err != nil {
		t.Fatalf("back to released: %v", err)
	}
	// A withdrawal needs its reason, in the contract and at most 200 characters.
	if _, err := r.setState(creatorv1.VersionWithdrawn, "ver_2", " "); err == nil {
		t.Fatal("withdrawn with no reason")
	}
	if _, err := r.setState(creatorv1.VersionWithdrawn, "ver_2", strings.Repeat("x", 201)); err == nil {
		t.Fatal("withdrawn with a long reason")
	}
	if _, err := r.setState(creatorv1.VersionWithdrawn, "ver_2", "crashes on start"); err != nil {
		t.Fatalf("withdraw: %v", err)
	}
	got := r.versionInfo(t, "ver_2")
	if got.State != creatorv1.VersionWithdrawn || got.WithdrawnReason != "crashes on start" || got.WithdrawnBy != "admin:1" || got.Released {
		t.Fatalf("listed as %+v", got)
	}
	// Back to dev first; straight to released is refused.
	_, err := r.setState(creatorv1.VersionReleased, "ver_2", "")
	wantRefusal(t, err, creatorv1.ReasonBadTransition)
	if _, err := r.setState(creatorv1.VersionDev, "ver_2", ""); err != nil {
		t.Fatalf("withdrawn to dev: %v", err)
	}
	if got := r.versionInfo(t, "ver_2"); got.WithdrawnReason != "" || got.State != creatorv1.VersionDev {
		t.Fatalf("a withdrawal's reason outlived it: %+v", got)
	}
	// The database refuses a release that is both, whatever Go says.
	if _, err := r.store.Pool().Exec(context.Background(), `update product_versions set released = true, withdrawn_at = now(), withdrawn_reason = 'x' where id = 'ver_2'`); err == nil {
		t.Fatal("a release was released and withdrawn at once")
	}
	if _, err := r.setState(creatorv1.VersionDev, "nope", ""); err == nil {
		t.Fatal("an unknown release")
	}
}

func TestOnlyTheOperatorMovesReleases(t *testing.T) {
	r := setup(t)
	r.addRelease(t, "ver_2", "1.1.0", start.Add(time.Hour))
	for name, c := range map[string]creatorv1.Caller{"ads": r.ads, "edge": r.edge} {
		ctx := context.Background()
		_, e1 := r.api.AdminVersionState(ctx, creatorv1.SetVersionState{Caller: c, Key: "k", VersionID: "ver_2", State: creatorv1.VersionDev, By: "x"})
		_, e2 := r.api.AdminVersionLabel(ctx, creatorv1.SetVersionLabel{Caller: c, Key: "k", VersionID: "ver_2", Label: "1.1.1", By: "x"})
		_, e3 := r.api.AdminVersionDelete(ctx, creatorv1.DeleteVersion{Caller: c, Key: "k", VersionID: "ver_2", By: "x"})
		_, e4 := r.api.AdminPlanVersion(ctx, creatorv1.MovePlanVersion{Caller: c, Key: "k", PlanID: "plan_pro", VersionID: "ver_2", By: "x"})
		for i, err := range []error{e1, e2, e3, e4} {
			if c, _ := code(err); c != "permission_denied" {
				t.Errorf("%s command %d: %v", name, i, err)
			}
		}
	}
	if got := r.versionInfo(t, "ver_2"); got.State != creatorv1.VersionReleased || got.Version != "1.1.0" {
		t.Fatalf("a non-operator changed it: %+v", got)
	}
}

func TestTheSecurityFloorCannotBeHidden(t *testing.T) {
	r := setup(t)
	r.addSecurityRelease(t, "ver_sec", "1.0.1", start.Add(time.Hour))
	for _, to := range []creatorv1.VersionState{creatorv1.VersionDev, creatorv1.VersionWithdrawn} {
		_, err := r.setState(to, "ver_sec", "bad")
		wantRefusal(t, err, creatorv1.ReasonIsSecurityFloor)
	}
	// Deleting it is the same refusal: it was used (it is the floor), so
	// deleting means withdrawing, and the floor cannot be withdrawn.
	_, err := r.api.AdminVersionDelete(context.Background(), creatorv1.DeleteVersion{Caller: r.hub, Key: "kd", VersionID: "ver_sec", Reason: "bad", By: "a"})
	wantRefusal(t, err, creatorv1.ReasonIsSecurityFloor)
	if got := r.versionInfo(t, "ver_sec"); !got.IsFloor || got.CanDelete || got.DeleteBlock != "security_floor" || got.State != creatorv1.VersionReleased {
		t.Fatalf("floor listed as %+v", got)
	}
	// The database says no too.
	if _, err := r.store.Pool().Exec(context.Background(), `update product_versions set released = false where id = 'ver_sec'`); err == nil {
		t.Fatal("the floor was unreleased in SQL")
	}
	// A newer security release moves the floor, and then the older can be hidden.
	r.addSecurityRelease(t, "ver_sec2", "1.0.2", start.Add(2*time.Hour))
	if _, err := r.setState(creatorv1.VersionDev, "ver_sec", ""); err != nil {
		t.Fatalf("hiding the old floor: %v", err)
	}
}

func TestAPlanThatStillSellsAReleaseBlocksHidingIt(t *testing.T) {
	r := setup(t)
	r.addRelease(t, "ver_2", "1.1.0", start.Add(time.Hour))
	r.addRelease(t, "ver_3", "1.2.0", start.Add(2*time.Hour))

	_, err := r.setState(creatorv1.VersionWithdrawn, "ver_1", "broken")
	wantRefusal(t, err, creatorv1.ReasonPlansUseVersion)
	if !strings.Contains(err.Error(), "Pro") || !strings.Contains(err.Error(), "Free") {
		t.Fatalf("the refusal does not name the plans: %v", err)
	}
	v1 := r.versionInfo(t, "ver_1")
	if len(v1.Plans) != 2 || v1.CanDelete || v1.State != creatorv1.VersionReleased {
		t.Fatalf("ver_1: %+v", v1)
	}

	// The move: to a released release of the same product only.
	wantRefusal(t, r.movePlan("plan_pro", "ver_nope"), creatorv1.ReasonNotReleased)
	if _, err := r.setState(creatorv1.VersionDev, "ver_3", ""); err != nil {
		t.Fatal(err)
	}
	wantRefusal(t, r.movePlan("plan_pro", "ver_3"), creatorv1.ReasonNotReleased)
	if err := r.movePlan("nope", "ver_2"); err == nil {
		t.Fatal("moved a plan that does not exist")
	}
	if err := r.movePlan("plan_pro", "ver_2"); err != nil {
		t.Fatal(err)
	}
	if err := r.movePlan("plan_free", "ver_2"); err != nil {
		t.Fatal(err)
	}
	if got := r.versionInfo(t, "ver_2"); len(got.Plans) != 2 {
		t.Fatalf("ver_2 plans: %+v", got.Plans)
	}
	if _, err := r.setState(creatorv1.VersionWithdrawn, "ver_1", "broken"); err != nil {
		t.Fatalf("withdraw after the move: %v", err)
	}
	// An archived plan does not block, and the catalog sells the new release.
	cat, err := r.api.Catalog(context.Background(), creatorv1.CatalogRequest{Caller: r.hub})
	if err != nil || len(cat.Products[0].Plans) != 2 || cat.Products[0].Plans[0].Version != "1.1.0" {
		t.Fatalf("catalog after the move: %+v %v", cat, err)
	}
}

func TestMovingAPlanLeavesRunningBotsAlone(t *testing.T) {
	r := setup(t)
	r.addRelease(t, "ver_2", "1.1.0", start.Add(time.Hour))
	r.addInstance(t, "inst:a", "ver_1")
	if err := r.movePlan("plan_pro", "ver_2"); err != nil {
		t.Fatal(err)
	}
	var running, entitled string
	if err := r.store.Pool().QueryRow(context.Background(),
		`select i.version_id, s.version_id from instances i join subscriptions s on s.id = i.subscription_id where i.id = 'inst:a'`).Scan(&running, &entitled); err != nil {
		t.Fatal(err)
	}
	if running != "ver_1" || entitled != "ver_1" {
		t.Fatalf("a bot moved with its plan: runs %s, entitled %s", running, entitled)
	}
}

func TestADeleteRemovesAnUnusedReleaseAndWithdrawsAUsedOne(t *testing.T) {
	r := setup(t)
	ctx := context.Background()
	r.addRelease(t, "ver_2", "1.1.0", start.Add(time.Hour))
	r.addRelease(t, "ver_3", "1.2.0", start.Add(2*time.Hour))
	r.addInstance(t, "inst:a", "ver_2")
	del := func(key, id, reason string) (creatorv1.VersionChanged, error) {
		return r.api.AdminVersionDelete(ctx, creatorv1.DeleteVersion{Caller: r.hub, Key: key, VersionID: id, Reason: reason, By: "admin:1"})
	}

	if got := r.versionInfo(t, "ver_3"); !got.CanDelete || got.DeleteBlock != "" {
		t.Fatalf("an unused release: %+v", got)
	}
	if got := r.versionInfo(t, "ver_2"); got.CanDelete || got.DeleteBlock != "instances" || got.Instances != 1 {
		t.Fatalf("a used release: %+v", got)
	}
	out, err := del("d1", "ver_3", "")
	if err != nil || out.Outcome != creatorv1.OutcomeDeleted {
		t.Fatalf("delete unused: %+v %v", out, err)
	}
	var n int
	if err := r.store.Pool().QueryRow(ctx, `select count(*) from product_versions where id = 'ver_3'`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("still there: %d %v", n, err)
	}
	// The same key again answers the same, even though the release is gone.
	if again, err := del("d1", "ver_3", ""); err != nil || again.Outcome != creatorv1.OutcomeDeleted {
		t.Fatalf("repeat: %+v %v", again, err)
	}

	// The used one: no reason, no withdrawal; with a reason it is withdrawn, not deleted.
	_, err = del("d2", "ver_2", "")
	wantRefusal(t, err, creatorv1.ReasonReasonRequired)
	out, err = del("d3", "ver_2", "crashes")
	if err != nil || out.Outcome != creatorv1.OutcomeWithdrawn || out.State != creatorv1.VersionWithdrawn {
		t.Fatalf("delete used: %+v %v", out, err)
	}
	if got := r.versionInfo(t, "ver_2"); got.State != creatorv1.VersionWithdrawn || got.Instances != 1 {
		t.Fatalf("after: %+v", got)
	}
	var running string
	if err := r.store.Pool().QueryRow(ctx, `select version_id from instances where id = 'inst:a'`).Scan(&running); err != nil || running != "ver_2" {
		t.Fatalf("the bot was moved: %s %v", running, err)
	}
	// A plan that sells it blocks the withdrawal that a delete would become.
	_, err = del("d4", "ver_1", "x")
	wantRefusal(t, err, creatorv1.ReasonPlansUseVersion)
}

func TestALabelCanBeRenamedAndNeverChangesTheOrder(t *testing.T) {
	r := setup(t)
	ctx := context.Background()
	r.addRelease(t, "ver_2", "1.1.0", start.Add(time.Hour))
	rename := func(id, label string) (creatorv1.VersionChanged, error) {
		vkey++
		return r.api.AdminVersionLabel(ctx, creatorv1.SetVersionLabel{Caller: r.hub, Key: fmt.Sprintf("k%d", vkey), VersionID: id, Label: label, By: "admin:1"})
	}
	if _, err := rename("ver_2", "0.1.0"); err != nil {
		t.Fatal(err)
	}
	_, err := rename("ver_1", "0.1.0")
	wantRefusal(t, err, creatorv1.ReasonLabelTaken)
	for _, bad := range []string{"", "v1", "1.2", "1.2.3 beta", "1.2.3/x", strings.Repeat("1", 70) + ".0.0"} {
		if _, err := rename("ver_2", bad); err == nil {
			t.Errorf("label %q accepted", bad)
		}
	}
	if _, err := rename("ver_2", "1.1.0-rc.1"); err != nil {
		t.Fatalf("a pre-release label: %v", err)
	}
	// ver_2 was created after ver_1, so it is still the newer one, and the
	// newest released one, whatever it is called.
	l, err := r.api.AdminVersions(ctx, creatorv1.VersionsRequest{Caller: r.hub})
	if err != nil || l.Items[0].Versions[0].ID != "ver_2" || !l.Items[0].Versions[0].Latest {
		t.Fatalf("order: %+v %v", l, err)
	}
	// A rename is allowed in every state, withdrawn included.
	if _, err := r.setState(creatorv1.VersionWithdrawn, "ver_2", "bad"); err != nil {
		t.Fatal(err)
	}
	if _, err := rename("ver_2", "0.1.1"); err != nil {
		t.Fatalf("renaming a withdrawn release: %v", err)
	}
}

func TestAnOperatorCommandWithTheSameKeyDoesWhatItDidBefore(t *testing.T) {
	r := setup(t)
	ctx := context.Background()
	r.addRelease(t, "ver_2", "1.1.0", start.Add(time.Hour))
	req := creatorv1.SetVersionState{Caller: r.hub, Key: "same", VersionID: "ver_2", State: creatorv1.VersionDev, By: "admin:1"}
	if _, err := r.api.AdminVersionState(ctx, req); err != nil {
		t.Fatal(err)
	}
	if _, err := r.setState(creatorv1.VersionReleased, "ver_2", ""); err != nil {
		t.Fatal(err)
	}
	// The old key must not hide the release again.
	out, err := r.api.AdminVersionState(ctx, req)
	if err != nil || out.State != creatorv1.VersionDev {
		t.Fatalf("repeat: %+v %v", out, err)
	}
	if got := r.versionInfo(t, "ver_2"); got.State != creatorv1.VersionReleased {
		t.Fatalf("a repeated key changed the state again: %+v", got)
	}
	var n int
	if err := r.store.Pool().QueryRow(ctx, `select count(*) from version_admin_log where actor = 'admin:1' and subject = 'ver_2'`).Scan(&n); err != nil || n != 2 {
		t.Fatalf("audit rows = %d %v, want 2", n, err)
	}
}
