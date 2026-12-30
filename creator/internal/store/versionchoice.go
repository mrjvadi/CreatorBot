package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"

	"github.com/mrjvadi/creator/internal/versionpolicy"
)

// Customer-chosen versions (agentmanager/UPGRADE-CHOICE.md). The decision is
// versionpolicy.Installable; this file reads the facts it needs in one
// transaction, answers the listing, and writes the one-item rollout of kind
// 'customer' that a change becomes. The runner then does what it does for any
// rollout.

// DefaultVersionChangesPerDay is R7's limit when the caller does not set one.
const DefaultVersionChangesPerDay = 5

type refRow struct {
	ID, Name, Notes string
	Security, Fix   bool
	ReleasedAt      *time.Time
	CreatedAt       time.Time
	Key             []int64 // release_key, the order of releases

	// State and WithdrawnReason are filled by scanRef only; a row read some
	// other way leaves the state unsaid.
	State           creatorv1.VersionState
	WithdrawnReason string
}

func (r refRow) ref() creatorv1.VersionRef {
	return creatorv1.VersionRef{ID: r.ID, Version: r.Name, Notes: r.Notes, Security: r.Security, Fix: r.Fix && !r.Security,
		ReleasedAt: timeOrZero(r.ReleasedAt), State: r.State, WithdrawnReason: r.WithdrawnReason}
}
func (r refRow) pv() versionpolicy.Version {
	return versionpolicy.Version{ID: r.ID, Name: r.Name, CreatedAt: r.CreatedAt, Key: r.Key}
}

type optionRow struct {
	refRow
	Prepared bool
	// SchemaBlocked: the database on the instance's server is past it.
	SchemaBlocked bool
}

// choice is what one instance's owner can see and do.
type choice struct {
	out     creatorv1.InstanceVersions
	base    versionpolicy.Facts // everything but Target and Prepared
	current refRow
	product string // product id
	options []optionRow
}

const refCols = `v.id, v.version, v.notes, v.security, v.released_at, v.created_at, v.released, v.withdrawn_at, v.withdrawn_reason, v.fix, release_key(v.id)`

func scanRef(row pgx.Row, extra ...any) (refRow, error) {
	var (
		r         refRow
		released  bool
		withdrawn *time.Time
	)
	dst := append([]any{&r.ID, &r.Name, &r.Notes, &r.Security, &r.ReleasedAt, &r.CreatedAt, &released, &withdrawn, &r.WithdrawnReason, &r.Fix, &r.Key}, extra...)
	err := row.Scan(dst...)
	r.State = stateOf(released, withdrawn)
	return r, err
}

// loadChoice reads the instance, its versions and every fact of the policy.
// user, when set, must own the instance: "not yours" and "does not exist" are
// one answer (ReasonNotOwner, not_found). lock takes the instance row for
// update, so two changes of one instance cannot both decide they are free.
func loadChoice(ctx context.Context, q db, who Asker, instanceID string, now time.Time, maxChanges int, lock bool) (*choice, error) {
	notOwner := refuse(codeNotFound, creatorv1.ReasonNotOwner, "instance %q not found", instanceID)
	var (
		c                         choice
		productID, owner, desired string
		server                    *string
		curID                     string
		secFloor                  *string
		slug, title               string
		sfRow                     *refRow
		lockSQL                   string
	)
	if lock {
		lockSQL = ` for update of i`
	}
	err := q.QueryRow(ctx, `
		select i.product_id, s.user_id, i.desired::text, i.server_id, i.version_id, pr.slug, pr.title, pr.security_floor_version_id
		  from instances i
		  join subscriptions s on s.id = i.subscription_id
		  join products pr on pr.id = i.product_id
		 where i.id = $1`+lockSQL, instanceID).Scan(&productID, &owner, &desired, &server, &curID, &slug, &title, &secFloor)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, notOwner
	}
	if err != nil {
		return nil, wrap("read instance", err)
	}
	if who.User != "" && owner != who.User {
		return nil, notOwner
	}
	c.product = productID
	srv := ""
	if server != nil {
		srv = *server
	}

	if c.current, err = scanRef(q.QueryRow(ctx, `select `+refCols+` from product_versions v where v.id = $1`, curID)); err != nil {
		return nil, wrap("read current version", err)
	}
	if secFloor != nil {
		r, err := scanRef(q.QueryRow(ctx, `select `+refCols+` from product_versions v where v.id = $1`, *secFloor))
		if err != nil {
			return nil, wrap("read security floor", err)
		}
		sfRow = &r
	}

	var inFlight bool
	if err := q.QueryRow(ctx, `
		select exists (select 1 from rollout_items ri join rollouts r on r.id = ri.rollout_id
		                where ri.instance_id = $1
		                  and (ri.state = 'upgrading'
		                       or (ri.state = 'pending' and r.kind not in ('fleet', 'fix') and r.state in ('running', 'paused'))))
		    or exists (select 1 from token_swaps where instance_id = $1 and state = 'swapping')`,
		instanceID).Scan(&inFlight); err != nil {
		return nil, wrap("check in-flight change", err)
	}
	var used int
	if err := q.QueryRow(ctx, `
		select count(*) from rollouts r join rollout_items ri on ri.rollout_id = r.id
		 where r.kind = 'customer' and ri.instance_id = $1 and r.created_at > $2::timestamptz - interval '24 hours'`,
		instanceID, now).Scan(&used); err != nil {
		return nil, wrap("count changes", err)
	}

	c.base = versionpolicy.Facts{
		Current: c.current.pv(), Running: desired == "running", InFlight: inFlight,
		ChangesLastDay: used, MaxChanges: maxChanges,
	}
	if sfRow != nil {
		c.base.SecurityFloor = sfRow.pv()
	}

	// Released versions, newest first, each with whether it is prepared on
	// the instance's server: its image is there, and (for a product whose
	// schema changes) its migration has run there or an instance already runs
	// it there (0017's version_is_prepared, per server).
	rows, err := q.Query(ctx, `
		select `+refCols+`,
		       (srv.id is not null
		        and v.artifact_ref = any(coalesce(srv.images, '{}'))
		        and (not pr.migrates
		             or exists (select 1 from version_migrations m where m.version_id = v.id and m.server_id = srv.id and m.state = 'succeeded')
		             or exists (select 1 from instances x where x.version_id = v.id and x.server_id = srv.id and x.desired <> 'removed'))),
		       -- the floor of THIS instance's server
		       (srv.id is not null and schema_blocked(v.id, srv.id))
		  from product_versions v
		  join products pr on pr.id = v.product_id
		  left join servers srv on srv.id = nullif($2, '')
		 where v.product_id = $1 and (v.released or ($3 and v.withdrawn_at is null))
		 order by release_key(v.id) desc, v.id desc`, productID, srv, who.PlatformAdmin)
	if err != nil {
		return nil, wrap("list versions", err)
	}
	defer rows.Close()
	for rows.Next() {
		var o optionRow
		r, err := scanRef(rows, &o.Prepared, &o.SchemaBlocked)
		if err != nil {
			return nil, wrap("list versions", err)
		}
		o.refRow = r
		c.options = append(c.options, o)
	}
	if err := rows.Err(); err != nil {
		return nil, wrap("list versions", err)
	}
	rows.Close()

	c.out = creatorv1.InstanceVersions{
		Instance: instanceID, Product: slug, ProductTitle: title, Current: c.current.ref(),
		ChangesUsed: used, ChangesLimit: maxChanges, Versions: []creatorv1.VersionOption{},
	}
	if sfRow != nil {
		c.out.SecurityFloor = sfRow.Name
	}
	latestSeen := false
	for _, o := range c.options {
		reason := c.reason(o)
		isLatest := o.State == creatorv1.VersionReleased && !latestSeen
		latestSeen = latestSeen || isLatest
		c.out.Versions = append(c.out.Versions, creatorv1.VersionOption{
			VersionRef: o.ref(), IsCurrent: o.ID == c.current.ID, IsLatest: isLatest,
			Downgrade:   versionpolicy.Downgrade(c.current.pv(), o.pv()),
			Installable: reason == "", Reason: reason,
		})
	}
	if c.out.InFlight, c.out.Last, err = loadChanges(ctx, q, instanceID); err != nil {
		return nil, err
	}
	return &c, nil
}

func (c *choice) reason(o optionRow) string {
	f := c.base
	f.Target, f.Prepared, f.SchemaBlocked = o.pv(), o.Prepared, o.SchemaBlocked
	return versionpolicy.Installable(f)
}

// loadChanges reads the change in flight (running, or queued by someone other
// than a fleet rollout, the same definition the policy blocks on) and the last
// one that ended.
func loadChanges(ctx context.Context, q db, instanceID string) (inflight, last *creatorv1.VersionChange, err error) {
	read := func(where string) (*creatorv1.VersionChange, error) {
		var (
			ch                creatorv1.VersionChange
			kind, state       string
			from, to          refRow
			started, finished *time.Time
			phase, reason     string
		)
		row := q.QueryRow(ctx, `
			select r.id, r.kind, ri.state, coalesce(ri.phase, ''), coalesce(ri.reason, ''),
			       coalesce(ri.started_at, ri.updated_at), ri.finished_at,
			       vf.id, vf.version, vf.notes, vf.security, vf.released_at, vf.created_at, vf.fix, release_key(vf.id),
			       v.id, v.version, v.notes, v.security, v.released_at, v.created_at, v.fix, release_key(v.id)
			  from rollout_items ri
			  join rollouts r on r.id = ri.rollout_id
			  join product_versions vf on vf.id = ri.from_version_id
			  join product_versions v on v.id = ri.to_version_id
			 where ri.instance_id = $1 and `+where+`
			 order by coalesce(ri.finished_at, ri.started_at, ri.updated_at) desc, ri.id desc limit 1`, instanceID)
		err := row.Scan(&ch.Rollout, &kind, &state, &phase, &reason, &started, &finished,
			&from.ID, &from.Name, &from.Notes, &from.Security, &from.ReleasedAt, &from.CreatedAt, &from.Fix, &from.Key,
			&to.ID, &to.Name, &to.Notes, &to.Security, &to.ReleasedAt, &to.CreatedAt, &to.Fix, &to.Key)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		if err != nil {
			return nil, wrap("read version change", err)
		}
		ch.Kind, ch.State, ch.Phase, ch.Reason = creatorv1.RolloutKind(kind), creatorv1.ItemState(state), phase, reason
		ch.From, ch.To = from.ref(), to.ref()
		ch.Downgrade = versionpolicy.Downgrade(from.pv(), to.pv())
		ch.StartedAt, ch.FinishedAt = timeOrZero(started), timeOrZero(finished)
		return &ch, nil
	}
	if inflight, err = read(`(ri.state = 'upgrading' or (ri.state = 'pending' and r.kind not in ('fleet', 'fix') and r.state in ('running', 'paused')))`); err != nil {
		return nil, nil, err
	}
	last, err = read(`ri.state in ('done', 'rolled_back', 'failed')`)
	return inflight, last, err
}

// Asker is the person asking about their bot. PlatformAdmin, set by the API
// only when an operator service vouches for it, lets them see and install a
// dev release on a bot of their own.
type Asker struct {
	User          string
	PlatformAdmin bool
}

// InstanceVersions answers the listing for the owner of an instance.
func (s *Store) InstanceVersions(ctx context.Context, user, instanceID string, now time.Time, maxChanges int) (creatorv1.InstanceVersions, error) {
	return s.InstanceVersionsFor(ctx, Asker{User: user}, instanceID, now, maxChanges)
}

// InstanceVersionsFor is InstanceVersions for an asker who may be a platform admin.
func (s *Store) InstanceVersionsFor(ctx context.Context, who Asker, instanceID string, now time.Time, maxChanges int) (creatorv1.InstanceVersions, error) {
	c, err := loadChoice(ctx, s.pool, who, instanceID, now, maxChanges, false)
	if err != nil {
		return creatorv1.InstanceVersions{}, err
	}
	return c.out, nil
}

// SetInstanceVersion moves an instance to a release its owner chose.
func (s *Store) SetInstanceVersion(ctx context.Context, user, instanceID, versionID, key string, now time.Time, maxChanges int) (creatorv1.InstanceVersions, error) {
	return s.SetInstanceVersionFor(ctx, Asker{User: user}, instanceID, versionID, key, now, maxChanges)
}

// SetInstanceVersionFor moves an instance to a release its owner chose, up or
// down, by recording a one-item rollout of kind 'customer'. A repeat with the
// same key (same user and instance) changes nothing and answers the current
// state. A refusal carries one of creator/v1's reasons, the same word the
// listing shows. A withdrawn release is refused with its own word; a dev
// release is unknown to anyone but a platform admin on their own bot.
func (s *Store) SetInstanceVersionFor(ctx context.Context, who Asker, instanceID, versionID, key string, now time.Time, maxChanges int) (creatorv1.InstanceVersions, error) {
	fullKey := versionpolicy.ChangeKey(who.User, instanceID, key)
	var out creatorv1.InstanceVersions
	err := s.inTx(ctx, func(tx pgx.Tx) error {
		c, err := loadChoice(ctx, tx, who, instanceID, now, maxChanges, true)
		if err != nil {
			return err
		}
		if _, ok, err := rolloutByKey(ctx, tx, fullKey); err != nil {
			return err
		} else if ok {
			out = c.out // already recorded; nothing more to do
			return nil
		}
		target, err := c.target(ctx, tx, versionID)
		if err != nil {
			return err
		}
		if reason := c.reason(*target); reason != "" {
			return refuse(codeFailedPrecondition, reason, "version %q cannot be installed now: %s", target.Name, reason)
		}
		var ro creatorv1.Rollout
		if err := insertOneItemRollout(ctx, tx, &ro, fullKey, creatorv1.RolloutCustomer, c.product, c.current.ID, target.ID,
			versionpolicy.Downgrade(c.current.pv(), target.pv()), who.User, instanceID, now); err != nil {
			return err
		}
		c2, err := loadChoice(ctx, tx, who, instanceID, now, maxChanges, false)
		if err != nil {
			return err
		}
		out = c2.out
		return nil
	})
	if errors.Is(err, ErrConflict) {
		// Two callers raced on one key: the other one's change is the answer.
		return s.InstanceVersionsFor(ctx, who, instanceID, now, maxChanges)
	}
	return out, err
}

// target finds the chosen release among the ones this asker may see. A
// withdrawn one is named as such (its owner learns why they cannot pick it);
// anything else not on the list is simply unknown.
func (c *choice) target(ctx context.Context, q db, versionID string) (*optionRow, error) {
	for i := range c.options {
		if c.options[i].ID == versionID {
			return &c.options[i], nil
		}
	}
	var withdrawn bool
	err := q.QueryRow(ctx, `select withdrawn_at is not null from product_versions where id = $1 and product_id = $2`,
		versionID, c.product).Scan(&withdrawn)
	if err == nil && withdrawn {
		return nil, refuse(codeFailedPrecondition, creatorv1.ReasonVersionWithdrawn, "version %q was withdrawn and cannot be installed", versionID)
	}
	return nil, refuse(codeNotFound, creatorv1.ReasonUnknownVersion, "version %q is not an installable version of this product", versionID)
}
