package main

import (
	"context"
	"fmt"
	"strings"
	"time"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
	"github.com/mrjvadi/platform-sdk-go/natsx"
)

func finished(d creatorv1.RolloutDetail) bool { return d.Rollout.State.Finished() }

func (r *runner) mustContainers(i inst) (main *ctr, prev, failed []ctr, err error) {
	cs, err := containers(i.id)
	if err != nil {
		return nil, nil, nil, err
	}
	main, prev, failed = roles(cs)
	return main, prev, failed, nil
}

// expectRunning checks the instance's one live container runs the image.
func (r *runner) expectRunning(i inst, imageID, what string) (*ctr, error) {
	m, prev, _, err := r.mustContainers(i)
	if err != nil {
		return nil, err
	}
	if m == nil {
		return nil, fmt.Errorf("%s: no container for %s", what, i.id)
	}
	if m.State != "running" || m.ImageID != imageID {
		return nil, fmt.Errorf("%s: container %s is %s on %.19s, want running on %.19s", what, m.Name, m.State, m.ImageID, imageID)
	}
	if len(prev) != 0 {
		return nil, fmt.Errorf("%s: a -prev container is left behind: %s", what, prev[0].Name)
	}
	return m, nil
}

func (r *runner) hasMigration(ctx context.Context, version string) (bool, error) {
	var n int
	err := r.up.QueryRow(ctx, `select count(*) from schema_migrations where version = $1`, version).Scan(&n)
	return n == 1, err
}

func (r *runner) codeKept(ctx context.Context, i inst) error {
	var n int
	if err := r.up.QueryRow(ctx, `select count(*) from codes where instance_id = $1 and id = 'keep'`, i.id).Scan(&n); err != nil || n != 1 {
		return fmt.Errorf("the code created before the upgrade is gone for %s (count %d, err %v)", i.id, n, err)
	}
	return nil
}

func jobContainers(product, version string) (int, string, error) {
	out, err := docker("ps", "-a", "--filter", "label=platform.job=migrate", "--filter", "label=platform.product="+product,
		"--filter", "label=platform.version="+version, "--format", "{{.Names}} {{.Status}}")
	if err != nil {
		return 0, out, err
	}
	if out == "" {
		return 0, "", nil
	}
	return len(strings.Split(out, "\n")), out, nil
}

// ── a ──────────────────────────────────────────────────────────────────────

func (r *runner) scenarioA(ctx context.Context) (string, error) {
	i := r.a
	before, _, _, err := r.mustContainers(i)
	if err != nil || before == nil || before.ImageID != r.oldRef {
		return "", fmt.Errorf("instance A should run the 1.0.0 image first: %+v err %v", before, err)
	}
	ro, err := r.upgrade(ctx, i, "1.1.0", false)
	if err != nil {
		return "", err
	}
	det, err := r.waitRollout(ctx, ro.ID, 4*time.Minute, "A done", finished)
	if err != nil {
		return "", err
	}
	it, _ := r.item(det, i.id)
	if it.State != creatorv1.ItemDone {
		return "", fmt.Errorf("item is %s/%s, want done; %s", it.State, it.Reason, itemsText(det))
	}
	if err := r.waitRunning(ctx, i, time.Minute); err != nil {
		return "", err
	}
	x, err := r.instance(ctx, i)
	if err != nil {
		return "", err
	}
	if x.Version != "1.1.0" || x.PrevVersion != "1.0.0" {
		return "", fmt.Errorf("instance says version %q prev %q, want 1.1.0 / 1.0.0", x.Version, x.PrevVersion)
	}
	m, err := r.expectRunning(i, idOf(r.single.ver["1.1.0"].ref), "after upgrade")
	if err != nil {
		return "", err
	}
	_, _, failed, _ := r.mustContainers(i)
	if len(failed) != 0 {
		return "", fmt.Errorf("a -failed container exists after a successful upgrade")
	}
	if ok, err := r.hasMigration(ctx, "0015_e2e_dev_next"); err != nil || !ok {
		return "", fmt.Errorf("0015 is not recorded in schema_migrations exactly once (ok=%v err=%v)", ok, err)
	}
	var tbl bool
	if err := r.up.QueryRow(ctx, `select to_regclass('public.e2e_upgrade_marker') is not null`).Scan(&tbl); err != nil || !tbl {
		return "", fmt.Errorf("the migration's table does not exist (err %v)", err)
	}
	st, _, attempt, err := r.migrationState(ctx, r.single, "1.1.0")
	if err != nil || st != "succeeded" || attempt != 1 {
		return "", fmt.Errorf("creator says migration %q attempt %d (err %v), want succeeded / 1", st, attempt, err)
	}
	n, jobs, err := jobContainers("uptest", "1.1.0")
	if err != nil || n != 1 {
		return "", fmt.Errorf("migrate job containers for uptest 1.1.0: %d (%s) err %v, want exactly 1", n, jobs, err)
	}
	if err := r.codeKept(ctx, i); err != nil {
		return "", err
	}
	return fmt.Sprintf("item done, 1.0.0 -> 1.1.0 (prev 1.0.0), new container %.12s runs the dev-next image, no -prev/-failed left, migration 0015 applied once (1 job container: %s), code 'keep' still there", m.ID, jobs), nil
}

// ── e ──────────────────────────────────────────────────────────────────────

func (r *runner) scenarioE(ctx context.Context) (string, error) {
	i := r.a
	ro, err := natsx.Request[creatorv1.RollbackInstance, creatorv1.Rollout](ctx, r.nc, creatorv1.SubjAdminInstanceRollback, creatorv1.RollbackInstance{
		Caller: r.caller, Key: fmt.Sprintf("rb-%s-%d", r.runID, time.Now().UnixNano()), Instance: i.id, By: by})
	if err != nil {
		return "", fmt.Errorf("rollback request: %w", err)
	}
	if ro.Kind != creatorv1.RolloutRollback {
		return "", fmt.Errorf("rollout kind %s, want rollback", ro.Kind)
	}
	det, err := r.waitRollout(ctx, ro.ID, 4*time.Minute, "rollback done", finished)
	if err != nil {
		return "", err
	}
	it, _ := r.item(det, i.id)
	if it.State != creatorv1.ItemDone || it.ToVersion != "1.0.0" {
		return "", fmt.Errorf("rollback item is %s/%s to %q, want done to 1.0.0", it.State, it.Reason, it.ToVersion)
	}
	if err := r.waitRunning(ctx, i, time.Minute); err != nil {
		return "", err
	}
	x, _ := r.instance(ctx, i)
	if x.Version != "1.0.0" {
		return "", fmt.Errorf("instance says %q after the rollback", x.Version)
	}
	m, err := r.expectRunning(i, r.oldRef, "after rollback")
	if err != nil {
		return "", err
	}
	if err := r.codeKept(ctx, i); err != nil {
		return "", err
	}
	// The schema is expand-only: the old code runs on the new schema.
	return fmt.Sprintf("rollback rollout %s done, instance back on 1.0.0 (container %.12s on the old image) with the newer schema in place, code 'keep' still there", ro.ID, m.ID), nil
}

// ── b ──────────────────────────────────────────────────────────────────────

func (r *runner) scenarioB(ctx context.Context) (string, error) {
	kinds := []struct{ ver, word string }{
		{"1.3.0", "config_invalid"}, // exits 78 at start
		{"1.3.1", "unhealthy"},      // never healthy
		{"1.3.2", "crash_loop"},     // healthy, then dies
	}
	var lines []string
	for _, k := range kinds {
		line, err := r.brokenRollout(ctx, k.ver, k.word)
		if err != nil {
			return "", fmt.Errorf("%s: %w", k.ver, err)
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "; "), nil
}

func (r *runner) brokenRollout(ctx context.Context, ver, wantReason string) (string, error) {
	p := r.fleet
	all := []inst{r.p1, r.p2}
	ids := map[string]string{}
	for _, i := range all {
		m, _, _, err := r.mustContainers(i)
		if err != nil || m == nil || m.ImageID != r.oldRef || m.State != "running" {
			return "", fmt.Errorf("%s should run 1.0.0 before the rollout: %+v err %v", i.id, m, err)
		}
		ids[i.id] = m.ID
	}
	ro, err := natsx.Request[creatorv1.StartRollout, creatorv1.Rollout](ctx, r.nc, creatorv1.SubjAdminRolloutStart, creatorv1.StartRollout{
		Caller: r.caller, Key: fmt.Sprintf("b-%s-%s-%d", r.runID, ver, time.Now().UnixNano()), Product: p.slug,
		FromVersion: "1.0.0", ToVersion: ver, BatchSize: 1, By: by})
	if err != nil {
		return "", fmt.Errorf("start: %w", err)
	}
	det, err := r.waitRollout(ctx, ro.ID, 5*time.Minute, "pause on failure", func(d creatorv1.RolloutDetail) bool {
		return d.Rollout.State == creatorv1.RolloutPaused
	})
	if err != nil {
		return "", err
	}
	if det.Rollout.PausedBy != creatorv1.PausedByFailure {
		return "", fmt.Errorf("paused by %q, want failure", det.Rollout.PausedBy)
	}
	var bad, other *creatorv1.RolloutItem
	for k := range det.Items {
		switch det.Items[k].State {
		case creatorv1.ItemRolledBack:
			bad = &det.Items[k]
		case creatorv1.ItemPending:
			other = &det.Items[k]
		}
	}
	if bad == nil || other == nil || len(det.Items) != 2 {
		return "", fmt.Errorf("want one rolled_back and one pending item, got %s", itemsText(det))
	}
	if bad.Reason != wantReason {
		return "", fmt.Errorf("rolled_back reason %q, want %q", bad.Reason, wantReason)
	}
	badInst := inst{id: bad.Instance}
	otherInst := inst{id: other.Instance}
	if bad.Instance == r.p1.id {
		badInst, otherInst = r.p1, r.p2
	} else {
		badInst, otherInst = r.p2, r.p1
	}
	if err := r.waitRunning(ctx, badInst, 2*time.Minute); err != nil {
		return "", err
	}
	m, prev, failed, err := r.mustContainers(badInst)
	if err != nil {
		return "", err
	}
	if m == nil || m.State != "running" || m.ImageID != r.oldRef || m.ID != ids[badInst.id] {
		return "", fmt.Errorf("the old container is not running as before: %+v (was %.12s)", m, ids[badInst.id])
	}
	if len(prev) != 0 || len(failed) != 1 || failed[0].State == "running" {
		return "", fmt.Errorf("want no -prev and one stopped -failed, got prev=%d failed=%+v", len(prev), failed)
	}
	if failed[0].ImageID != idOf(p.ver[ver].ref) {
		return "", fmt.Errorf("-failed runs %.19s, want the broken image", failed[0].ImageID)
	}
	x, _ := r.instance(ctx, badInst)
	if x.Version != "1.0.0" {
		return "", fmt.Errorf("creator says %q for the rolled-back instance", x.Version)
	}
	om, _, _, _ := r.mustContainers(otherInst)
	if om == nil || om.ID != ids[otherInst.id] || om.State != "running" {
		return "", fmt.Errorf("the pending instance's container changed: %+v", om)
	}
	ab, err := natsx.Request[creatorv1.RolloutAction, creatorv1.Rollout](ctx, r.nc, creatorv1.SubjAdminRolloutAbort,
		creatorv1.RolloutAction{Caller: r.caller, Rollout: ro.ID, By: by, Note: "e2e done"})
	if err != nil || ab.State != creatorv1.RolloutAborted {
		return "", fmt.Errorf("abort: state %s err %v", ab.State, err)
	}
	return fmt.Sprintf("%s: rolled_back/%s on %s (same container %.12s running again, -failed %s %s exit %d), %s paused by failure with %q, other item stayed pending, aborted",
		ver, bad.Reason, badInst.id[len(badInst.id)-6:], m.ID, failed[0].Name[len(failed[0].Name)-12:], failed[0].State, failed[0].ExitCode, "rollout", det.Rollout.PauseNote), nil
}

// ── c ──────────────────────────────────────────────────────────────────────

func (r *runner) scenarioC(ctx context.Context) (string, error) {
	i := r.c
	next := idOf(r.single.ver["1.1.0"].ref)
	ro, err := r.upgrade(ctx, i, "1.1.0", false)
	if err != nil {
		return "", err
	}
	// Wait for the health window: new container running, old one parked as -prev.
	end := time.Now().Add(2 * time.Minute)
	for {
		m, prev, _, err := r.mustContainers(i)
		if err == nil && m != nil && m.ImageID == next && m.State == "running" && len(prev) == 1 {
			break
		}
		if time.Now().After(end) {
			return "", fmt.Errorf("never saw the new container running next to -prev")
		}
		time.Sleep(200 * time.Millisecond)
	}
	if out, err := docker("kill", "devstack-agentd"); err != nil {
		return "", fmt.Errorf("kill agentd: %s", out)
	}
	killedAt := time.Now()
	say("agentd killed while the new container ran next to -prev (inside the health window)")
	// docker restarts it (unless-stopped); make sure it is not left down.
	up := false
	for t := time.Now().Add(60 * time.Second); time.Now().Before(t); time.Sleep(time.Second) {
		out, _ := docker("inspect", "-f", "{{.State.Running}}", "devstack-agentd")
		if out == "true" {
			up = true
			break
		}
		if time.Since(killedAt) > 8*time.Second {
			docker("start", "devstack-agentd")
		}
	}
	if !up {
		return "", fmt.Errorf("agentd did not come back")
	}
	say("agentd running again %s after the kill", time.Since(killedAt).Round(time.Second))
	det, err := r.waitRollout(ctx, ro.ID, 5*time.Minute, "item final", finished)
	if err != nil {
		return "", err
	}
	it, _ := r.item(det, i.id)
	if it.State != creatorv1.ItemDone && it.State != creatorv1.ItemRolledBack {
		return "", fmt.Errorf("item ended %s/%s, want done or rolled_back per the journal", it.State, it.Reason)
	}
	if err := r.waitRunning(ctx, i, 2*time.Minute); err != nil {
		return "", err
	}
	want := next
	if it.State == creatorv1.ItemRolledBack {
		want = r.oldRef
	}
	m, err := r.expectRunning(i, want, "after the crash")
	if err != nil {
		return "", err
	}
	x, _ := r.instance(ctx, i)
	wantV := "1.1.0"
	if it.State == creatorv1.ItemRolledBack {
		wantV = "1.0.0"
	}
	if x.Version != wantV {
		return "", fmt.Errorf("creator says %q, the item is %s", x.Version, it.State)
	}
	return fmt.Sprintf("item %s%s; one container %.12s running on the matching image, version %s, no -prev; the 250ms watcher saw no second running container", it.State, orEmpty("/", it.Reason), m.ID, x.Version), nil
}

func orEmpty(p, s string) string {
	if s == "" {
		return ""
	}
	return p + s
}

// signature is the instance's containers (name, id, state), to see that nothing moved.
func (r *runner) signature(i inst) string {
	cs, err := containers(i.id)
	if err != nil {
		return "error: " + err.Error()
	}
	var b []string
	for _, c := range cs {
		b = append(b, fmt.Sprintf("%s=%.12s/%s", c.Name, c.ID, c.State))
	}
	return strings.Join(b, ",")
}

// ── f ──────────────────────────────────────────────────────────────────────

func (r *runner) scenarioF(ctx context.Context) (string, error) {
	p := r.fleet
	if _, err := r.up.Exec(ctx, `create table e2e_migration_blocker (id int)`); err != nil {
		return "", fmt.Errorf("create blocker: %w", err)
	}
	defer r.up.Exec(context.Background(), `drop table if exists e2e_migration_blocker`) //nolint:errcheck
	before := map[string]string{}
	for _, i := range []inst{r.p1, r.p2} {
		if err := r.normalize(ctx, i); err != nil {
			return "", err
		}
		before[i.id] = r.signature(i)
	}
	ro, err := natsx.Request[creatorv1.StartRollout, creatorv1.Rollout](ctx, r.nc, creatorv1.SubjAdminRolloutStart, creatorv1.StartRollout{
		Caller: r.caller, Key: fmt.Sprintf("f-%s-%d", r.runID, time.Now().UnixNano()), Product: p.slug, FromVersion: "1.0.0", ToVersion: "1.2.0", BatchSize: 1, By: by})
	if err != nil {
		return "", err
	}
	det, err := r.waitRollout(ctx, ro.ID, 4*time.Minute, "pause on migration failure", func(d creatorv1.RolloutDetail) bool { return d.Rollout.State == creatorv1.RolloutPaused })
	if err != nil {
		return "", err
	}
	if det.Rollout.PausedBy != creatorv1.PausedByFailure || !strings.Contains(det.Rollout.PauseNote, creatorv1.ItemReasonMigrationFailed) {
		return "", fmt.Errorf("paused by %q note %q, want failure / migration_failed", det.Rollout.PausedBy, det.Rollout.PauseNote)
	}
	var failedInst, pendingInst string
	for _, it := range det.Items {
		switch it.State {
		case creatorv1.ItemFailed:
			if it.Reason != creatorv1.ItemReasonMigrationFailed {
				return "", fmt.Errorf("failed item reason %q", it.Reason)
			}
			failedInst = it.Instance
		case creatorv1.ItemPending:
			pendingInst = it.Instance
		}
	}
	if failedInst == "" || pendingInst == "" {
		return "", fmt.Errorf("want one failed and one pending item, got %s", itemsText(det))
	}
	st, why, attempt, err := r.migrationState(ctx, p, "1.2.0")
	if err != nil || st != "failed" || why == "" {
		return "", fmt.Errorf("migration state %q reason %q (err %v), want failed with a reason", st, why, err)
	}
	for _, i := range []inst{r.p1, r.p2} {
		if now := r.signature(i); now != before[i.id] {
			return "", fmt.Errorf("the containers of %s changed although the migration failed: %s -> %s", i.id, before[i.id], now)
		}
	}
	if ok, _ := r.hasMigration(ctx, "0016_e2e_blocked"); ok {
		return "", fmt.Errorf("0016 is recorded although it must have rolled back")
	}
	// Fix the cause, ask for the migration again, resume.
	if _, err := r.up.Exec(ctx, `drop table e2e_migration_blocker`); err != nil {
		return "", err
	}
	if err := r.prepare(ctx, p, "1.2.0"); err != nil {
		return "", fmt.Errorf("prepare again: %w", err)
	}
	if err := r.waitMigration(ctx, p, "1.2.0", "succeeded", 3*time.Minute); err != nil {
		return "", err
	}
	_, _, attempt2, _ := r.migrationState(ctx, p, "1.2.0")
	if _, err := natsx.Request[creatorv1.RolloutAction, creatorv1.Rollout](ctx, r.nc, creatorv1.SubjAdminRolloutResume,
		creatorv1.RolloutAction{Caller: r.caller, Rollout: ro.ID, By: by}); err != nil {
		return "", fmt.Errorf("resume: %w", err)
	}
	det, err = r.waitRollout(ctx, ro.ID, 5*time.Minute, "resumed rollout ends", finished)
	if err != nil {
		return "", err
	}
	it, _ := r.item(det, pendingInst)
	if it.State != creatorv1.ItemDone {
		return "", fmt.Errorf("after the fix the pending item is %s/%s, want done; %s", it.State, it.Reason, itemsText(det))
	}
	if det.Rollout.State != creatorv1.RolloutStopped {
		return "", fmt.Errorf("rollout ended %s, want stopped (one item failed)", det.Rollout.State)
	}
	pi := r.p1
	fi := r.p2
	if pendingInst == r.p2.id {
		pi, fi = r.p2, r.p1
	}
	if err := r.waitRunning(ctx, pi, 2*time.Minute); err != nil {
		return "", err
	}
	if _, err := r.expectRunning(pi, idOf(p.ver["1.2.0"].ref), "resumed instance"); err != nil {
		return "", err
	}
	if ok, err := r.hasMigration(ctx, "0016_e2e_blocked"); err != nil || !ok {
		return "", fmt.Errorf("0016 not applied after the fix (ok=%v err=%v)", ok, err)
	}
	// The failed item is final; the instance itself can still be upgraded by hand.
	ro2, err := r.upgrade(ctx, fi, "1.2.0", false)
	if err != nil {
		return "", err
	}
	d2, err := r.waitRollout(ctx, ro2.ID, 4*time.Minute, "single upgrade of the failed one", finished)
	if err != nil {
		return "", err
	}
	if it, _ := r.item(d2, fi.id); it.State != creatorv1.ItemDone {
		return "", fmt.Errorf("manual upgrade of the instance whose item failed: %s/%s", it.State, it.Reason)
	}
	return fmt.Sprintf("item failed/migration_failed, migration failed (%s, attempt %d), no container changed, rollout paused by failure (%q); after dropping the blocker and preparing again (attempt %d) a resume upgraded the pending instance, rollout ended stopped, the failed instance upgraded by hand",
		why, attempt, det.Rollout.PauseNote, attempt2), nil
}

// ── g ──────────────────────────────────────────────────────────────────────

// scenarioG renames a throwaway container through docker-socket-proxy, from a
// container on the docker-api network, exactly as agentd's Docker client would.
func (r *runner) scenarioG(ctx context.Context) (string, error) {
	a, b := "devstack-e2e-rename-a", "devstack-e2e-rename-b"
	docker("rm", "-f", a, b)
	defer docker("rm", "-f", a, b)
	if out, err := docker("run", "-d", "--name", a, "--network", "none", "--memory", "16m", "--entrypoint", "sleep", "postgres:16-alpine", "120"); err != nil {
		return "", fmt.Errorf("create the throwaway container: %s", out)
	}
	proxy := "http://docker-socket-proxy:2375"
	call := func(method, path string) (string, error) {
		// busybox wget: --post-data="" makes a POST; the status is on the first line of -S output.
		args := []string{"run", "--rm", "--network", "devstack_docker-api", "--memory", "16m", "--entrypoint", "wget", "postgres:16-alpine", "-S", "-q", "-O", "/dev/null", "-T", "5"}
		if method == "POST" {
			args = append(args, "--post-data=")
		}
		out, err := docker(append(args, proxy+path)...)
		return out, err
	}
	out, err := call("POST", "/containers/"+a+"/rename?name="+b)
	if err != nil || !strings.Contains(out, " 204 ") {
		return "", fmt.Errorf("POST rename through the proxy: err %v: %s", err, out)
	}
	if n, err := docker("inspect", "-f", "{{.Name}}", b); err != nil || n != "/"+b {
		return "", fmt.Errorf("after the rename %s is %q (err %v)", b, n, err)
	}
	// The proxy still refuses what agentd never needs: running exec and reading the engine's info.
	outExec, _ := call("POST", "/exec/e2e/start")
	outInfo, _ := call("GET", "/info")
	if !strings.Contains(outExec, "403") || !strings.Contains(outInfo, "403") {
		return "", fmt.Errorf("exec start / info through the proxy should be refused (403): %q / %q", outExec, outInfo)
	}
	return "POST /containers/{id}/rename through docker-socket-proxy answered 204 and renamed the container; POST /exec/{id}/start and GET /info are refused with 403 (agentd's upgrade itself renamed instance containers to -prev in scenarios a, b and c)", nil
}
