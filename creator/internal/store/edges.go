package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mrjvadi/creator/internal/edges"
)

// EdgeSettings reads the one row, writing seed first when there is none.
func (s *Store) EdgeSettings(ctx context.Context, seed edges.Settings) (edges.Settings, error) {
	if _, err := s.pool.Exec(ctx, `
		insert into edge_settings (base_domain, domains_on, image, acme_email, updated_by)
		values ($1, $2, $3, $4, 'environment') on conflict (one) do nothing`,
		seed.BaseDomain, seed.DomainsOn, seed.Image, seed.ACMEEmail); err != nil {
		return edges.Settings{}, wrap("seed edge settings", err)
	}
	var out edges.Settings
	var changed *time.Time
	err := s.pool.QueryRow(ctx, `select base_domain, domains_on, image, acme_email, main_key, requests_out_on,
		main_key_changed_at from edge_settings`).
		Scan(&out.BaseDomain, &out.DomainsOn, &out.Image, &out.ACMEEmail, &out.MainKey, &out.RequestsOutOn, &changed)
	if changed != nil {
		out.MainKeyChanged = *changed
	}
	return out, wrap("read edge settings", err)
}

// SaveEdgeSettings writes what the operator may change; the main key is not
// part of it.
func (s *Store) SaveEdgeSettings(ctx context.Context, v edges.Settings) error {
	_, err := s.pool.Exec(ctx, `
		update edge_settings set base_domain = $1, domains_on = $2, image = $3, acme_email = $4, requests_out_on = $5,
		       updated_at = now(), updated_by = 'operator'`,
		v.BaseDomain, v.DomainsOn, v.Image, v.ACMEEmail, v.RequestsOutOn)
	return wrap("save edge settings", err)
}

// SaveMainKey records the main server's public tunnel key and says whether it
// is a new one.
func (s *Store) SaveMainKey(ctx context.Context, key string) (bool, error) {
	tag, err := s.pool.Exec(ctx, `update edge_settings set main_key = $1,
		main_key_changed_at = case when main_key <> '' then now() else main_key_changed_at end
		where main_key <> $1`, key)
	return tag.RowsAffected() > 0, wrap("save the main key", err)
}

const edgeColumns = `e.id, e.name, e.place, e.address, e.public_key, e.tunnel_port, e.paused, e.draining,
	e.sub_in, e.requests_out, e.version, e.rtt_ms, e.last_seen, e.joined_at, e.created_at, e.egress_ip,
	(select count(*) from instance_edges x join instances i on i.id = x.instance_id
	  where x.edge_id = e.id and i.desired <> 'removed'), e.key_changed_at`

func scanEdge(row pgx.CollectableRow) (edges.Edge, error) {
	var e edges.Edge
	var seen, joined, changed *time.Time
	err := row.Scan(&e.ID, &e.Name, &e.Place, &e.Address, &e.PublicKey, &e.Port, &e.Paused, &e.Draining,
		&e.SubIn, &e.RequestsOut, &e.Version, &e.RTTMs, &seen, &joined, &e.Created, &e.EgressIP, &e.Bots,
		&changed, &e.SubRequests, &e.SubBytes, &e.PanelRequests)
	if seen != nil {
		e.LastSeen = *seen
	}
	if joined != nil {
		e.Joined = *joined
	}
	if changed != nil {
		e.KeyChanged = *changed
	}
	return e, err
}

// Edges lists the edges that are not removed, with today's traffic.
func (s *Store) Edges(ctx context.Context, day time.Time) ([]edges.Edge, error) {
	rows, err := s.pool.Query(ctx, `
		select `+edgeColumns+`, coalesce(u.sub_requests, 0), coalesce(u.sub_bytes, 0), coalesce(u.panel_requests, 0)
		  from edge_servers e
		  left join edge_usage u on u.edge_id = e.id and u.day = $1
		 where e.removed_at is null
		 order by e.created_at, e.id`, day.UTC().Format(time.DateOnly))
	if err != nil {
		return nil, wrap("list edges", err)
	}
	out, err := pgx.CollectRows(rows, scanEdge)
	return out, wrap("list edges", err)
}

// AddEdge gives a new edge the next number.
func (s *Store) AddEdge(ctx context.Context, name, place, address string, at time.Time) (string, error) {
	var id string
	err := s.pool.QueryRow(ctx, `
		insert into edge_servers (id, name, place, address, created_at)
		values ('e' || nextval('edge_number'), $1, $2, $3, $4) returning id`,
		name, place, address, at).Scan(&id)
	return id, edgeErr("add edge", err)
}

// SaveEdge writes an edge's changeable fields.
func (s *Store) SaveEdge(ctx context.Context, e edges.Edge) error {
	var joined *time.Time
	if !e.Joined.IsZero() {
		joined = &e.Joined
	}
	tag, err := s.pool.Exec(ctx, `
		update edge_servers set name = $2, place = $3, paused = $4, draining = $5, sub_in = $6, requests_out = $7,
		       public_key = $8, tunnel_port = $9, joined_at = $10, egress_ip = $11,
		       key_changed_at = case when public_key <> '' and public_key <> $8 then now() else key_changed_at end
		 where id = $1 and removed_at is null`,
		e.ID, e.Name, e.Place, e.Paused, e.Draining, e.SubIn, e.RequestsOut, e.PublicKey, e.Port, joined, e.EgressIP)
	if err != nil {
		return edgeErr("save edge", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// RemoveEdge ends an edge; its row and traffic stay for the record.
func (s *Store) RemoveEdge(ctx context.Context, id string, at time.Time) error {
	tag, err := s.pool.Exec(ctx, `update edge_servers set removed_at = $2 where id = $1 and removed_at is null`, id, at)
	if err != nil {
		return wrap("remove edge", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// ReportEdge records what edged saw of one edge.
func (s *Store) ReportEdge(ctx context.Context, r edges.Status, at time.Time) error {
	return s.inTx(ctx, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `
			update edge_servers set
			       last_seen = case when $2 then $3 else last_seen end,
			       version = case when $4 <> '' then $4 else version end,
			       rtt_ms = case when $2 then $5 else rtt_ms end
			 where id = $1 and removed_at is null`,
			r.ID, r.Alive, at, r.Version, r.RTTMs)
		if err != nil || tag.RowsAffected() == 0 || (r.SubRequests == 0 && r.SubBytes == 0 && r.PanelRequests == 0) {
			return wrap("report edge", err)
		}
		_, err = tx.Exec(ctx, `
			insert into edge_usage (edge_id, day, sub_requests, sub_bytes, panel_requests) values ($1, $2, $3, $4, $5)
			on conflict (edge_id, day) do update
			   set sub_requests = edge_usage.sub_requests + excluded.sub_requests,
			       sub_bytes = edge_usage.sub_bytes + excluded.sub_bytes,
			       panel_requests = edge_usage.panel_requests + excluded.panel_requests`,
			r.ID, at.UTC().Format(time.DateOnly), r.SubRequests, r.SubBytes, r.PanelRequests)
		return wrap("count edge traffic", err)
	})
}

// WithoutExit counts live bots whose requests have no edge to leave from.
func (s *Store) WithoutExit(ctx context.Context, heardSince time.Time) (int, error) {
	var n int
	err := s.pool.QueryRow(ctx, `
		select count(*) from instance_edges x
		  join instances i on i.id = x.instance_id and i.desired <> 'removed'
		  left join edge_servers e on e.id = x.edge_id and e.removed_at is null
		 where e.id is null or e.paused or not e.requests_out or e.last_seen is null or e.last_seen < $1`,
		heardSince).Scan(&n)
	return n, wrap("count bots without an exit", err)
}

// AddressedBots counts the live bots that have a public address.
func (s *Store) AddressedBots(ctx context.Context) (int, error) {
	var n int
	err := s.pool.QueryRow(ctx, `
		select count(*) from instance_domains d join instances i on i.id = d.instance_id
		 where d.kind = 'default' and d.state <> 'removed' and i.desired <> 'removed'`).Scan(&n)
	return n, wrap("count bots with an address", err)
}

func edgeErr(op string, err error) error {
	err = wrap(op, err)
	if errors.Is(err, ErrConflict) {
		return errors.Join(edges.ErrTaken, err)
	}
	return err
}
