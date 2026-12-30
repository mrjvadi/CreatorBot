package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"

	"github.com/mrjvadi/creator/internal/instance"
	"github.com/mrjvadi/creator/internal/outgoing"
)

// RequestsOutOn is the operator's switch.
func (s *Store) RequestsOutOn(ctx context.Context) (bool, error) {
	var on bool
	err := s.pool.QueryRow(ctx, `select coalesce((select requests_out_on from edge_settings), false)`).Scan(&on)
	return on, wrap("read the requests-out switch", err)
}

// OutgoingEdges are the live edges as the choice sees them.
func (s *Store) OutgoingEdges(ctx context.Context) ([]outgoing.Edge, error) {
	rows, err := s.pool.Query(ctx, `
		select id, coalesce(nullif(egress_ip, ''), address), joined_at is not null, paused, draining, requests_out,
		       coalesce(last_seen, '0001-01-01'), coalesce(joined_at, '0001-01-01')
		  from edge_servers where removed_at is null order by id`)
	if err != nil {
		return nil, wrap("list edges for requests out", err)
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (outgoing.Edge, error) {
		var e outgoing.Edge
		err := row.Scan(&e.ID, &e.Address, &e.Joined, &e.Paused, &e.Draining, &e.Out, &e.LastSeen, &e.JoinedAt)
		return e, err
	})
	return out, wrap("list edges for requests out", err)
}

// OutgoingBots are the instances of the named products that are not removed,
// and every instance still tied to an edge.
func (s *Store) OutgoingBots(ctx context.Context, products []string) ([]outgoing.Bot, error) {
	rows, err := s.pool.Query(ctx, `
		select i.id, p.slug, v.version, coalesce(i.server_id, ''),
		       i.desired = 'running' and i.observed = 'running', i.desired = 'removed',
		       coalesce((select d.host from instance_domains d where d.instance_id = i.id and d.canonical), ''),
		       i.egress, x.instance_id is not null, coalesce(x.edge_id, ''), coalesce(x.stay, false)
		  from instances i
		  join products p on p.id = i.product_id
		  join product_versions v on v.id = i.version_id
		  left join instance_edges x on x.instance_id = i.id
		 where (p.slug = any($1) and i.desired <> 'removed') or x.instance_id is not null
		 order by i.id`, products)
	if err != nil {
		return nil, wrap("list bots for requests out", err)
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (outgoing.Bot, error) {
		var b outgoing.Bot
		err := row.Scan(&b.Instance, &b.Product, &b.Version, &b.Server, &b.Running, &b.Removed,
			&b.Host, &b.Egress, &b.Tied, &b.Edge, &b.Stay)
		return b, err
	})
	return out, wrap("list bots for requests out", err)
}

// TieNew gives an instance being provisioned its edge, keeping one it has.
func (s *Store) TieNew(ctx context.Context, instance, edge string) error {
	_, err := s.pool.Exec(ctx, `
		insert into instance_edges (instance_id, edge_id) values ($1, nullif($2, ''))
		on conflict (instance_id) do nothing`, instance, edge)
	return wrap("tie a new instance to an edge", err)
}

// DropStrayTies forgets ties of instances that never came to exist.
func (s *Store) DropStrayTies(ctx context.Context, olderThan time.Time) error {
	_, err := s.pool.Exec(ctx, `
		delete from instance_edges x where x.assigned_at < $1
		   and not exists (select 1 from instances i where i.id = x.instance_id)`, olderThan)
	return wrap("drop stray ties", err)
}

// Tie records the edge of an instance ("" for none yet).
func (s *Store) Tie(ctx context.Context, instance, edge string) error {
	_, err := s.pool.Exec(ctx, `
		insert into instance_edges (instance_id, edge_id) values ($1, nullif($2, ''))
		on conflict (instance_id) do update set edge_id = excluded.edge_id, assigned_at = now()`, instance, edge)
	return wrap("tie an instance to an edge", err)
}

// Untie forgets an instance's edge.
func (s *Store) Untie(ctx context.Context, instance string) error {
	_, err := s.pool.Exec(ctx, `delete from instance_edges where instance_id = $1`, instance)
	return wrap("untie an instance", err)
}

// SetStay records the owner's choice to keep the address.
func (s *Store) SetStay(ctx context.Context, instance string, stay bool) error {
	tag, err := s.pool.Exec(ctx, `update instance_edges set stay = $2 where instance_id = $1`, instance, stay)
	if err != nil {
		return wrap("save the choice to stay", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// SetEgress records what the agent says the container runs with.
func (s *Store) SetEgress(ctx context.Context, id instance.ID, mark string) error {
	_, err := s.pool.Exec(ctx, `update instances set egress = $2 where id = $1 and egress <> $2`, string(id), mark)
	return wrap("set egress", err)
}

// Exits are the ties edged serves.
func (s *Store) Exits(ctx context.Context) ([]creatorv1.EdgeExit, error) {
	rows, err := s.pool.Query(ctx, `
		select x.instance_id, e.id, coalesce(nullif(e.egress_ip, ''), e.address), x.stay
		  from instance_edges x join edge_servers e on e.id = x.edge_id
		 where e.removed_at is null
		 order by x.instance_id`)
	if err != nil {
		return nil, wrap("list exits", err)
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (creatorv1.EdgeExit, error) {
		var x creatorv1.EdgeExit
		err := row.Scan(&x.Instance, &x.Edge, &x.Address, &x.Stay)
		return x, err
	})
	return out, wrap("list exits", err)
}
