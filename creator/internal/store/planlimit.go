package store

import (
	"context"

	"github.com/mrjvadi/creator/internal/catalog"
	"github.com/mrjvadi/creator/internal/subscription"
)

// LiveBotsOfPlan counts a user's bots of one plan that still count against a
// per-user limit (PACKAGES.md S3): instances not removed, plus new purchases
// still on their way to becoming one. A removed or expired bot frees its place.
func (s *Store) LiveBotsOfPlan(ctx context.Context, user subscription.UserID, plan catalog.PlanID) (int, error) {
	var n int
	err := s.pool.QueryRow(ctx, `
		select (select count(*) from instances i join subscriptions sb on sb.id = i.subscription_id
		         where sb.user_id = $1 and sb.plan_id = $2 and i.desired <> 'removed')
		     + (select count(*) from purchases p
		         where p.user_id = $1 and p.plan_id = $2 and p.kind = 'new'
		           and p.state in ('requested', 'held', 'provisioning'))`,
		string(user), string(plan)).Scan(&n)
	return n, wrap("count bots of plan", err)
}

// SetServerTags replaces a server's tags and/or flips its accept-untagged
// switch (PACKAGES.md S1), with an audit row in the same transaction. It never
// moves an installed bot (S6): placement reads tags only for new installs.
func (s *Store) SetServerTags(ctx context.Context, id, operator string, tags *[]string, acceptUntagged *bool, reason string) error {
	var t any
	if tags != nil {
		list := *tags
		if list == nil {
			list = []string{}
		}
		t = list
	}
	var found bool
	err := s.pool.QueryRow(ctx, `
		with changed as (
			update servers set tags = coalesce($2::text[], tags),
			                   accept_untagged = coalesce($3::boolean, accept_untagged)
			 where id = $1
			returning id, placement_paused, capacity_override, placement_role
		), recorded as (
			insert into server_placement_audit (server_id, operator_id, paused, reason, capacity_override, placement_role)
			select id, $4, placement_paused, $5, capacity_override, placement_role from changed
		)
		select exists(select 1 from changed)`,
		id, t, acceptUntagged, operator, "tags: "+reason).Scan(&found)
	if err != nil {
		return wrap("set server tags", err)
	}
	if !found {
		return ErrNotFound
	}
	return nil
}
