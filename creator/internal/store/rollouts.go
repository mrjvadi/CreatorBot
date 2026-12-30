package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	agentv1 "github.com/mrjvadi/platform-contracts/agent/v1"
	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
)

// Version upgrades: rollouts, their items, the migration jobs that precede
// them. The design is agentmanager/UPGRADE.md §5; the schema is migration 0017.
//
// The rule that runs through this file is the saga's: an item is CLAIMED in
// the database (state 'upgrading', the agent key written) in one transaction,
// and only afterwards is the agent told. A creatord that dies between the two
// leaves an 'upgrading' item with a key, and the runner's next pass sends the
// same key again, which the agent answers with Duplicate.

// ErrNotPrepared reports a release (or a plan pointing at one) refused because
// the version's schema migration has not succeeded on every server that hosts
// the product (migration 0017's gate).
var ErrNotPrepared = errors.New("store: the version's schema migration has not run on every server that hosts the product")

// Refusal is a request refused for a reason a caller can act on. Code is an
// errors/v1 code word and Reason one of creator/v1's stable reasons.
type Refusal struct{ Code, Reason, Msg string }

func (r Refusal) Error() string {
	if r.Reason != "" {
		return r.Code + " (" + r.Reason + "): " + r.Msg
	}
	return r.Code + ": " + r.Msg
}

const (
	codeFailedPrecondition = "failed_precondition"
	codeInvalidArgument    = "invalid_argument"
	codeNotFound           = "not_found"
)

func refuse(code, reason, format string, args ...any) error {
	return Refusal{Code: code, Reason: reason, Msg: fmt.Sprintf(format, args...)}
}

// db is what both a pool and a transaction offer.
type db interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// RolloutID is the id a rollout with this key has: derived, so a repeated
// request names the rollout the first one made.
func RolloutID(key string) string {
	sum := sha256.Sum256([]byte(key))
	return "ro_" + hex.EncodeToString(sum[:8])
}

func itemID(rollout string, n int) string { return fmt.Sprintf("%s:%06d", rollout, n) }

// AgentKey is the key of the agent command for an item. It is the item's own
// id, so a log line on a server and a row here share one string, and a
// re-send is the same key.
func AgentKey(item string) string { return "up:" + item }

// MigrationKey is the key of the migrate job for (version, server, attempt).
func MigrationKey(version, server string, attempt int) string {
	return fmt.Sprintf("mig:%s:%s:%d", version, server, attempt)
}

type versionRow struct {
	ID, Product, Name, Artifact string
	MemoryMB                    int64
	Released, Security          bool
	CreatedAt                   time.Time
}

func lookupVersion(ctx context.Context, q db, productID, name string) (versionRow, error) {
	var v versionRow
	err := q.QueryRow(ctx, `
		select id, product_id, version, artifact_ref, memory_mb, released, security, created_at
		  from product_versions where product_id = $1 and version = $2`, productID, name).
		Scan(&v.ID, &v.Product, &v.Name, &v.Artifact, &v.MemoryMB, &v.Released, &v.Security, &v.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		// A release name that exists under another product is the operator
		// pasting the wrong one; say so.
		var other bool
		_ = q.QueryRow(ctx, `select exists (select 1 from product_versions where version = $1)`, name).Scan(&other)
		if other {
			return versionRow{}, refuse(codeInvalidArgument, creatorv1.ReasonWrongProduct, "release %q is not a release of this product", name)
		}
		return versionRow{}, refuse(codeNotFound, "", "release %q not found", name)
	}
	return v, wrap("read version", err)
}

func versionByID(ctx context.Context, q db, id string) (versionRow, error) {
	var v versionRow
	err := q.QueryRow(ctx, `
		select id, product_id, version, artifact_ref, memory_mb, released, security, created_at
		  from product_versions where id = $1`, id).
		Scan(&v.ID, &v.Product, &v.Name, &v.Artifact, &v.MemoryMB, &v.Released, &v.Security, &v.CreatedAt)
	return v, wrap("read version", err)
}

// floorBlocks reports whether going to target is closed: a release whose
// migration has run somewhere declared a rollback floor target may not read
// (schema_blocked in 0032).
func floorBlocks(ctx context.Context, q db, target string) (bool, error) {
	var blocked bool
	err := q.QueryRow(ctx, `select schema_blocked($1, null)`, target).Scan(&blocked)
	return blocked, wrap("check rollback floor", err)
}

// belowSecurityFloor reports whether target is older than its product's
// security floor (UPGRADE-CHOICE.md R4): nobody may install it, operator
// included.
func belowSecurityFloor(ctx context.Context, q db, target string) (bool, error) {
	var below bool
	err := q.QueryRow(ctx, `
		select exists (
		    select 1
		      from product_versions t
		      join products p on p.id = t.product_id
		     where t.id = $1 and release_before(t.id, p.security_floor_version_id))`, target).Scan(&below)
	return below, wrap("check security floor", err)
}

// ── rollout views ──────────────────────────────────────────────────────────

const rolloutSelect = `
	select r.id, r.kind, p.slug, p.title, coalesce(vf.version, ''), vt.version, r.batch_size,
	       r.state, coalesce(r.paused_by, ''), coalesce(r.pause_note, ''), r.allow_downgrade, r.include_grace,
	       r.created_by, r.created_at, r.updated_at, r.finished_at,
	       c.total, c.pending, c.upgrading, c.done, c.rolled_back, c.failed, c.skipped
	  from rollouts r
	  join products p on p.id = r.product_id
	  join product_versions vt on vt.id = r.to_version_id
	  left join product_versions vf on vf.id = r.from_version_id
	  cross join lateral (
	      select count(*) as total,
	             count(*) filter (where state = 'pending') as pending,
	             count(*) filter (where state = 'upgrading') as upgrading,
	             count(*) filter (where state = 'done') as done,
	             count(*) filter (where state = 'rolled_back') as rolled_back,
	             count(*) filter (where state = 'failed') as failed,
	             count(*) filter (where state = 'skipped') as skipped
	        from rollout_items where rollout_id = r.id) c`

func scanRollout(row pgx.Row) (creatorv1.Rollout, error) {
	var (
		r        creatorv1.Rollout
		kind     string
		state    string
		pausedBy string
		finished *time.Time
	)
	if err := row.Scan(&r.ID, &kind, &r.Product, &r.ProductTitle, &r.FromVersion, &r.ToVersion, &r.BatchSize,
		&state, &pausedBy, &r.PauseNote, &r.AllowDowngrade, &r.IncludeGrace,
		&r.CreatedBy, &r.CreatedAt, &r.UpdatedAt, &finished,
		&r.Counts.Total, &r.Counts.Pending, &r.Counts.Upgrading, &r.Counts.Done, &r.Counts.RolledBack, &r.Counts.Failed, &r.Counts.Skipped); err != nil {
		return creatorv1.Rollout{}, err
	}
	r.Kind, r.State, r.PausedBy = creatorv1.RolloutKind(kind), creatorv1.RolloutState(state), creatorv1.PauseCause(pausedBy)
	r.FinishedAt = timeOrZero(finished)
	return r, nil
}

func rolloutByID(ctx context.Context, q db, id string) (creatorv1.Rollout, error) {
	r, err := scanRollout(q.QueryRow(ctx, rolloutSelect+` where r.id = $1`, id))
	return r, wrap("read rollout", err)
}

func rolloutByKey(ctx context.Context, q db, key string) (creatorv1.Rollout, bool, error) {
	r, err := scanRollout(q.QueryRow(ctx, rolloutSelect+` where r.key = $1`, key))
	if errors.Is(err, pgx.ErrNoRows) {
		return creatorv1.Rollout{}, false, nil
	}
	return r, err == nil, wrap("read rollout", err)
}

// Rollout reads one rollout.
func (s *Store) Rollout(ctx context.Context, id string) (creatorv1.Rollout, error) {
	return rolloutByID(ctx, s.pool, id)
}

// RolloutDetail reads one rollout with a page of its items.
func (s *Store) RolloutDetail(ctx context.Context, req creatorv1.RolloutRequest) (creatorv1.RolloutDetail, error) {
	r, err := rolloutByID(ctx, s.pool, req.Rollout)
	if err != nil {
		return creatorv1.RolloutDetail{}, err
	}
	limit, offset := req.Limit, req.Offset
	if limit <= 0 {
		limit = 100
	}
	if limit > 500 {
		limit = 500
	}
	if offset < 0 {
		offset = 0
	}
	var total int
	if err := s.pool.QueryRow(ctx, `select count(*) from rollout_items where rollout_id = $1 and ($2 = '' or state = $2)`,
		req.Rollout, string(req.ItemState)).Scan(&total); err != nil {
		return creatorv1.RolloutDetail{}, wrap("count items", err)
	}
	rows, err := s.pool.Query(ctx, `
		select ri.instance_id, i.title, i.username, coalesce(ri.server_id, ''), vf.version, vt.version,
		       ri.state, coalesce(ri.reason, ''), ri.attempt, coalesce(ri.phase, ''), ri.started_at, ri.finished_at
		  from rollout_items ri
		  join instances i on i.id = ri.instance_id
		  join product_versions vf on vf.id = ri.from_version_id
		  join product_versions vt on vt.id = ri.to_version_id
		 where ri.rollout_id = $1 and ($2 = '' or ri.state = $2)
		 order by ri.id limit $3 offset $4`, req.Rollout, string(req.ItemState), limit, offset)
	if err != nil {
		return creatorv1.RolloutDetail{}, wrap("list items", err)
	}
	defer rows.Close()
	out := creatorv1.RolloutDetail{Rollout: r, Items: []creatorv1.RolloutItem{}, ItemsTotal: total}
	for rows.Next() {
		var (
			it                creatorv1.RolloutItem
			state             string
			started, finished *time.Time
		)
		if err := rows.Scan(&it.Instance, &it.Title, &it.Username, &it.Server, &it.FromVersion, &it.ToVersion,
			&state, &it.Reason, &it.Attempt, &it.Phase, &started, &finished); err != nil {
			return creatorv1.RolloutDetail{}, wrap("list items", err)
		}
		it.State = creatorv1.ItemState(state)
		it.StartedAt, it.FinishedAt = timeOrZero(started), timeOrZero(finished)
		out.Items = append(out.Items, it)
	}
	return out, wrap("list items", rows.Err())
}

// Rollouts lists rollouts, newest first.
func (s *Store) Rollouts(ctx context.Context, req creatorv1.RolloutsRequest) (creatorv1.RolloutList, error) {
	limit, offset := req.Limit, req.Offset
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}
	where := ` where ($1 = '' or p.slug = $1) and ($2 = '' or r.state = $2) and ($3 = '' or r.kind = $3)
	   and ($4 = '' or exists (select 1 from rollout_items x where x.rollout_id = r.id and x.instance_id = $4))`
	args := []any{req.Product, string(req.State), string(req.Kind), req.Instance}
	var total int
	if err := s.pool.QueryRow(ctx, `select count(*) from rollouts r join products p on p.id = r.product_id`+where, args...).Scan(&total); err != nil {
		return creatorv1.RolloutList{}, wrap("count rollouts", err)
	}
	rows, err := s.pool.Query(ctx, rolloutSelect+where+` order by r.created_at desc, r.id limit $5 offset $6`, append(args, limit, offset)...)
	if err != nil {
		return creatorv1.RolloutList{}, wrap("list rollouts", err)
	}
	defer rows.Close()
	out := creatorv1.RolloutList{Items: []creatorv1.Rollout{}, Total: total}
	for rows.Next() {
		r, err := scanRollout(rows)
		if err != nil {
			return creatorv1.RolloutList{}, wrap("list rollouts", err)
		}
		out.Items = append(out.Items, r)
	}
	return out, wrap("list rollouts", rows.Err())
}

// ── starting ───────────────────────────────────────────────────────────────

// StartFleetRollout snapshots the matching instances as pending items and
// opens the rollout, in one transaction. A repeat with the same key returns
// the rollout the first one made.
func (s *Store) StartFleetRollout(ctx context.Context, req creatorv1.StartRollout, now time.Time) (creatorv1.Rollout, error) {
	key := "fleet:" + req.Key
	var out creatorv1.Rollout
	err := s.inTx(ctx, func(tx pgx.Tx) error {
		if r, ok, err := rolloutByKey(ctx, tx, key); err != nil || ok {
			out = r
			return err
		}
		var productID string
		if err := tx.QueryRow(ctx, `select id from products where slug = $1 for update`, req.Product).Scan(&productID); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return refuse(codeNotFound, "", "product %q not found", req.Product)
			}
			return wrap("read product", err)
		}
		to, err := lookupVersion(ctx, tx, productID, req.ToVersion)
		if err != nil {
			return err
		}
		if !to.Released {
			return refuse(codeFailedPrecondition, creatorv1.ReasonVersionNotReleased, "release %q is not released", to.Name)
		}
		// R4: the platform moves instances by itself only for a security
		// release, and only UP. Everything else is the customer's choice.
		if !to.Security {
			return refuse(codeFailedPrecondition, creatorv1.ReasonNotSecurity, "release %q is not a security release; customers choose their own version", to.Name)
		}
		if req.AllowDowngrade {
			return refuse(codeInvalidArgument, creatorv1.ReasonDowngradeRefused, "a fleet rollout never moves an instance down")
		}
		var from versionRow
		if req.FromVersion != "" {
			if from, err = lookupVersion(ctx, tx, productID, req.FromVersion); err != nil {
				return err
			}
		}
		if blocked, err := floorBlocks(ctx, tx, to.ID); err != nil {
			return err
		} else if blocked {
			return refuse(codeFailedPrecondition, creatorv1.ReasonRollbackFloor, "a later release already migrated the database past %q", to.Name)
		}
		// A security update is forced: an open automatic fix gives way to it.
		open, err := readOpenAuto(ctx, tx, productID)
		if err != nil {
			return err
		}
		if open.Kind == string(creatorv1.RolloutFleet) {
			return refuse(codeFailedPrecondition, creatorv1.ReasonRolloutActive, "rollout %s of this product is still open", open.ID)
		}
		if open.ID != "" {
			if err := endFixForSecurity(ctx, tx, open, key, to.Name, req.By, now); err != nil {
				return err
			}
		}
		batch := req.BatchSize
		if batch == 0 {
			batch = 1
		}
		id := RolloutID(key)
		if _, err := tx.Exec(ctx, `
			insert into rollouts (id, key, kind, product_id, from_version_id, to_version_id, batch_size,
			                      include_grace, allow_downgrade, created_by, created_at, updated_at)
			values ($1, $2, 'fleet', $3, $4, $5, $6, $7, $8, $9, $10, $10)`,
			id, key, productID, nullable(from.ID), to.ID, batch, req.IncludeGrace, false, req.By, now); err != nil {
			return wrap("insert rollout", err)
		}
		tag, err := tx.Exec(ctx, `
			insert into rollout_items (id, rollout_id, instance_id, server_id, from_version_id, to_version_id, updated_at)
			select $1 || ':' || lpad((row_number() over (order by (i.observed = 'running') desc, release_key(vf.id), i.id))::text, 6, '0'),
			       $1, i.id, i.server_id, i.version_id, $2, $5
			  from instances i
			  join product_versions vf on vf.id = i.version_id
			  join product_versions vt on vt.id = $2
			 where i.product_id = $3 and i.desired = 'running' and i.version_id <> $2
			   and ($4::text is null or i.version_id = $4)
			   and release_before(vf.id, vt.id)`,
			id, to.ID, productID, nullable(from.ID), now)
		if err != nil {
			return wrap("snapshot instances", err)
		}
		if tag.RowsAffected() == 0 {
			var newer bool
			if err := tx.QueryRow(ctx, `
				select exists (
				    select 1 from instances i
				      join product_versions vf on vf.id = i.version_id
				      join product_versions vt on vt.id = $2
				     where i.product_id = $1 and i.desired = 'running' and ($3::text is null or i.version_id = $3)
				       and release_before(vt.id, vf.id))`, productID, to.ID, nullable(from.ID)).Scan(&newer); err != nil {
				return wrap("check downgrade", err)
			}
			if newer {
				return refuse(codeFailedPrecondition, creatorv1.ReasonDowngradeRefused, "every matching instance already runs a newer release than %q", to.Name)
			}
			return refuse(codeFailedPrecondition, creatorv1.ReasonNothingToUpgrade, "no instance needs release %q", to.Name)
		}
		out, err = rolloutByID(ctx, tx, id)
		return err
	})
	return s.afterStart(ctx, key, out, err)
}

// afterStart settles a lost race on the key: the other caller's rollout is the
// answer.
func (s *Store) afterStart(ctx context.Context, key string, out creatorv1.Rollout, err error) (creatorv1.Rollout, error) {
	if err == nil {
		return out, nil
	}
	if errors.Is(err, ErrConflict) {
		if strings.Contains(err.Error(), "rollouts_key_key") {
			if r, ok, e := rolloutByKey(ctx, s.pool, key); e == nil && ok {
				return r, nil
			}
		}
		if strings.Contains(err.Error(), "rollouts_one_open_fleet_per_product") || strings.Contains(err.Error(), "rollouts_one_open_auto_per_product") {
			return creatorv1.Rollout{}, refuse(codeFailedPrecondition, creatorv1.ReasonRolloutActive, "this product already has an open rollout")
		}
	}
	return creatorv1.Rollout{}, err
}

// StartInstanceRollout makes a single-instance rollout: an upgrade to a named
// release, or (rollback) a return to the release it ran before its last
// upgrade. Both are a rollout with one item.
func (s *Store) StartInstanceRollout(ctx context.Context, rollback bool, key, instanceID, toVersion string, allowDowngrade bool, by string, now time.Time) (creatorv1.Rollout, error) {
	kind := creatorv1.RolloutSingle
	if rollback {
		kind = creatorv1.RolloutRollback
	}
	fullKey := string(kind) + ":" + key
	var out creatorv1.Rollout
	err := s.inTx(ctx, func(tx pgx.Tx) error {
		if r, ok, err := rolloutByKey(ctx, tx, fullKey); err != nil || ok {
			out = r
			return err
		}
		var (
			productID, cur, desired string
			prev                    *string
		)
		// The instance row is locked so that an operator and the owner cannot
		// both decide a change is free to start.
		err := tx.QueryRow(ctx, `select product_id, version_id, desired::text, prev_version_id from instances where id = $1 for update`, instanceID).
			Scan(&productID, &cur, &desired, &prev)
		if errors.Is(err, pgx.ErrNoRows) {
			return refuse(codeNotFound, "", "instance %q not found", instanceID)
		} else if err != nil {
			return wrap("read instance", err)
		}
		if desired != "running" {
			return refuse(codeFailedPrecondition, creatorv1.ReasonInstanceNotRunning, "instance %q is not meant to be running", instanceID)
		}
		var busy bool
		if err := tx.QueryRow(ctx, `select exists (select 1 from rollout_items where instance_id = $1 and state = 'upgrading')
		    or exists (select 1 from token_swaps where instance_id = $1 and state = 'swapping')`, instanceID).Scan(&busy); err != nil {
			return wrap("check in-flight upgrade", err)
		}
		if busy {
			return refuse(codeFailedPrecondition, creatorv1.ReasonInstanceUpgrading, "an upgrade of %q is in flight", instanceID)
		}
		var to versionRow
		if rollback {
			if prev == nil {
				return refuse(codeFailedPrecondition, creatorv1.ReasonNoPreviousVersion, "instance %q was never upgraded", instanceID)
			}
			if to, err = versionByID(ctx, tx, *prev); err != nil {
				return err
			}
			allowDowngrade = true
		} else {
			if to, err = lookupVersion(ctx, tx, productID, toVersion); err != nil {
				return err
			}
			if !to.Released {
				return refuse(codeFailedPrecondition, creatorv1.ReasonVersionNotReleased, "release %q is not released", to.Name)
			}
		}
		if to.ID == cur {
			return refuse(codeFailedPrecondition, creatorv1.ReasonNothingToUpgrade, "instance %q already runs %q", instanceID, to.Name)
		}
		if !allowDowngrade {
			var older bool
			if err := tx.QueryRow(ctx, `
				select release_before($1, $2)`, to.ID, cur).Scan(&older); err != nil {
				return wrap("compare versions", err)
			}
			if older {
				return refuse(codeFailedPrecondition, creatorv1.ReasonDowngradeRefused, "%q is older than what runs", to.Name)
			}
		}
		if below, err := belowSecurityFloor(ctx, tx, to.ID); err != nil {
			return err
		} else if below {
			return refuse(codeFailedPrecondition, creatorv1.ReasonBelowSecurityFloor, "%q is older than the product's security floor", to.Name)
		}
		if blocked, err := floorBlocks(ctx, tx, to.ID); err != nil {
			return err
		} else if blocked {
			return refuse(codeFailedPrecondition, creatorv1.ReasonRollbackFloor, "a later release already migrated the database past %q", to.Name)
		}
		return insertOneItemRollout(ctx, tx, &out, fullKey, kind, productID, cur, to.ID, allowDowngrade, by, instanceID, now)
	})
	return s.afterStart(ctx, fullKey, out, err)
}

// insertOneItemRollout writes a rollout of one instance and its pending item.
func insertOneItemRollout(ctx context.Context, tx pgx.Tx, out *creatorv1.Rollout, key string, kind creatorv1.RolloutKind,
	productID, from, to string, allowDowngrade bool, by, instanceID string, now time.Time) error {
	id := RolloutID(key)
	if _, err := tx.Exec(ctx, `
		insert into rollouts (id, key, kind, product_id, from_version_id, to_version_id, batch_size,
		                      include_grace, allow_downgrade, created_by, created_at, updated_at)
		values ($1, $2, $3, $4, $5, $6, 1, true, $7, $8, $9, $9)`,
		id, key, string(kind), productID, from, to, allowDowngrade, by, now); err != nil {
		return wrap("insert rollout", err)
	}
	if _, err := tx.Exec(ctx, `
		insert into rollout_items (id, rollout_id, instance_id, server_id, from_version_id, to_version_id, updated_at)
		select $1, $2, i.id, i.server_id, $3, $4, $6 from instances i where i.id = $5`,
		itemID(id, 1), id, from, to, instanceID, now); err != nil {
		return wrap("insert item", err)
	}
	r, err := rolloutByID(ctx, tx, id)
	*out = r
	return err
}

// ── operator actions on a rollout ──────────────────────────────────────────

// RolloutAction is pause, resume or abort.
type RolloutAction string

const (
	ActionPause  RolloutAction = "pause"
	ActionResume RolloutAction = "resume"
	ActionAbort  RolloutAction = "abort"
)

// ActOnRollout pauses, resumes or aborts a rollout. Each is idempotent by
// state: pausing a paused rollout answers it unchanged.
//
// Abort is final at once (the rollout is aborted, with the time of the abort);
// items already upgrading are not cut short, the runner resolves them as it
// does any other (the ADR kept the state open until they ended, but a finished
// state without a finish time is what the schema forbids).
func (s *Store) ActOnRollout(ctx context.Context, id string, act RolloutAction, by, note string, now time.Time) (creatorv1.Rollout, error) {
	var out creatorv1.Rollout
	err := s.inTx(ctx, func(tx pgx.Tx) error {
		var state string
		err := tx.QueryRow(ctx, `select state from rollouts where id = $1 for update`, id).Scan(&state)
		if errors.Is(err, pgx.ErrNoRows) {
			return refuse(codeNotFound, "", "rollout %q not found", id)
		} else if err != nil {
			return wrap("read rollout", err)
		}
		finished := state == "completed" || state == "aborted" || state == "stopped"
		switch act {
		case ActionPause:
			if finished {
				return refuse(codeFailedPrecondition, creatorv1.ReasonRolloutFinished, "rollout %q has ended", id)
			}
			if state == "running" {
				_, err = tx.Exec(ctx, `update rollouts set state = 'paused', paused_by = 'operator', pause_note = $2, updated_at = $3 where id = $1`,
					id, nullable(strings.TrimSpace(by+" "+note)), now)
			}
		case ActionResume:
			if finished {
				return refuse(codeFailedPrecondition, creatorv1.ReasonRolloutFinished, "rollout %q has ended", id)
			}
			if state != "paused" {
				return refuse(codeFailedPrecondition, creatorv1.ReasonRolloutNotPaused, "rollout %q is not paused", id)
			}
			_, err = tx.Exec(ctx, `update rollouts set state = 'running', paused_by = null, pause_note = null, updated_at = $2 where id = $1`, id, now)
		case ActionAbort:
			if state == "aborted" {
				break
			}
			if finished {
				return refuse(codeFailedPrecondition, creatorv1.ReasonRolloutFinished, "rollout %q has ended", id)
			}
			if _, err = tx.Exec(ctx, `
				update rollout_items set state = 'skipped', reason = 'aborted', finished_at = $2, updated_at = $2
				 where rollout_id = $1 and state = 'pending'`, id, now); err != nil {
				return wrap("skip pending items", err)
			}
			_, err = tx.Exec(ctx, `
				update rollouts set state = 'aborted', paused_by = null, pause_note = nullif($2, ''), finished_at = $3, updated_at = $3
				 where id = $1`, id, strings.TrimSpace(by+" "+note), now)
		default:
			return fmt.Errorf("store: unknown rollout action %q", act)
		}
		if err != nil {
			return wrap("update rollout", err)
		}
		out, err = rolloutByID(ctx, tx, id)
		return err
	})
	return out, err
}

// ── the runner's side ──────────────────────────────────────────────────────

// RunningRollouts lists the rollouts that may start items.
func (s *Store) RunningRollouts(ctx context.Context) ([]string, error) {
	rows, err := s.pool.Query(ctx, `select id from rollouts where state = 'running' order by created_at, id`)
	if err != nil {
		return nil, wrap("list running rollouts", err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, wrap("list running rollouts", err)
		}
		out = append(out, id)
	}
	return out, wrap("list running rollouts", rows.Err())
}

// UpgradingItem is an item whose command has been claimed, with the instance's
// last upgrade report from its heartbeat.
type UpgradingItem struct {
	ID, Rollout string
	Kind        creatorv1.RolloutKind
	Instance    string
	Server      string
	Desired     string
	AgentKey    string
	Attempt     int
	StartedAt   time.Time
	LastSentAt  time.Time

	ToVersion  string
	ToArtifact string
	ToMemoryMB int64

	// What the agent last reported for this instance.
	ReportKey, ReportPhase, ReportOutcome, ReportReason string
}

// UpgradingItems lists items in flight, oldest first.
func (s *Store) UpgradingItems(ctx context.Context, limit int) ([]UpgradingItem, error) {
	if limit <= 0 {
		limit = 500
	}
	rows, err := s.pool.Query(ctx, `
		select ri.id, ri.rollout_id, r.kind, ri.instance_id, coalesce(i.server_id, ri.server_id, ''), i.desired::text,
		       ri.agent_key, ri.attempt, ri.started_at, coalesce(ri.last_sent_at, ri.started_at),
		       tv.version, tv.artifact_ref, tv.memory_mb,
		       coalesce(i.upgrade_key, ''), coalesce(i.upgrade_phase, ''), coalesce(i.upgrade_outcome, ''), coalesce(i.upgrade_reason, '')
		  from rollout_items ri
		  join rollouts r on r.id = ri.rollout_id
		  join instances i on i.id = ri.instance_id
		  join product_versions tv on tv.id = ri.to_version_id
		 where ri.state = 'upgrading'
		 order by ri.started_at, ri.id limit $1`, limit)
	if err != nil {
		return nil, wrap("list upgrading items", err)
	}
	defer rows.Close()
	var out []UpgradingItem
	for rows.Next() {
		var it UpgradingItem
		var kind string
		if err := rows.Scan(&it.ID, &it.Rollout, &kind, &it.Instance, &it.Server, &it.Desired,
			&it.AgentKey, &it.Attempt, &it.StartedAt, &it.LastSentAt,
			&it.ToVersion, &it.ToArtifact, &it.ToMemoryMB,
			&it.ReportKey, &it.ReportPhase, &it.ReportOutcome, &it.ReportReason); err != nil {
			return nil, wrap("list upgrading items", err)
		}
		it.Kind = creatorv1.RolloutKind(kind)
		out = append(out, it)
	}
	return out, wrap("list upgrading items", rows.Err())
}

// ItemResend records that the command of an upgrading item is being sent
// again. The key does not change; attempt counts the sends.
func (s *Store) ItemResend(ctx context.Context, item string, now time.Time) error {
	_, err := s.pool.Exec(ctx, `
		update rollout_items set attempt = attempt + 1, last_sent_at = $2, updated_at = $2
		 where id = $1 and state = 'upgrading'`, item, now)
	return wrap("record resend", err)
}

// SetItemPhase copies the agent's live phase onto the item, for the console.
func (s *Store) SetItemPhase(ctx context.Context, item, phase string, now time.Time) error {
	_, err := s.pool.Exec(ctx, `
		update rollout_items set phase = $2, updated_at = $3
		 where id = $1 and state = 'upgrading' and phase is distinct from $2`, item, nullable(phase), now)
	return wrap("set item phase", err)
}

// ItemResult is how an upgrading item ended.
type ItemResult struct {
	State  creatorv1.ItemState // done, rolled_back, failed or skipped
	Reason string
	// PauseNote is what a failure puts on its fleet rollout.
	PauseNote string
}

// FinishItem ends an upgrading item, in one transaction with what the ending
// implies: on done the instance's running release moves; on rolled_back or
// failed a fleet rollout is paused (the failure policy). It reports whether
// this call ended the item (false: someone else already had).
func (s *Store) FinishItem(ctx context.Context, item string, res ItemResult, now time.Time) (bool, error) {
	var ended bool
	err := s.inTx(ctx, func(tx pgx.Tx) error {
		var rolloutID, instanceID, to string
		err := tx.QueryRow(ctx, `
			update rollout_items
			   set state = $2, reason = nullif($3, ''), phase = null, finished_at = $4, updated_at = $4
			 where id = $1 and state = 'upgrading'
			returning rollout_id, instance_id, to_version_id`, item, string(res.State), res.Reason, now).Scan(&rolloutID, &instanceID, &to)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return wrap("finish item", err)
		}
		ended = true
		switch res.State {
		case creatorv1.ItemDone:
			// version_id is what RUNS: this is the only place it moves. prev
			// is what a manual rollback returns to.
			if _, err := tx.Exec(ctx, `
				update instances
				   set prev_version_id = case when version_id = $2 then prev_version_id else version_id end,
				       version_id = $2, upgraded_at = $3
				 where id = $1`, instanceID, to, now); err != nil {
				return wrap("move running version", err)
			}
		case creatorv1.ItemRolledBack, creatorv1.ItemFailed:
			note := res.PauseNote
			if note == "" {
				note = instanceID + ": " + res.Reason
			}
			if _, err := tx.Exec(ctx, `
				update rollouts set state = 'paused', paused_by = 'failure', pause_note = $2, updated_at = $3
				 where id = $1 and kind in ('fleet', 'fix') and state = 'running'`, rolloutID, note, now); err != nil {
				return wrap("pause on failure", err)
			}
			// The last bot of a fix a security rollout ended: it comes back paused.
			if _, err := tx.Exec(ctx, `update rollouts set held = 'failure' where id = $1 and held is not null`, rolloutID); err != nil {
				return wrap("hold ended fix", err)
			}
		}
		return nil
	})
	return ended, err
}

// FinishRollouts ends rollouts that have nothing pending or upgrading: completed
// when no item failed or rolled back, stopped otherwise. It returns how many.
func (s *Store) FinishRollouts(ctx context.Context, now time.Time) (int, error) {
	tag, err := s.pool.Exec(ctx, `
		update rollouts r
		   set state = case when exists (select 1 from rollout_items x where x.rollout_id = r.id and x.state in ('failed', 'rolled_back'))
		                    then 'stopped' else 'completed' end,
		       paused_by = null, finished_at = $1, updated_at = $1
		 where r.state in ('running', 'paused')
		   -- a paused fix waits for the operator: finishing it would let the
		   -- catch-up install it on further bots behind a failure
		   and not (r.kind = 'fix' and r.state = 'paused')
		   and not exists (select 1 from rollout_items x where x.rollout_id = r.id and x.state in ('pending', 'upgrading'))`, now)
	return int(tag.RowsAffected()), wrap("finish rollouts", err)
}

// ── eligibility, decided by the caller, applied here ───────────────────────

// Action is what to do with a pending item whose turn has come.
type Action int

const (
	ActHold  Action = iota // leave it as it is
	ActClaim               // start it
	ActSkip                // it is no longer a candidate: final, with Reason
	ActWait                // not yet: stays pending, Reason says why
	ActFail                // cannot be done: failed, and the rollout pauses
)

// Decision is the verdict on one candidate.
type Decision struct {
	Action Action
	Reason string
}

// Candidate is a pending item with everything its eligibility depends on,
// read in the same transaction that will act on the verdict.
type Candidate struct {
	Item     string
	Kind     creatorv1.RolloutKind
	Instance string

	IncludeGrace   bool
	AllowDowngrade bool
	// FromFilter is the release the rollout is limited to ("" for any).
	FromFilter string

	Desired         string // running, stopped, removed
	InstanceVersion string // version id it runs now
	ToVersion       string // version id of the target
	RunsNewer       bool   // the instance runs a newer release than the target
	InGrace         bool   // the subscription has expired and is in its grace period
	Busy            bool   // another item of this instance is upgrading

	// The labels of the release it runs and of the target, and what only a
	// fix rollout asks: whether the operator left automatic fixes on, whether
	// the owner moved away from this very release, and whether a later
	// security release raised the floor above it.
	RunningLabel, TargetLabel string
	AutoFixes                 bool
	MovedAway                 bool
	BelowFloor                bool
	Stage                     int // 0: the operator's own bot

	Server         string
	ServerLastSeen time.Time // zero: never
	ServerImages   []string

	ToArtifact string
	Migrates   bool
	// Migration is the state of the target's migration on the instance's
	// server: "" (none asked), pending, running, succeeded or failed.
	Migration string
}

// Claim is an item moved to 'upgrading' and not yet sent.
type Claim struct {
	Item, Instance, Server string
	ArtifactRef, Version   string
	MemoryMB               int64
	AgentKey               string
}

// AdvanceRollout starts as many pending items of a running rollout as its
// batch allows, in one transaction, and returns them: the caller sends the
// commands AFTER this returns, never before. decide is the caller's policy.
//
// The rollout row is locked (skipping it if another creatord holds it), so two
// replicas cannot both fill the same batch.
func (s *Store) AdvanceRollout(ctx context.Context, rolloutID string, now time.Time, decide func(Candidate) Decision) ([]Claim, error) {
	var claims []Claim
	err := s.inTx(ctx, func(tx pgx.Tx) error {
		var (
			kind, state, from string
			batch             int
			grace, downgrade  bool
		)
		err := tx.QueryRow(ctx, `
			select kind, state, batch_size, include_grace, allow_downgrade, coalesce(from_version_id, '')
			  from rollouts where id = $1 for update skip locked`, rolloutID).Scan(&kind, &state, &batch, &grace, &downgrade, &from)
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && state != "running") {
			return nil
		}
		if err != nil {
			return wrap("lock rollout", err)
		}
		var upgrading int
		if err := tx.QueryRow(ctx, `select count(*) from rollout_items where rollout_id = $1 and state = 'upgrading'`, rolloutID).Scan(&upgrading); err != nil {
			return wrap("count upgrading", err)
		}
		slots := batch - upgrading
		stageZeroOnly := false
		if kind == string(creatorv1.RolloutFix) {
			// The operator's own bots first, one at a time; then one bot;
			// then batches.
			var operatorOpen, canaryDone bool
			if err := tx.QueryRow(ctx, `
				select exists (select 1 from rollout_items where rollout_id = $1 and stage = 0 and state in ('pending', 'upgrading')),
				       exists (select 1 from rollout_items where rollout_id = $1 and stage = 1 and state = 'done')`,
				rolloutID).Scan(&operatorOpen, &canaryDone); err != nil {
				return wrap("read fix stage", err)
			}
			stageZeroOnly = operatorOpen
			if operatorOpen || !canaryDone {
				slots = 1 - upgrading
			}
		}

		rows, err := tx.Query(ctx, `
			select ri.id, ri.instance_id, i.desired::text, i.version_id, ri.to_version_id,
			       release_before(vt.id, vi.id),
			       (sub.expires_at <= $2 and $2 < sub.grace_until),
			       (exists (select 1 from rollout_items o where o.instance_id = ri.instance_id and o.state = 'upgrading')
			        -- what the owner asked for goes before an automatic fix
			        or ($3 and exists (select 1 from rollout_items o join rollouts ro on ro.id = o.rollout_id
			                            where o.instance_id = ri.instance_id and o.state = 'pending'
			                              and ro.kind not in ('fleet', 'fix') and ro.state = 'running'))
			        or exists (select 1 from token_swaps ts where ts.instance_id = ri.instance_id and ts.state = 'swapping')),
			       coalesce(i.server_id, ''), srv.last_seen, coalesce(srv.images, '{}'),
			       vt.artifact_ref, pr.migrates, coalesce(vm.state, ''),
			       vi.version, vt.version, pr.auto_fixes, `+movedAwaySQL("ri.instance_id", "ri.to_version_id")+`,
			       coalesce(release_before(vt.id, pr.security_floor_version_id), false)
			         or ($3 and schema_blocked(vt.id, null)),
			       ri.stage
			  from rollout_items ri
			  join instances i on i.id = ri.instance_id
			  join subscriptions sub on sub.id = i.subscription_id
			  join product_versions vi on vi.id = i.version_id
			  join product_versions vt on vt.id = ri.to_version_id
			  join products pr on pr.id = vt.product_id
			  left join servers srv on srv.id = i.server_id
			  left join version_migrations vm on vm.version_id = ri.to_version_id and vm.server_id = i.server_id
			 where ri.rollout_id = $1 and ri.state = 'pending'
			 order by ri.stage, ri.id limit 500
			   for update of ri skip locked`, rolloutID, now, kind == string(creatorv1.RolloutFix))
		if err != nil {
			return wrap("read candidates", err)
		}
		var cands []Candidate
		for rows.Next() {
			c := Candidate{Kind: creatorv1.RolloutKind(kind), IncludeGrace: grace, AllowDowngrade: downgrade, FromFilter: from}
			var seen *time.Time
			if err := rows.Scan(&c.Item, &c.Instance, &c.Desired, &c.InstanceVersion, &c.ToVersion, &c.RunsNewer, &c.InGrace, &c.Busy,
				&c.Server, &seen, &c.ServerImages, &c.ToArtifact, &c.Migrates, &c.Migration,
				&c.RunningLabel, &c.TargetLabel, &c.AutoFixes, &c.MovedAway, &c.BelowFloor, &c.Stage); err != nil {
				rows.Close()
				return wrap("read candidates", err)
			}
			c.ServerLastSeen = timeOrZero(seen)
			cands = append(cands, c)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return wrap("read candidates", err)
		}

		for _, c := range cands {
			d := decide(c)
			switch d.Action {
			case ActSkip:
				if _, err := tx.Exec(ctx, `
					update rollout_items set state = 'skipped', reason = $2, finished_at = $3, updated_at = $3
					 where id = $1 and state = 'pending'`, c.Item, d.Reason, now); err != nil {
					return wrap("skip item", err)
				}
			case ActWait:
				if _, err := tx.Exec(ctx, `
					update rollout_items set reason = nullif($2, ''), updated_at = $3
					 where id = $1 and state = 'pending' and reason is distinct from nullif($2, '')`, c.Item, d.Reason, now); err != nil {
					return wrap("hold item", err)
				}
				if d.Reason == creatorv1.ItemReasonWaitingMigration && c.Migration == "" && c.Migrates && c.Server != "" {
					if err := ensureMigration(ctx, tx, c.ToVersion, c.Server, now); err != nil {
						return err
					}
				}
			case ActFail:
				if _, err := tx.Exec(ctx, `
					update rollout_items set state = 'failed', reason = $2, finished_at = $3, updated_at = $3
					 where id = $1 and state = 'pending'`, c.Item, d.Reason, now); err != nil {
					return wrap("fail item", err)
				}
				if kind == "fleet" || kind == string(creatorv1.RolloutFix) {
					if _, err := tx.Exec(ctx, `
						update rollouts set state = 'paused', paused_by = 'failure', pause_note = $2, updated_at = $3
						 where id = $1 and state = 'running'`, rolloutID, c.Instance+": "+d.Reason, now); err != nil {
						return wrap("pause on failure", err)
					}
					return nil // a paused rollout starts nothing more
				}
			case ActClaim:
				if slots <= 0 || (stageZeroOnly && c.Stage != 0) {
					continue
				}
				var cl Claim
				err := tx.QueryRow(ctx, `
					update rollout_items ri
					   set state = 'upgrading', agent_key = 'up:' || ri.id, started_at = $2, last_sent_at = $2,
					       attempt = 1, reason = null, updated_at = $2
					  from product_versions tv
					 where ri.id = $1 and ri.state = 'pending' and tv.id = ri.to_version_id
					returning ri.id, ri.instance_id, coalesce(ri.server_id, ''), tv.artifact_ref, tv.version, tv.memory_mb, ri.agent_key`,
					c.Item, now).Scan(&cl.Item, &cl.Instance, &cl.Server, &cl.ArtifactRef, &cl.Version, &cl.MemoryMB, &cl.AgentKey)
				if err != nil {
					return wrap("claim item", err)
				}
				if c.Server != "" {
					cl.Server = c.Server
				}
				claims = append(claims, cl)
				slots--
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return claims, nil
}

// ── agent reports ──────────────────────────────────────────────────────────

// ReportUpgrade records the agent's latest word about an instance's upgrade
// (from a heartbeat). The agent's own clock guards it: an older report than
// the stored one is dropped. It changes nothing but the upgrade_* columns; in
// particular it never touches version_id.
func (s *Store) ReportUpgrade(ctx context.Context, instanceID string, u agentv1.UpgradeStatus) error {
	_, err := s.pool.Exec(ctx, `
		update instances
		   set upgrade_key = $2, upgrade_phase = $3, upgrade_outcome = nullif($4, ''), upgrade_reason = nullif($5, ''),
		       upgrade_reported_at = $6
		 where id = $1
		   and (upgrade_reported_at is null or upgrade_reported_at <= $6)
		   and (upgrade_key is distinct from $2 or upgrade_phase is distinct from $3
		        or upgrade_outcome is distinct from nullif($4, '') or upgrade_reason is distinct from nullif($5, '')
		        or upgrade_reported_at is distinct from $6)`,
		instanceID, u.Key, string(u.Phase), string(u.Outcome), u.Reason, u.At)
	return wrap("report upgrade", err)
}

// ReportJobs applies an agent's job statuses to version_migrations by key.
func (s *Store) ReportJobs(ctx context.Context, server string, jobs []agentv1.JobStatus, now time.Time) error {
	for _, j := range jobs {
		switch j.State {
		case agentv1.JobSucceeded:
			if _, err := s.pool.Exec(ctx, `
				update version_migrations set state = 'succeeded', reason = null, finished_at = $3
				 where key = $1 and server_id = $2 and state in ('pending', 'running')`, j.Key, server, now); err != nil {
				return wrap("report job", err)
			}
		case agentv1.JobFailed:
			reason := j.Reason
			if reason == "" {
				reason = agentv1.JobReasonMigrateFailed
			}
			if _, err := s.pool.Exec(ctx, `
				update version_migrations set state = 'failed', reason = $4, finished_at = $3
				 where key = $1 and server_id = $2 and state in ('pending', 'running')`, j.Key, server, now, reason); err != nil {
				return wrap("report job", err)
			}
		}
	}
	return nil
}

// ── migrations ─────────────────────────────────────────────────────────────

func ensureMigration(ctx context.Context, q db, version, server string, now time.Time) error {
	_, err := q.Exec(ctx, `
		insert into version_migrations (version_id, server_id, key, state, requested_at)
		values ($1, $2, $3, 'pending', $4) on conflict (version_id, server_id) do nothing`,
		version, server, MigrationKey(version, server, 1), now)
	return wrap("ask for migration", err)
}

// MigrationJob is a migrate job to send to a server.
type MigrationJob struct {
	Version, Server, Key string
	Product, VersionName string
	ArtifactRef          string
}

// ClaimMigrations returns the migrate jobs to send now, having marked them in
// the database first: pending rows become running (claimed), and running rows
// not reported on within resend are returned again with the same key. A job
// running longer than deadline is failed with reason timeout.
func (s *Store) ClaimMigrations(ctx context.Context, now time.Time, resend, deadline time.Duration) ([]MigrationJob, error) {
	var jobs []MigrationJob
	err := s.inTx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `
			update version_migrations set state = 'failed', reason = 'timeout', finished_at = $1
			 where state = 'running' and requested_at < $1::timestamptz - $2::interval`, now, secs(deadline)); err != nil {
			return wrap("expire migrations", err)
		}
		rows, err := tx.Query(ctx, `
			update version_migrations m
			   set state = 'running', last_sent_at = $1
			  from product_versions v, products p
			 where v.id = m.version_id and p.id = v.product_id
			   and (m.state = 'pending'
			        or (m.state = 'running' and (m.last_sent_at is null or m.last_sent_at < $1::timestamptz - $2::interval)))
			returning m.version_id, m.server_id, m.key, p.slug, v.version, v.artifact_ref`, now, secs(resend))
		if err != nil {
			return wrap("claim migrations", err)
		}
		defer rows.Close()
		for rows.Next() {
			var j MigrationJob
			if err := rows.Scan(&j.Version, &j.Server, &j.Key, &j.Product, &j.VersionName, &j.ArtifactRef); err != nil {
				return wrap("claim migrations", err)
			}
			jobs = append(jobs, j)
		}
		return wrap("claim migrations", rows.Err())
	})
	return jobs, err
}

// FailMigration ends a migration whose job the agent refused to run.
func (s *Store) FailMigration(ctx context.Context, version, server, reason string, now time.Time) error {
	_, err := s.pool.Exec(ctx, `
		update version_migrations set state = 'failed', reason = $3, finished_at = $4
		 where version_id = $1 and server_id = $2 and state in ('pending', 'running')`, version, server, reason, now)
	return wrap("fail migration", err)
}

func secs(d time.Duration) string { return fmt.Sprintf("%d seconds", int(d.Seconds())) }

// PrepareVersion asks for a release's migration on the servers that host the
// product (or the ones named). A migration that already succeeded, or is on
// its way, is left alone; a failed one is retried under a new key. A product
// whose schema does not change has nothing to prepare and answers readiness
// only.
func (s *Store) PrepareVersion(ctx context.Context, req creatorv1.PrepareVersion, now time.Time) (creatorv1.VersionPrep, error) {
	out := creatorv1.VersionPrep{Product: req.Product, Version: req.Version}
	err := s.inTx(ctx, func(tx pgx.Tx) error {
		var (
			productID string
			migrates  bool
		)
		if err := tx.QueryRow(ctx, `select id, migrates from products where slug = $1`, req.Product).Scan(&productID, &migrates); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return refuse(codeNotFound, "", "product %q not found", req.Product)
			}
			return wrap("read product", err)
		}
		v, err := lookupVersion(ctx, tx, productID, req.Version)
		if err != nil {
			return err
		}
		servers := req.Servers
		if len(servers) == 0 {
			servers, err = hostingServers(ctx, tx, productID)
			if err != nil {
				return err
			}
		}
		for _, srv := range servers {
			var exists bool
			if err := tx.QueryRow(ctx, `select exists (select 1 from servers where id = $1)`, srv).Scan(&exists); err != nil {
				return wrap("check server", err)
			}
			if !exists {
				return refuse(codeNotFound, "", "server %q not found", srv)
			}
			if !migrates {
				continue
			}
			if _, err := tx.Exec(ctx, `
				insert into version_migrations (version_id, server_id, key, state, requested_at)
				values ($1, $2, $3, 'pending', $4)
				on conflict (version_id, server_id) do update
				   set state = 'pending', attempt = version_migrations.attempt + 1,
				       key = 'mig:' || version_migrations.version_id || ':' || version_migrations.server_id || ':' || (version_migrations.attempt + 1),
				       reason = null, finished_at = null, last_sent_at = null, requested_at = $4
				 where version_migrations.state = 'failed'`, v.ID, srv, MigrationKey(v.ID, srv, 1), now); err != nil {
				return wrap("ask for migration", err)
			}
		}
		out.Servers, err = versionServers(ctx, tx, v, servers)
		return err
	})
	return out, err
}

func hostingServers(ctx context.Context, q db, productID string) ([]string, error) {
	rows, err := q.Query(ctx, `
		select distinct server_id from instances
		 where product_id = $1 and desired <> 'removed' and server_id is not null order by 1`, productID)
	if err != nil {
		return nil, wrap("list hosting servers", err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, wrap("list hosting servers", err)
		}
		out = append(out, id)
	}
	return out, wrap("list hosting servers", rows.Err())
}

// versionServers is the per-server readiness of one release, for the given
// servers plus any that hold its image or have a migration row for it.
func versionServers(ctx context.Context, q db, v versionRow, extra []string) ([]creatorv1.VersionServer, error) {
	rows, err := q.Query(ctx, `
		select s.id, $2 = any(s.images), coalesce(m.state, ''), coalesce(m.reason, '')
		  from servers s
		  left join version_migrations m on m.server_id = s.id and m.version_id = $1
		 where s.id = any($3) or $2 = any(s.images) or m.version_id is not null
		    or exists (select 1 from instances i where i.server_id = s.id and i.product_id = $4 and i.desired <> 'removed')
		 order by s.id`, v.ID, v.Artifact, extra, v.Product)
	if err != nil {
		return nil, wrap("version readiness", err)
	}
	defer rows.Close()
	out := []creatorv1.VersionServer{}
	for rows.Next() {
		var vs creatorv1.VersionServer
		if err := rows.Scan(&vs.Server, &vs.HasImage, &vs.Migration, &vs.Reason); err != nil {
			return nil, wrap("version readiness", err)
		}
		out = append(out, vs)
	}
	return out, wrap("version readiness", rows.Err())
}

// ── the versions listing ───────────────────────────────────────────────────

// Versions lists every product (or the one named) with its releases, newest
// first, how many live instances run each, and each server's readiness.
func (s *Store) Versions(ctx context.Context, product string) ([]creatorv1.ProductVersions, error) {
	prows, err := s.pool.Query(ctx, `
		select p.id, p.slug, p.title, p.migrates, p.auto_fixes,
		       coalesce((select r.id from rollouts r where r.product_id = p.id and r.kind in ('fleet', 'fix') and r.state in ('running', 'paused') limit 1), ''),
		       coalesce((select f.version from product_versions f where f.id = p.security_floor_version_id), '')
		  from products p where ($1 = '' or p.slug = $1) order by p.created_at, p.id`, product)
	if err != nil {
		return nil, wrap("list products", err)
	}
	type prod struct {
		id string
		pv creatorv1.ProductVersions
	}
	var prods []prod
	for prows.Next() {
		var p prod
		if err := prows.Scan(&p.id, &p.pv.Product, &p.pv.ProductTitle, &p.pv.Migrates, &p.pv.AutoFixes, &p.pv.ActiveRollout, &p.pv.SecurityFloor); err != nil {
			prows.Close()
			return nil, wrap("list products", err)
		}
		p.pv.Versions = []creatorv1.VersionInfo{}
		prods = append(prods, p)
	}
	prows.Close()
	if err := prows.Err(); err != nil {
		return nil, wrap("list products", err)
	}
	out := make([]creatorv1.ProductVersions, 0, len(prods))
	for _, p := range prods {
		vrows, err := s.pool.Query(ctx, `
			select v.id, v.product_id, v.version, v.artifact_ref, v.memory_mb, v.released, v.created_at,
			       coalesce(f.version, ''), v.security, v.notes, v.released_at,
			       (select count(*) from instances i where i.version_id = v.id and i.desired <> 'removed'),
			       (select count(*) from instances i where i.version_id = v.id and i.desired = 'running' and i.observed = 'running')
			  from product_versions v left join product_versions f on f.id = v.rollback_floor_version_id
			 where v.product_id = $1 order by release_key(v.id) desc, v.id desc`, p.id)
		if err != nil {
			return nil, wrap("list versions", err)
		}
		var rows []versionRow
		for vrows.Next() {
			var (
				vr         versionRow
				vi         creatorv1.VersionInfo
				releasedAt *time.Time
			)
			if err := vrows.Scan(&vr.ID, &vr.Product, &vr.Name, &vr.Artifact, &vr.MemoryMB, &vr.Released, &vr.CreatedAt,
				&vi.RollbackFloor, &vi.Security, &vi.Notes, &releasedAt, &vi.Instances, &vi.Running); err != nil {
				vrows.Close()
				return nil, wrap("list versions", err)
			}
			vi.ID, vi.Version, vi.Released, vi.ArtifactRef, vi.CreatedAt = vr.ID, vr.Name, vr.Released, vr.Artifact, vr.CreatedAt
			vi.ReleasedAt = timeOrZero(releasedAt)
			p.pv.Versions = append(p.pv.Versions, vi)
			rows = append(rows, vr)
		}
		vrows.Close()
		if err := vrows.Err(); err != nil {
			return nil, wrap("list versions", err)
		}
		if err := s.fillVersionStates(ctx, p.id, p.pv.Versions); err != nil {
			return nil, err
		}
		if p.pv.Lines, err = fillFixFacts(ctx, s.pool, p.id, p.pv.Versions); err != nil {
			return nil, err
		}
		latest := -1
		for i := range p.pv.Versions {
			if p.pv.Versions[i].Released && latest < 0 {
				latest = i // newest first
				p.pv.Versions[i].Latest = true
			}
			if p.pv.Versions[i].Servers, err = versionServers(ctx, s.pool, rows[i], nil); err != nil {
				return nil, err
			}
		}
		if latest >= 0 {
			for i := latest + 1; i < len(p.pv.Versions); i++ {
				p.pv.Behind += p.pv.Versions[i].Instances
			}
		}
		out = append(out, p.pv)
	}
	return out, nil
}
