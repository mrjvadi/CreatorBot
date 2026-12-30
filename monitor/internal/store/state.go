package store

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	monitorv1 "github.com/mrjvadi/platform-contracts/monitor/v1"
)

// Seen is one component as one look found it.
type Seen struct {
	ID, Kind, Name, Server, Product, Version string
	State, Reason                            string
}

// refresh is how stale seen_at may get before an unchanged component is
// written again: a heartbeat every few seconds must not be a write every few
// seconds.
const refresh = 30 * time.Second

// StateGone marks a component that is no longer listed.
const StateGone = "gone"

// See records components and, for each whose state changed, the change.
func (s *Store) See(ctx context.Context, now time.Time, seen []Seen) error {
	// One order for every writer, so two passes cannot lock each other out.
	slices.SortFunc(seen, func(a, b Seen) int { return strings.Compare(a.ID, b.ID) })
	return s.tx(ctx, "see", func(tx pgx.Tx) error {
		for _, c := range seen {
			if err := see(ctx, tx, now, c); err != nil {
				return err
			}
		}
		return nil
	})
}

func see(ctx context.Context, tx pgx.Tx, now time.Time, c Seen) error {
	var old, product, version string
	var at time.Time
	err := tx.QueryRow(ctx, `select state, product, version, seen_at from components where id=$1 for update`, c.ID).
		Scan(&old, &product, &version, &at)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		_, err = tx.Exec(ctx, `insert into components (id,kind,name,server,product,version,state,reason,since,seen_at)
			values ($1,$2,$3,$4,$5,$6,$7,$8,$9,$9) on conflict (id) do nothing`,
			c.ID, c.Kind, c.Name, c.Server, c.Product, c.Version, c.State, c.Reason, now)
		return err
	case err != nil:
		return err
	}
	// A source that does not name the product or version keeps them.
	c.Product, c.Version = cmp.Or(c.Product, product), cmp.Or(c.Version, version)
	if old == c.State && product == c.Product && version == c.Version && now.Sub(at) < refresh {
		return nil
	}
	if old != c.State {
		if _, err := tx.Exec(ctx, `insert into status_changes (component,old_state,new_state,reason,at) values ($1,$2,$3,$4,$5)`,
			c.ID, old, c.State, c.Reason, now); err != nil {
			return err
		}
	}
	_, err = tx.Exec(ctx, `update components set name=$2, server=$3, product=$4, version=$5, reason=$7, seen_at=$8,
		since = case when state = $6 then since else $8 end, state=$6 where id=$1`,
		c.ID, c.Name, c.Server, c.Product, c.Version, c.State, c.Reason, now)
	return err
}

// Describe records an instance's product and version, which only an
// observation names; the state stays the heartbeat's.
func (s *Store) Describe(ctx context.Context, id, product, version string) error {
	return s.exec(ctx, "describe", `update components set product=$2, version=$3
		where id=$1 and (product<>$2 or version<>$3)`, id, product, version)
}

// Gone marks every component of a kind on a server that is not in keep.
func (s *Store) Gone(ctx context.Context, now time.Time, server, kind string, keep []string) error {
	ids, err := query(ctx, s, "gone", pgx.RowTo[string],
		`select id from components where server=$1 and kind=$2 and state<>$3 and not (id = any($4))`,
		server, kind, StateGone, keep)
	if err != nil || len(ids) == 0 {
		return err
	}
	return s.tx(ctx, "gone", func(tx pgx.Tx) error {
		for _, id := range ids {
			if _, err := tx.Exec(ctx, `insert into status_changes (component,old_state,new_state,at)
				select id, state, $2, $3 from components where id=$1`, id, StateGone, now); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `update components set state=$2, since=$3, seen_at=$3 where id=$1`, id, StateGone, now); err != nil {
				return err
			}
		}
		return nil
	})
}

// Components returns everything known that still exists.
func (s *Store) Components(ctx context.Context) ([]monitorv1.Component, error) {
	return query(ctx, s, "components", scanComponent, `select id,kind,name,server,product,version,state,reason,since,seen_at
		from components where state<>$1 order by id`, StateGone)
}

// Component returns one component.
func (s *Store) Component(ctx context.Context, id string) (monitorv1.Component, error) {
	list, err := query(ctx, s, "component", scanComponent, `select id,kind,name,server,product,version,state,reason,since,seen_at
		from components where id=$1`, id)
	if err != nil {
		return monitorv1.Component{}, err
	}
	if len(list) == 0 {
		return monitorv1.Component{}, fmt.Errorf("store: component: %w", ErrNotFound)
	}
	return list[0], nil
}

func scanComponent(r pgx.CollectableRow) (c monitorv1.Component, err error) {
	err = r.Scan(&c.ID, &c.Kind, &c.Name, &c.Server, &c.Product, &c.Version, &c.State, &c.Reason, &c.Since, &c.SeenAt)
	return c, err
}

// Beat records a server's heartbeat.
func (s *Store) Beat(ctx context.Context, server string, at time.Time, memTotal, memAvail int64) error {
	return s.exec(ctx, "beat", `insert into servers (server,last_beat,mem_total_mb,mem_avail_mb) values ($1,$2,$3,$4)
		on conflict (server) do update set last_beat=$2, mem_total_mb=$3, mem_avail_mb=$4`, server, at, memTotal, memAvail)
}

// SetDisk records what an observation said about a server's disk.
func (s *Store) SetDisk(ctx context.Context, server string, d monitorv1.Disk) error {
	return s.exec(ctx, "disk", `update servers set disk_total_mb=$2, disk_free_mb=$3 where server=$1`, server, d.TotalMB, d.FreeMB)
}

// Servers returns every agent that has ever reported.
func (s *Store) Servers(ctx context.Context) ([]monitorv1.Server, error) {
	return query(ctx, s, "servers", func(r pgx.CollectableRow) (v monitorv1.Server, err error) {
		err = r.Scan(&v.Server, &v.LastHeartbeat, &v.MemTotalMB, &v.MemAvailableMB, &v.Disk.TotalMB, &v.Disk.FreeMB)
		return v, err
	}, `select server,last_beat,mem_total_mb,mem_avail_mb,disk_total_mb,disk_free_mb from servers order by server`)
}

// Restarts counts the restarts of each component since a moment.
func (s *Store) Restarts(ctx context.Context, since time.Time) (map[string]int, error) {
	type row struct {
		ID string
		N  int
	}
	rows, err := query(ctx, s, "restarts", pgx.RowToStructByPos[row],
		`select component, sum(n)::int from restarts where at >= $1 group by component`, since)
	out := map[string]int{}
	for _, r := range rows {
		out[r.ID] = r.N
	}
	return out, err
}
