package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"

	"github.com/mrjvadi/creator/internal/versionpolicy"
)

// Which bots a fix release is installed on, and the queue of its rollout.

// movedAwaySQL is true when the owner, or an operator by hand, took the bot
// off this release: it is not put back (R14). The next fix applies again.
func movedAwaySQL(instance, version string) string {
	return `exists (select 1 from rollout_items mi join rollouts mr on mr.id = mi.rollout_id
	                 where mi.instance_id = ` + instance + ` and mi.from_version_id = ` + version + ` and mi.state = 'done'
	                   and mr.kind in ('customer', 'rollback', 'single'))`
}

// fixBot is a running bot a fix may move.
type fixBot struct {
	Instance, Version, Server, Label, User string
}

// fixBots are the running bots the fix still has to reach: older on its line,
// not failed on it before and not taken off it by their owner. With ready set,
// only those that can start now: a live server holding the image, no failed
// migration there and no other change of the bot waiting or running.
func fixBots(ctx context.Context, q db, productID string, fix fixRelease, ready *time.Time) ([]fixBot, error) {
	rows, err := q.Query(ctx, `
		select i.id, i.version_id, coalesce(i.server_id, ''), cur.version, s.user_id
		  from instances i
		  join subscriptions s on s.id = i.subscription_id
		  join product_versions cur on cur.id = i.version_id
		  left join servers srv on srv.id = i.server_id
		 where i.product_id = $1 and i.desired = 'running' and i.version_id <> $2
		   and not exists (select 1 from rollout_items x where x.instance_id = i.id and x.to_version_id = $2
		                      and x.state in ('failed', 'rolled_back'))
		   and not `+movedAwaySQL("i.id", "$2")+`
		   and not schema_blocked($2, null)
		   and ($3::timestamptz is null or (
		        srv.last_seen >= $3 and $4 = any(srv.images)
		        and not exists (select 1 from version_migrations m where m.version_id = $2 and m.server_id = srv.id and m.state = 'failed')
		        and not exists (select 1 from rollout_items o join rollouts r on r.id = o.rollout_id
		                         where o.instance_id = i.id and (o.state = 'upgrading'
		                               or (o.state = 'pending' and r.kind not in ('fleet', 'fix') and r.state in ('running', 'paused'))))
		        and not exists (select 1 from token_swaps ts where ts.instance_id = i.id and ts.state = 'swapping')))
		 order by i.id`, productID, fix.ID, ready, fix.Artifact)
	if err != nil {
		return nil, wrap("list bots for a fix", err)
	}
	all, err := pgx.CollectRows(rows, pgx.RowToStructByPos[fixBot])
	if err != nil {
		return nil, wrap("list bots for a fix", err)
	}
	out := all[:0]
	for _, b := range all {
		if versionpolicy.Covers(fix.Label, b.Label) {
			out = append(out, b)
		}
	}
	return out, nil
}

// splitQueued separates the bots that have no item yet from those whose item
// was skipped and may be tried again. Others stay as they ended.
func splitQueued(ctx context.Context, q db, rolloutID string, bots []fixBot) (queue, revive []fixBot, err error) {
	rows, err := q.Query(ctx, `
		select instance_id, state = 'skipped' and coalesce(reason, '') <> $2
		  from rollout_items where rollout_id = $1`, rolloutID, creatorv1.ItemReasonRemoved)
	if err != nil {
		return nil, nil, wrap("list queued bots", err)
	}
	type item struct {
		Instance string
		Again    bool
	}
	items, err := pgx.CollectRows(rows, pgx.RowToStructByPos[item])
	if err != nil {
		return nil, nil, wrap("list queued bots", err)
	}
	again := make(map[string]bool, len(items))
	for _, it := range items {
		again[it.Instance] = it.Again
	}
	for _, b := range bots {
		switch retry, queued := again[b.Instance]; {
		case !queued:
			queue = append(queue, b)
		case retry:
			revive = append(revive, b)
		}
	}
	return queue, revive, nil
}

func addFixItems(ctx context.Context, tx pgx.Tx, rolloutID, to string, queue, revive []fixBot, operators []string, now time.Time) (int, error) {
	own := make(map[string]bool, len(operators))
	for _, u := range operators {
		own[u] = true
	}
	stage := func(b fixBot) int {
		if own[b.User] {
			return 0
		}
		return 1
	}
	var n int
	if err := tx.QueryRow(ctx, `select count(*) from rollout_items where rollout_id = $1`, rolloutID).Scan(&n); err != nil {
		return 0, wrap("count items", err)
	}
	for _, b := range queue {
		n++
		if _, err := tx.Exec(ctx, `
			insert into rollout_items (id, rollout_id, instance_id, server_id, from_version_id, to_version_id, stage, updated_at)
			values ($1, $2, $3, nullif($4, ''), $5, $6, $7, $8)`,
			itemID(rolloutID, n), rolloutID, b.Instance, b.Server, b.Version, to, stage(b), now); err != nil {
			return 0, wrap("queue bot", err)
		}
	}
	// A skipped item was never sent, so it can carry the same agent key later.
	for _, b := range revive {
		if _, err := tx.Exec(ctx, `
			update rollout_items
			   set state = 'pending', reason = null, finished_at = null, started_at = null, last_sent_at = null,
			       agent_key = null, phase = null, attempt = 0, server_id = nullif($3, ''), from_version_id = $4,
			       stage = $5, updated_at = $6
			 where rollout_id = $1 and instance_id = $2 and state = 'skipped'`,
			rolloutID, b.Instance, b.Server, b.Version, stage(b), now); err != nil {
			return 0, wrap("queue bot again", err)
		}
	}
	return len(queue) + len(revive), nil
}
