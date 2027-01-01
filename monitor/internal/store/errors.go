package store

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	monitorv1 "github.com/mrjvadi/platform-contracts/monitor/v1"
)

const groupColumns = `g.id,g.source,g.kind,g.message,g.error,g.code,g.count,g.first_at,g.last_at,g.resolved_at,g.reopened,g.versions,
	(select count(*) from error_sources s where s.group_id=g.id and s.component like 'bot:%')::int`

func scanGroup(r pgx.CollectableRow) (g monitorv1.ErrorGroup, err error) {
	var resolved *time.Time
	err = r.Scan(&g.ID, &g.Source, &g.Kind, &g.Message, &g.Error, &g.Code, &g.Count, &g.FirstAt, &g.LastAt,
		&resolved, &g.Reopened, &g.Versions, &g.Bots)
	g.ResolvedAt = orZero(resolved)
	return g, err
}

const groupFilter = ` from error_groups g where ($1='all' or ($1='resolved') = (g.resolved_at is not null))
	and ($2='' or g.source=$2)`

// Errors returns one page of groups, the most recent first, and how many
// match.
func (s *Store) Errors(ctx context.Context, status monitorv1.ErrorStatus, source string, limit, offset int) (monitorv1.ErrorList, error) {
	if status == "" {
		status = monitorv1.ErrorsOpen
	}
	out := monitorv1.ErrorList{}
	if err := s.pool.QueryRow(ctx, `select count(*)`+groupFilter, status, source).Scan(&out.Total); err != nil {
		return out, fmt.Errorf("store: count errors: %w", err)
	}
	var err error
	out.Items, err = query(ctx, s, "errors", scanGroup,
		`select `+groupColumns+groupFilter+` order by g.last_at desc, g.id desc limit $3 offset $4`, status, source, limit, offset)
	return out, err
}

// ComponentErrors returns the open groups one component hit.
func (s *Store) ComponentErrors(ctx context.Context, component string, limit int) ([]monitorv1.ErrorGroup, error) {
	return query(ctx, s, "component errors", scanGroup, `select `+groupColumns+` from error_groups g
		join error_sources c on c.group_id=g.id and c.component=$1
		where g.resolved_at is null order by g.last_at desc limit $2`, component, limit)
}

// Error returns one group with its samples and sources.
func (s *Store) Error(ctx context.Context, id int64) (monitorv1.ErrorDetail, error) {
	var d monitorv1.ErrorDetail
	groups, err := query(ctx, s, "error", scanGroup, `select `+groupColumns+` from error_groups g where g.id=$1`, id)
	if err != nil {
		return d, err
	}
	if len(groups) == 0 {
		return d, fmt.Errorf("store: error %d: %w", id, ErrNotFound)
	}
	d.ErrorGroup = groups[0]
	d.Samples, err = query(ctx, s, "samples", pgx.RowToStructByPos[monitorv1.ErrorSample],
		`select at,component,version,error,stack from error_samples where group_id=$1 order by id desc`, id)
	if err != nil {
		return d, err
	}
	d.Sources, err = query(ctx, s, "sources", pgx.RowToStructByPos[monitorv1.ErrorSource],
		`select component,count from error_sources where group_id=$1 order by count desc limit 100`, id)
	return d, err
}

// Resolve marks a group handled. It opens again if the error returns.
func (s *Store) Resolve(ctx context.Context, id int64, by string, now time.Time) error {
	tag, err := s.pool.Exec(ctx, `update error_groups set resolved_at=coalesce(resolved_at,$3), resolved_by=$2 where id=$1`, id, by, now)
	if err != nil {
		return fmt.Errorf("store: resolve: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("store: resolve %d: %w", id, ErrNotFound)
	}
	return nil
}

// Activity is how busy one group has been lately.
type Activity struct {
	ID                int64
	Source, Message   string
	Kind, Error, Code string
	Count             int64
	OpenedAt, LastAt  time.Time
	Resolved          bool
	// Recent is the last five minutes, Before the hour before them.
	Recent, Before int64
}

// Active returns the groups seen since a moment or holding an open alert.
func (s *Store) Active(ctx context.Context, now time.Time, since time.Time) ([]Activity, error) {
	return query(ctx, s, "active errors", pgx.RowToStructByPos[Activity], `select g.id, g.source, g.message, g.kind, g.error, g.code, g.count,
		g.opened_at, g.last_at, g.resolved_at is not null,
		coalesce(sum(b.n) filter (where b.minute > $1), 0)::bigint,
		coalesce(sum(b.n) filter (where b.minute <= $1 and b.minute > $2), 0)::bigint
		from error_groups g left join error_buckets b on b.group_id=g.id
		where g.last_at >= $3 or exists (select 1 from alerts a where a.resolved_at is null
			and a.key in ('error:'||g.id, 'spike:'||g.id))
		group by g.id order by g.id`,
		now.Add(-5*time.Minute), now.Add(-65*time.Minute), since)
}

// Counts says how many groups are open and how many of them appeared since a
// moment.
func (s *Store) Counts(ctx context.Context, since time.Time) (open, fresh int, err error) {
	err = s.pool.QueryRow(ctx, `select count(*) filter (where resolved_at is null),
		count(*) filter (where opened_at >= $1) from error_groups`, since).Scan(&open, &fresh)
	if err != nil {
		return 0, 0, fmt.Errorf("store: error counts: %w", err)
	}
	return open, fresh, nil
}
