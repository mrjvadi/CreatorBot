package api_test

import (
	"context"
	"testing"
	"time"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"

	"github.com/mrjvadi/creator/internal/catalog"
	"github.com/mrjvadi/creator/internal/instance"
)

// The ten version-upgrade subjects, against the real store.

func (r *rig) addInstance(t *testing.T, id, version string) {
	t.Helper()
	ctx := context.Background()
	pool := r.store.Pool()
	sub := "sub:" + id
	if _, err := pool.Exec(ctx, `insert into subscriptions (id, user_id, plan_id, version_id, started_at, expires_at, grace_until)
		values ($1, 'user:77', 'plan_pro', $2, $3, $4, $5)`, sub, version, start, start.Add(30*24*time.Hour), start.Add(33*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `insert into instances (id, subscription_id, product_id, version_id, server_id, desired, observed, observed_at, title, username)
		values ($1, $2, 'prod_1', $3, 'srv_1', 'running', 'running', $4, $5, $6)`, id, sub, version, start, "Bot "+id, "bot_"+id); err != nil {
		t.Fatal(err)
	}
}

func (r *rig) addRelease(t *testing.T, id, name string, at time.Time) {
	t.Helper()
	if err := r.store.SaveVersion(context.Background(), catalog.ProductVersion{
		ID: catalog.VersionID(id), Product: "prod_1", Version: name, ArtifactRef: "r/u@sha256:" + id, Released: true, CreatedAt: at}); err != nil {
		t.Fatal(err)
	}
}

// addSecurityRelease adds a released security version: the only kind a fleet
// rollout may target.
func (r *rig) addSecurityRelease(t *testing.T, id, name string, at time.Time) {
	t.Helper()
	if err := r.store.SaveVersion(context.Background(), catalog.ProductVersion{
		ID: catalog.VersionID(id), Product: "prod_1", Version: name, ArtifactRef: "r/u@sha256:" + id, Released: true, Security: true, Notes: "fix", CreatedAt: at}); err != nil {
		t.Fatal(err)
	}
}

func TestRolloutSubjectsAreOperatorOnly(t *testing.T) {
	r := setup(t)
	ctx := context.Background()
	bad := creatorv1.Caller{ServiceID: "panel", ServiceKey: "nope"}
	for name, c := range map[string]creatorv1.Caller{"ads (a service, not an operator)": r.ads, "edge": r.edge, "a wrong key": bad} {
		want := "permission_denied"
		if name == "a wrong key" {
			want = "unauthenticated"
		}
		calls := map[string]error{}
		_, calls["versions"] = r.api.AdminVersions(ctx, creatorv1.VersionsRequest{Caller: c})
		_, calls["prepare"] = r.api.AdminVersionPrepare(ctx, creatorv1.PrepareVersion{Caller: c, Key: "k", Product: "uploader", Version: "1.0.0", By: "x"})
		_, calls["rollouts"] = r.api.AdminRollouts(ctx, creatorv1.RolloutsRequest{Caller: c})
		_, calls["rollout"] = r.api.AdminRollout(ctx, creatorv1.RolloutRequest{Caller: c, Rollout: "x"})
		_, calls["start"] = r.api.AdminRolloutStart(ctx, creatorv1.StartRollout{Caller: c, Key: "k", Product: "uploader", ToVersion: "1.0.0", By: "x"})
		_, calls["pause"] = r.api.AdminRolloutPause(ctx, creatorv1.RolloutAction{Caller: c, Rollout: "x", By: "x"})
		_, calls["resume"] = r.api.AdminRolloutResume(ctx, creatorv1.RolloutAction{Caller: c, Rollout: "x", By: "x"})
		_, calls["abort"] = r.api.AdminRolloutAbort(ctx, creatorv1.RolloutAction{Caller: c, Rollout: "x", By: "x"})
		_, calls["upgrade"] = r.api.AdminInstanceUpgrade(ctx, creatorv1.UpgradeInstance{Caller: c, Key: "k", Instance: "i", ToVersion: "1", By: "x"})
		_, calls["rollback"] = r.api.AdminInstanceRollback(ctx, creatorv1.RollbackInstance{Caller: c, Key: "k", Instance: "i", By: "x"})
		for sub, err := range calls {
			if got, _ := code(err); got != want {
				t.Errorf("%s / %s: code %q, want %q (%v)", name, sub, got, want, err)
			}
		}
	}
}

func TestStartingAndRunningARolloutThroughTheAPI(t *testing.T) {
	r := setup(t)
	ctx := context.Background()
	r.addSecurityRelease(t, "ver_2", "1.1.0", start.Add(time.Hour))
	r.addInstance(t, "inst:a", "ver_1")
	r.addInstance(t, "inst:b", "ver_1")

	// Validation is the contract's.
	if _, err := r.api.AdminRolloutStart(ctx, creatorv1.StartRollout{Caller: r.hub, Product: "uploader", ToVersion: "1.1.0", By: "op"}); err == nil {
		t.Fatal("a start with no key was accepted")
	} else if c, _ := code(err); c != "invalid_argument" {
		t.Fatalf("code = %s", c)
	}
	if _, err := r.api.AdminRolloutStart(ctx, creatorv1.StartRollout{Caller: r.hub, Key: "k", Product: "nope", ToVersion: "1.1.0", By: "op"}); err == nil {
		t.Fatal("unknown product")
	} else if c, _ := code(err); c != "not_found" {
		t.Fatalf("code = %s", c)
	}

	req := creatorv1.StartRollout{Caller: r.hub, Key: "form-1", Product: "uploader", ToVersion: "1.1.0", BatchSize: 1, IncludeGrace: true, By: "op1"}
	ro, err := r.api.AdminRolloutStart(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if ro.Kind != creatorv1.RolloutFleet || ro.Counts.Total != 2 || ro.Counts.Pending != 2 || ro.ToVersion != "1.1.0" || ro.CreatedBy != "op1" || ro.State != creatorv1.RolloutRunning {
		t.Fatalf("rollout = %+v", ro)
	}
	// The same form again is the same rollout; another form meets the open one.
	if again, err := r.api.AdminRolloutStart(ctx, req); err != nil || again.ID != ro.ID {
		t.Fatalf("repeat: %+v %v", again, err)
	}
	req.Key = "form-2"
	if _, err := r.api.AdminRolloutStart(ctx, req); err == nil {
		t.Fatal("a second open rollout")
	} else if c, reason := code(err); c != "failed_precondition" || reason != creatorv1.ReasonRolloutActive {
		t.Fatalf("code = %s/%s", c, reason)
	}

	// Pause, resume, abort.
	p, err := r.api.AdminRolloutPause(ctx, creatorv1.RolloutAction{Caller: r.hub, Rollout: ro.ID, By: "op1", Note: "wait"})
	if err != nil || p.State != creatorv1.RolloutPaused || p.PausedBy != creatorv1.PausedByOperator {
		t.Fatalf("pause: %+v %v", p, err)
	}
	if _, err := r.api.AdminRolloutPause(ctx, creatorv1.RolloutAction{Caller: r.hub, Rollout: ro.ID, By: "op1"}); err != nil {
		t.Fatalf("pause twice: %v", err)
	}
	res, err := r.api.AdminRolloutResume(ctx, creatorv1.RolloutAction{Caller: r.hub, Rollout: ro.ID, By: "op1"})
	if err != nil || res.State != creatorv1.RolloutRunning {
		t.Fatalf("resume: %+v %v", res, err)
	}
	if _, err := r.api.AdminRolloutResume(ctx, creatorv1.RolloutAction{Caller: r.hub, Rollout: ro.ID, By: "op1"}); err == nil {
		t.Fatal("resume of a running rollout")
	} else if _, reason := code(err); reason != creatorv1.ReasonRolloutNotPaused {
		t.Fatalf("reason = %s", reason)
	}
	ab, err := r.api.AdminRolloutAbort(ctx, creatorv1.RolloutAction{Caller: r.hub, Rollout: ro.ID, By: "op1"})
	if err != nil || ab.State != creatorv1.RolloutAborted || ab.Counts.Skipped != 2 {
		t.Fatalf("abort: %+v %v", ab, err)
	}
	if _, err := r.api.AdminRolloutPause(ctx, creatorv1.RolloutAction{Caller: r.hub, Rollout: ro.ID, By: "op1"}); err == nil {
		t.Fatal("pause of an aborted rollout")
	} else if _, reason := code(err); reason != creatorv1.ReasonRolloutFinished {
		t.Fatalf("reason = %s", reason)
	}
	if _, err := r.api.AdminRolloutPause(ctx, creatorv1.RolloutAction{Caller: r.hub, Rollout: "ro_nothing", By: "op1"}); err == nil {
		t.Fatal("unknown rollout")
	} else if c, _ := code(err); c != "not_found" {
		t.Fatalf("code = %s", c)
	}

	// The lists.
	list, err := r.api.AdminRollouts(ctx, creatorv1.RolloutsRequest{Caller: r.hub, Product: "uploader", State: creatorv1.RolloutAborted})
	if err != nil || list.Total != 1 || list.Items[0].ID != ro.ID {
		t.Fatalf("rollouts: %+v %v", list, err)
	}
	if list, _ = r.api.AdminRollouts(ctx, creatorv1.RolloutsRequest{Caller: r.hub, State: creatorv1.RolloutRunning}); list.Total != 0 {
		t.Fatalf("running: %+v", list)
	}
	det, err := r.api.AdminRollout(ctx, creatorv1.RolloutRequest{Caller: r.hub, Rollout: ro.ID})
	if err != nil || det.ItemsTotal != 2 || len(det.Items) != 2 || det.Items[0].State != creatorv1.ItemSkipped || det.Items[0].Reason != creatorv1.ItemReasonAborted || det.Items[0].FromVersion != "1.0.0" {
		t.Fatalf("detail: %+v %v", det, err)
	}
	if det, _ = r.api.AdminRollout(ctx, creatorv1.RolloutRequest{Caller: r.hub, Rollout: ro.ID, ItemState: creatorv1.ItemDone}); len(det.Items) != 0 {
		t.Fatalf("filter: %+v", det)
	}
}

func TestVersionsAndTheInstanceViewShowWhatRunsAndWhatFailed(t *testing.T) {
	r := setup(t)
	ctx := context.Background()
	r.addRelease(t, "ver_2", "1.1.0", start.Add(time.Hour))
	r.addInstance(t, "inst:a", "ver_1")

	vs, err := r.api.AdminVersions(ctx, creatorv1.VersionsRequest{Caller: r.hub})
	if err != nil || len(vs.Items) != 1 {
		t.Fatalf("versions: %+v %v", vs, err)
	}
	p := vs.Items[0]
	if p.Product != "uploader" || p.Migrates || len(p.Versions) != 2 || p.Versions[0].Version != "1.1.0" || !p.Versions[0].Latest || p.Versions[1].Latest {
		t.Fatalf("product = %+v", p)
	}
	if p.Behind != 1 || p.Versions[1].Instances != 1 || p.Versions[1].Running != 1 || p.Versions[0].Instances != 0 {
		t.Fatalf("counts = %+v", p)
	}
	if len(p.Versions[1].Servers) != 1 || p.Versions[1].Servers[0].Server != "srv_1" || !p.Versions[1].Servers[0].HasImage {
		t.Fatalf("servers = %+v", p.Versions[1].Servers)
	}
	if p.Versions[0].Servers[0].HasImage {
		t.Fatalf("1.1.0 is not on srv_1: %+v", p.Versions[0].Servers)
	}

	// Preparing a release of a product with no shared schema is a no-op that
	// still answers where it stands.
	prep, err := r.api.AdminVersionPrepare(ctx, creatorv1.PrepareVersion{Caller: r.hub, Key: "p", Product: "uploader", Version: "1.1.0", By: "op"})
	if err != nil || prep.Version != "1.1.0" || len(prep.Servers) == 0 || prep.Servers[0].Migration != "" {
		t.Fatalf("prepare: %+v %v", prep, err)
	}

	// A single upgrade that the agent rolls back shows on the instance.
	ro, err := r.api.AdminInstanceUpgrade(ctx, creatorv1.UpgradeInstance{Caller: r.hub, Key: "u1", Instance: "inst:a", ToVersion: "1.1.0", By: "op"})
	if err != nil || ro.Kind != creatorv1.RolloutSingle || ro.Counts.Total != 1 {
		t.Fatalf("upgrade: %+v %v", ro, err)
	}
	o, err := r.store.Owned(ctx, instance.ID("inst:a"))
	if err != nil {
		t.Fatal(err)
	}
	view := r.api.InstanceViewForTest(o)
	if view.Version != "1.0.0" || view.Upgrade == nil || view.Upgrade.State != creatorv1.ItemPending || view.Upgrade.Target != "1.1.0" || view.PrevVersion != "" {
		t.Fatalf("view while pending = %+v", view)
	}
	pool := r.store.Pool()
	if _, err := pool.Exec(ctx, `update rollout_items set state = 'rolled_back', reason = 'unhealthy', finished_at = now(), updated_at = now()`); err != nil {
		t.Fatal(err)
	}
	o, _ = r.store.Owned(ctx, instance.ID("inst:a"))
	view = r.api.InstanceViewForTest(o)
	if view.Version != "1.0.0" || view.Upgrade == nil || view.Upgrade.State != creatorv1.ItemRolledBack || view.Upgrade.Reason != "unhealthy" {
		t.Fatalf("view after a rollback = %+v", view)
	}
	// ...and a done one does not (nothing to see) but records what a rollback returns to.
	if _, err := pool.Exec(ctx, `update rollout_items set state = 'done', reason = null;
		update instances set prev_version_id = version_id, version_id = 'ver_2'`); err != nil {
		t.Fatal(err)
	}
	o, _ = r.store.Owned(ctx, instance.ID("inst:a"))
	view = r.api.InstanceViewForTest(o)
	if view.Version != "1.1.0" || view.PrevVersion != "1.0.0" || view.Upgrade != nil {
		t.Fatalf("view after success = %+v", view)
	}
	rb, err := r.api.AdminInstanceRollback(ctx, creatorv1.RollbackInstance{Caller: r.hub, Key: "rb1", Instance: "inst:a", By: "op"})
	if err != nil || rb.Kind != creatorv1.RolloutRollback || rb.ToVersion != "1.0.0" {
		t.Fatalf("rollback: %+v %v", rb, err)
	}
	if _, err := r.api.AdminInstanceUpgrade(ctx, creatorv1.UpgradeInstance{Caller: r.hub, Key: "u2", Instance: "inst:a", ToVersion: "1.0.0", By: "op"}); err == nil {
		t.Fatal("a downgrade without allow_downgrade")
	} else if _, reason := code(err); reason != creatorv1.ReasonDowngradeRefused {
		t.Fatalf("reason = %s", reason)
	}
}
