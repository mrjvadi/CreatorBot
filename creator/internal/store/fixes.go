package store

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"

	"github.com/mrjvadi/creator/internal/versionpolicy"
)

// Automatic bug-fix rollouts (UPGRADE-CHOICE.md R10-R16). A fix version has at
// most one rollout, named by its key; the planner creates it when there is a
// first bot to update and adds later ones to it. The product row lock, which
// StartFleetRollout takes too, makes two creatords and a release happening at
// the same moment agree.

// FixPlan is what the planner is told.
type FixPlan struct {
	// MaxSilence: a server quieter than this gets no bot queued.
	MaxSilence time.Duration
	// Batch is the rollout's batch size.
	Batch int
	// Operators are the users whose bots go first.
	Operators []string
}

// fixKeyPrefix starts the key of every automatic rollout.
const fixKeyPrefix = "fix:"

// fixRelease is a released fix.
type fixRelease struct {
	ID, Label, Artifact string
}

// PlanFixes brings every product's automatic rollouts up to date and returns
// how many bots it queued.
func (s *Store) PlanFixes(ctx context.Context, plan FixPlan, now time.Time) (int, error) {
	rows, err := s.pool.Query(ctx, `
		select p.id from products p
		 where p.auto_fixes and exists (select 1 from product_versions v
		        where v.product_id = p.id and v.released and v.fix and not v.security)
		 order by p.id`)
	if err != nil {
		return 0, wrap("list products with fixes", err)
	}
	products, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return 0, wrap("list products with fixes", err)
	}
	total := 0
	for _, id := range products {
		var n int
		if err := s.inTx(ctx, func(tx pgx.Tx) error {
			var err error
			n, err = planProductFixes(ctx, tx, id, plan, now)
			return err
		}); err != nil {
			return total, err
		}
		total += n
	}
	return total, nil
}

// latestFixes is the newest released fix of each X.Y line, oldest release
// first: an older fix of a line is never rolled out once a newer one is out.
func latestFixes(ctx context.Context, q db, productID string) ([]fixRelease, error) {
	rows, err := q.Query(ctx, `
		select v.id, v.version, v.artifact_ref
		  from product_versions v
		 where v.product_id = $1 and v.released and v.fix and not v.security
		 order by v.released_at, v.created_at, v.id`, productID)
	if err != nil {
		return nil, wrap("list fixes", err)
	}
	all, err := pgx.CollectRows(rows, pgx.RowToStructByPos[fixRelease])
	if err != nil {
		return nil, wrap("list fixes", err)
	}
	newest := map[string]fixRelease{}
	for _, f := range all {
		line := versionpolicy.Line(f.Label)
		if have, ok := newest[line]; !ok || versionpolicy.NewerFix(f.Label, have.Label) {
			newest[line] = f
		}
	}
	var out []fixRelease
	for _, f := range all {
		if newest[versionpolicy.Line(f.Label)].ID == f.ID {
			out = append(out, f)
		}
	}
	return out, nil
}

// openAuto is the product's open fleet or fix rollout, "" when there is none.
type openAuto struct{ ID, Kind, ToLabel string }

func readOpenAuto(ctx context.Context, q db, productID string) (openAuto, error) {
	var o openAuto
	err := q.QueryRow(ctx, `
		select r.id, r.kind, v.version from rollouts r join product_versions v on v.id = r.to_version_id
		 where r.product_id = $1 and r.kind in ('fleet', 'fix') and r.state in ('running', 'paused')
		 limit 1`, productID).Scan(&o.ID, &o.Kind, &o.ToLabel)
	if errors.Is(err, pgx.ErrNoRows) {
		return openAuto{}, nil
	}
	return o, wrap("read open rollout", err)
}

// supersede ends an open fix rollout that the newer fix of its line replaces,
// provided none of its bots has been started.
func supersede(ctx context.Context, tx pgx.Tx, open openAuto, newer string, now time.Time) (bool, error) {
	if open.Kind != string(creatorv1.RolloutFix) || versionpolicy.Line(open.ToLabel) != versionpolicy.Line(newer) ||
		!versionpolicy.NewerFix(newer, open.ToLabel) {
		return false, nil
	}
	var started bool
	if err := tx.QueryRow(ctx, `select exists (select 1 from rollout_items where rollout_id = $1 and started_at is not null)`,
		open.ID).Scan(&started); err != nil {
		return false, wrap("check started items", err)
	}
	if started {
		return false, nil
	}
	if _, err := tx.Exec(ctx, `
		update rollout_items set state = 'skipped', reason = $2, finished_at = $3, updated_at = $3
		 where rollout_id = $1 and state = 'pending'`, open.ID, creatorv1.ItemReasonSuperseded, now); err != nil {
		return false, wrap("skip replaced items", err)
	}
	_, err := tx.Exec(ctx, `
		update rollouts set state = 'aborted', paused_by = null, pause_note = $2, finished_at = $3, updated_at = $3
		 where id = $1`, open.ID, "replaced by "+newer, now)
	return err == nil, wrap("end replaced rollout", err)
}

func planProductFixes(ctx context.Context, tx pgx.Tx, productID string, plan FixPlan, now time.Time) (int, error) {
	var on bool
	if err := tx.QueryRow(ctx, `select auto_fixes from products where id = $1 for update`, productID).Scan(&on); err != nil {
		return 0, wrap("lock product", err)
	}
	if !on {
		return 0, nil
	}
	fixes, err := latestFixes(ctx, tx, productID)
	if err != nil {
		return 0, err
	}
	total := 0
	for _, f := range fixes {
		n, err := planFix(ctx, tx, productID, f, plan, now)
		if err != nil {
			return 0, err
		}
		total += n
	}
	return total, nil
}

// fixAllowed is false for a fix no one may install any more.
func fixAllowed(ctx context.Context, q db, id string) (bool, error) {
	below, err := belowSecurityFloor(ctx, q, id)
	if err != nil || below {
		return false, err
	}
	blocked, err := floorBlocks(ctx, q, id)
	return !blocked, err
}

func planFix(ctx context.Context, tx pgx.Tx, productID string, f fixRelease, plan FixPlan, now time.Time) (int, error) {
	if ok, err := fixAllowed(ctx, tx, f.ID); err != nil || !ok {
		return 0, err
	}
	key := fixKeyPrefix + f.ID
	ro, exists, err := rolloutByKey(ctx, tx, key)
	if err != nil {
		return 0, err
	}
	// Aborted is the operator's "stop this fix"; paused waits for them.
	if exists && (ro.State == creatorv1.RolloutAborted || ro.State == creatorv1.RolloutPaused) {
		return 0, nil
	}
	since := now.Add(-plan.MaxSilence)
	bots, err := fixBots(ctx, tx, productID, f, &since)
	if err != nil || len(bots) == 0 {
		return 0, err
	}
	id := RolloutID(key)
	if !exists || ro.State != creatorv1.RolloutRunning {
		open, err := readOpenAuto(ctx, tx, productID)
		if err != nil {
			return 0, err
		}
		if open.ID != "" {
			if replaced, err := supersede(ctx, tx, open, f.Label, now); err != nil || !replaced {
				return 0, err // one open rollout per product: this fix waits
			}
		}
	}
	// A rollout that already has every one of these bots is not reopened.
	queue, revive, err := splitQueued(ctx, tx, id, bots)
	if err != nil || len(queue)+len(revive) == 0 {
		return 0, err
	}
	if err := openFixRollout(ctx, tx, id, key, productID, f.ID, plan.Batch, exists, now); err != nil {
		return 0, err
	}
	return addFixItems(ctx, tx, id, f.ID, queue, revive, plan.Operators, now)
}

func openFixRollout(ctx context.Context, tx pgx.Tx, id, key, productID, versionID string, batch int, exists bool, now time.Time) error {
	if exists {
		// One a security rollout ended returns as it was: paused stays paused.
		_, err := tx.Exec(ctx, `
			update rollouts
			   set state = case when held in ('operator', 'failure') then 'paused' else 'running' end,
			       paused_by = nullif(held, 'running'), held = null,
			       finished_at = null, pause_note = null, updated_at = $2
			 where id = $1 and state <> 'running'`, id, now)
		return wrap("reopen fix rollout", err)
	}
	_, err := tx.Exec(ctx, `
		insert into rollouts (id, key, kind, product_id, to_version_id, batch_size, include_grace, created_by, created_at, updated_at)
		values ($1, $2, 'fix', $3, $4, $5, true, 'system:fix', $6, $6)`,
		id, key, productID, versionID, batch, now)
	return wrap("insert fix rollout", err)
}

// endFixForSecurity ends the open fix rollout in favour of the security
// rollout being started: what has not started is skipped, a bot already
// upgrading is left to finish, and the catch-up reopens it later for the bots
// it still covers.
func endFixForSecurity(ctx context.Context, tx pgx.Tx, open openAuto, key, security, by string, now time.Time) error {
	if _, err := tx.Exec(ctx, `
		update rollouts
		   set held = coalesce(paused_by, 'running'), state = 'stopped', paused_by = null,
		       pause_note = $2, finished_at = $3, updated_at = $3
		 where id = $1`, open.ID, "replaced by security release "+security, now); err != nil {
		return wrap("end fix rollout", err)
	}
	skipped, err := tx.Exec(ctx, `
		update rollout_items set state = 'skipped', reason = $2, finished_at = $3, updated_at = $3
		 where rollout_id = $1 and state = 'pending'`, open.ID, creatorv1.ItemReasonSuperseded, now)
	if err != nil {
		return wrap("skip superseded items", err)
	}
	slog.InfoContext(ctx, "fix rollout ended for a security rollout",
		"rollout", open.ID, "fix", open.ToLabel, "security", security, "skipped", skipped.RowsAffected(), "by", by)
	_, err = tx.Exec(ctx, `
		insert into version_admin_log (key, actor, action, subject, detail) values ($1, $2, 'fix_superseded', $3, $4)
		on conflict (key) do nothing`, "supersede:"+key, by, open.ID, "security release "+security)
	return wrap("log superseded fix", err)
}
