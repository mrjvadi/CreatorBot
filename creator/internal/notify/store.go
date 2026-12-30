package notify

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Kinds, in the order a term runs through them.
const (
	KindD7      = "d7"
	KindD3      = "d3"
	KindD1      = "d1"
	KindGrace   = "grace"
	KindStopped = "stopped"
)

// Candidate is an instance with a notice due now. Kind is the single nearest
// point; points already passed are never sent.
type Candidate struct {
	Instance   string
	User       string // "user:<telegram id>"
	Title      string
	Username   string
	Free       bool
	Kind       string
	ExpiresAt  time.Time
	GraceUntil time.Time
	Cancelled  bool
	Renewable  bool // the plan allows renewing
	PriceMinor int64
	PriceAsset string
	TermDays   int

	// Package is set for a package's notice (one per package per stage, never
	// one per bot); Instance then holds the package id and Title its plan's.
	Package string
	Bots    int // how many bots the package has
}

// Store is the notice table plus the query for what is due.
type Store interface {
	Due(ctx context.Context, now time.Time, limit int, stale time.Duration) ([]Candidate, error)
	Claim(ctx context.Context, c Candidate, now time.Time, stale time.Duration) (bool, error)
	Release(ctx context.Context, c Candidate) error
	Sent(ctx context.Context, c Candidate, now time.Time) error
	GiveUp(ctx context.Context, c Candidate, now time.Time, why string) error
}

// PG is the Postgres Store.
type PG struct{ Pool *pgxpool.Pool }

var _ Store = PG{}

// dueSQL picks, per instance, the one nearest notice point that applies at
// $1 (now), so catching up after downtime sends one message, and never a
// 7-day notice for something expiring tomorrow. A point is skipped when the
// plan's term is not longer than it (a 3-day term gets no 7-day notice).
// Removed instances only matter for "stopped", and only shortly after.
// Points already sent, given up, or claimed by a live sweeper are filtered
// here so a full batch is never wasted on them.
const dueSQL = `
with c as (
    select i.id as instance, s.user_id, i.title, i.username, i.free,
           s.expires_at, s.grace_until, s.cancelled_at is not null as cancelled,
           coalesce(pp.renewable, p.renewable) as renewable,
           coalesce(pp.price_minor, p.price_minor) as price_minor,
           coalesce(pp.price_asset, p.price_asset) as price_asset,
           coalesce(pp.term_days, p.term_days) as term_days,
           case
             when i.desired = 'removed' then
                  case when $1 >= s.grace_until then 'stopped' end
             when $1 >= s.grace_until then 'stopped'
             when $1 >= s.expires_at then 'grace'
             when s.expires_at - $1 <= interval '1 day' and coalesce(pp.term_days, p.term_days) > 1 then 'd1'
             when s.expires_at - $1 <= interval '3 days' and coalesce(pp.term_days, p.term_days) > 3 then 'd3'
             when s.expires_at - $1 <= interval '7 days' and coalesce(pp.term_days, p.term_days) > 7 then 'd7'
           end as kind
      from instances i
      join subscriptions s on s.id = i.subscription_id
      join plans p on p.id = s.plan_id
      left join packages pk on pk.id = i.package_id
      left join package_plans pp on pp.id = pk.plan_id
     where i.package_id is null
       and ((i.desired <> 'removed' and s.expires_at < $1 + interval '7 days')
        or (i.desired = 'removed' and s.grace_until <= $1 and i.updated_at > $1 - interval '3 days'))
)
select instance, user_id, title, username, free, kind, expires_at, grace_until,
       cancelled, renewable, price_minor, price_asset, term_days
  from c
 where kind is not null
   and (kind <> 'grace' or grace_until > expires_at)
   and not exists (
        select 1 from instance_notices n
         where n.instance_id = c.instance and n.kind = c.kind and n.expires_at = c.expires_at
           and (n.sent_at is not null or n.gave_up_at is not null or n.claimed_at > $1 - $3::interval))
 order by expires_at, instance
 limit $2`

// packageDueSQL is dueSQL for packages: the same nearest-point rule, one row
// per package. "stopped" is announced for three days after the grace ends.
const packageDueSQL = `
with c as (
    select pk.id as package, pk.user_id, pp.title, pp.free,
           pk.expires_at, pk.grace_until, pk.cancelled_at is not null as cancelled,
           pp.renewable, pp.price_minor, pp.price_asset, pp.term_days,
           (select count(*) from instances i where i.package_id = pk.id) as bots,
           (select count(*) from instances i where i.package_id = pk.id and i.desired <> 'removed') as live,
           case
             when $1 >= pk.grace_until then 'stopped'
             when $1 >= pk.expires_at then 'grace'
             when pk.expires_at - $1 <= interval '1 day' and pp.term_days > 1 then 'd1'
             when pk.expires_at - $1 <= interval '3 days' and pp.term_days > 3 then 'd3'
             when pk.expires_at - $1 <= interval '7 days' and pp.term_days > 7 then 'd7'
           end as kind
      from packages pk
      join package_plans pp on pp.id = pk.plan_id
     where pk.expires_at < $1 + interval '7 days' and pk.grace_until > $1 - interval '3 days'
)
select package, user_id, title, free, kind, expires_at, grace_until,
       cancelled, renewable, price_minor, price_asset, term_days,
       case when kind = 'stopped' then bots else live end
  from c
 where kind is not null
   and (kind <> 'grace' or grace_until > expires_at)
   and (case when kind = 'stopped' then bots else live end) > 0
   and not exists (
        select 1 from package_notices n
         where n.package_id = c.package and n.kind = c.kind and n.expires_at = c.expires_at
           and (n.sent_at is not null or n.gave_up_at is not null or n.claimed_at > $1 - $3::interval))
 order by expires_at, package
 limit $2`

func (s PG) Due(ctx context.Context, now time.Time, limit int, stale time.Duration) ([]Candidate, error) {
	out, err := s.dueBots(ctx, now, limit, stale)
	if err != nil {
		return nil, err
	}
	rows, err := s.Pool.Query(ctx, packageDueSQL, now, limit, fmt.Sprintf("%d seconds", int(stale.Seconds())))
	if err != nil {
		return nil, fmt.Errorf("notify: due packages: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var c Candidate
		if err := rows.Scan(&c.Instance, &c.User, &c.Title, &c.Free, &c.Kind, &c.ExpiresAt, &c.GraceUntil,
			&c.Cancelled, &c.Renewable, &c.PriceMinor, &c.PriceAsset, &c.TermDays, &c.Bots); err != nil {
			return nil, fmt.Errorf("notify: scan package: %w", err)
		}
		c.Package = c.Instance
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (s PG) dueBots(ctx context.Context, now time.Time, limit int, stale time.Duration) ([]Candidate, error) {
	rows, err := s.Pool.Query(ctx, dueSQL, now, limit, fmt.Sprintf("%d seconds", int(stale.Seconds())))
	if err != nil {
		return nil, fmt.Errorf("notify: due: %w", err)
	}
	defer rows.Close()
	var out []Candidate
	for rows.Next() {
		var c Candidate
		if err := rows.Scan(&c.Instance, &c.User, &c.Title, &c.Username, &c.Free, &c.Kind, &c.ExpiresAt, &c.GraceUntil,
			&c.Cancelled, &c.Renewable, &c.PriceMinor, &c.PriceAsset, &c.TermDays); err != nil {
			return nil, fmt.Errorf("notify: scan: %w", err)
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// Claim takes the notice. It is true only for the one caller whose insert
// created the row, or who took over a stale unfinished claim.
func (s PG) Claim(ctx context.Context, c Candidate, now time.Time, stale time.Duration) (bool, error) {
	var got bool
	t, col := tableOf(c)
	err := s.Pool.QueryRow(ctx, `
		insert into `+t+` (`+col+`, kind, expires_at, claimed_at)
		values ($1, $2, $3, $4)
		on conflict (`+col+`, kind, expires_at) do update set claimed_at = excluded.claimed_at
		  where `+t+`.sent_at is null and `+t+`.gave_up_at is null
		    and `+t+`.claimed_at < $4 - $5::interval
		returning true`, c.Instance, c.Kind, c.ExpiresAt, now, fmt.Sprintf("%d seconds", int(stale.Seconds()))).Scan(&got)
	if err == pgx.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("notify: claim: %w", err)
	}
	return got, nil
}

// Release deletes an unfinished claim so the next sweep retries it.
func (s PG) Release(ctx context.Context, c Candidate) error {
	t, col := tableOf(c)
	_, err := s.Pool.Exec(ctx, `
		delete from `+t+`
		 where `+col+` = $1 and kind = $2 and expires_at = $3 and sent_at is null and gave_up_at is null`,
		c.Instance, c.Kind, c.ExpiresAt)
	return err
}

func (s PG) Sent(ctx context.Context, c Candidate, now time.Time) error {
	t, col := tableOf(c)
	_, err := s.Pool.Exec(ctx, `update `+t+` set sent_at = $4
		 where `+col+` = $1 and kind = $2 and expires_at = $3`, c.Instance, c.Kind, c.ExpiresAt, now)
	return err
}

func (s PG) GiveUp(ctx context.Context, c Candidate, now time.Time, why string) error {
	t, col := tableOf(c)
	_, err := s.Pool.Exec(ctx, `update `+t+` set gave_up_at = $4, gave_up_why = $5
		 where `+col+` = $1 and kind = $2 and expires_at = $3`, c.Instance, c.Kind, c.ExpiresAt, now, why)
	return err
}

// tableOf is the claim table and key column a candidate's notice lives in.
func tableOf(c Candidate) (table, column string) {
	if c.Package != "" {
		return "package_notices", "package_id"
	}
	return "instance_notices", "instance_id"
}
