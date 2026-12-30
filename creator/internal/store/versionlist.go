package store

import (
	"context"
	"time"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
)

// What the operator's version list shows beyond a release's name: its state,
// why it was withdrawn, the plans that sell it, and whether it can be deleted
// (and if not, what stops it).

// deleteBlockSQL names the first thing that references a release, "" when
// none does. It mirrors the foreign keys onto product_versions; DeleteVersion
// itself asks the database, so a table missing here only makes this answer
// optimistic, never makes a delete unsafe.
const deleteBlockSQL = `
	case when exists (select 1 from instances i where i.version_id = v.id or i.prev_version_id = v.id) then 'instances'
	     when exists (select 1 from plans x where x.version_id = v.id) then 'plans'
	     when exists (select 1 from subscriptions x where x.version_id = v.id) then 'subscriptions'
	     when exists (select 1 from purchases x where x.version_id = v.id) then 'purchases'
	     when exists (select 1 from rollouts x where x.from_version_id = v.id or x.to_version_id = v.id)
	       or exists (select 1 from rollout_items x where x.from_version_id = v.id or x.to_version_id = v.id) then 'rollouts'
	     when exists (select 1 from version_migrations x where x.version_id = v.id) then 'migrations'
	     when exists (select 1 from version_notices x where x.version_id = v.id) then 'notices'
	     when exists (select 1 from product_versions x where x.rollback_floor_version_id = v.id) then 'rollback_floor'
	     when p.security_floor_version_id = v.id then 'security_floor'
	     else '' end`

// fillVersionStates adds the state facts to the releases of one product, in
// the order they were listed.
func (s *Store) fillVersionStates(ctx context.Context, product string, versions []creatorv1.VersionInfo) error {
	type facts struct {
		withdrawnAt *time.Time
		reason, by  string
		floor       bool
		block       string
	}
	rows, err := s.pool.Query(ctx, `
		select v.id, v.withdrawn_at, v.withdrawn_reason, v.withdrawn_by,
		       coalesce(p.security_floor_version_id = v.id, false), `+deleteBlockSQL+`
		  from product_versions v join products p on p.id = v.product_id
		 where v.product_id = $1`, product)
	if err != nil {
		return wrap("read version states", err)
	}
	byID := map[string]facts{}
	for rows.Next() {
		var id string
		var f facts
		if err := rows.Scan(&id, &f.withdrawnAt, &f.reason, &f.by, &f.floor, &f.block); err != nil {
			rows.Close()
			return wrap("read version states", err)
		}
		byID[id] = f
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return wrap("read version states", err)
	}
	plans, err := s.versionPlans(ctx, product)
	if err != nil {
		return err
	}
	for i := range versions {
		v, f := &versions[i], byID[versions[i].ID]
		v.State = stateOf(v.Released, f.withdrawnAt)
		v.WithdrawnAt, v.WithdrawnReason, v.WithdrawnBy = timeOrZero(f.withdrawnAt), f.reason, f.by
		v.IsFloor, v.DeleteBlock, v.CanDelete = f.floor, f.block, f.block == ""
		v.Plans = plans[v.ID]
		if v.Plans == nil {
			v.Plans = []creatorv1.VersionPlan{}
		}
	}
	return nil
}

func (s *Store) versionPlans(ctx context.Context, product string) (map[string][]creatorv1.VersionPlan, error) {
	rows, err := s.pool.Query(ctx, `
		select version_id, id, title, archived from plans
		 where product_id = $1 and id not like $2 order by archived, created_at, id`, product, BotPlanPrefix+"%")
	if err != nil {
		return nil, wrap("list plans by version", err)
	}
	defer rows.Close()
	out := map[string][]creatorv1.VersionPlan{}
	for rows.Next() {
		var version string
		var p creatorv1.VersionPlan
		if err := rows.Scan(&version, &p.ID, &p.Title, &p.Archived); err != nil {
			return nil, wrap("list plans by version", err)
		}
		out[version] = append(out[version], p)
	}
	return out, wrap("list plans by version", rows.Err())
}
