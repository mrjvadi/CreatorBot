package store

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mrjvadi/creator/internal/instance"
	"github.com/mrjvadi/creator/internal/placement"
	"github.com/mrjvadi/creator/internal/subscription"
)

// ── servers ────────────────────────────────────────────────────────────────

// SaveServer records a server, or updates what is known about one.
//
// last_seen is what makes the rest of this honest. A server that has stopped
// reporting is not a server with plenty of free capacity; it is a server nobody
// knows anything about, and placement treats it as unusable rather than empty.
func (s *Store) SaveServer(ctx context.Context, srv placement.Server) error {
	if srv.ID == "" {
		return fmt.Errorf("store: save server: id is required")
	}
	if srv.Capacity < 0 {
		return fmt.Errorf("store: save server %q: capacity cannot be negative", srv.ID)
	}
	// A nil slice would be stored as NULL, which the column refuses.
	images := srv.Images
	if images == nil {
		images = []string{}
	}
	_, err := s.pool.Exec(ctx, `
		insert into servers (id, region, capacity, memory_free_mb, draining, last_seen, images,
		                     mem_total_mb, mem_available_mb, cpu_count, load1, load5, host_seen_at)
		values ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)
		on conflict (id) do update
		   set region = excluded.region,
		       capacity = excluded.capacity,
		       memory_free_mb = excluded.memory_free_mb,
		       draining = excluded.draining,
		       last_seen = excluded.last_seen,
		       images = excluded.images,
		       mem_total_mb = excluded.mem_total_mb,
		       mem_available_mb = excluded.mem_available_mb,
		       cpu_count = excluded.cpu_count,
		       load1 = excluded.load1,
		       load5 = excluded.load5,
		       host_seen_at = excluded.host_seen_at`,
		string(srv.ID), srv.Region, srv.Capacity, srv.MemoryFreeMB,
		srv.Draining, nullTime(srv.LastSeen), images,
		hostArg(srv.HostKnown, srv.MemTotalMB), hostArg(srv.HostKnown, srv.MemAvailableMB),
		hostArg(srv.HostKnown, srv.CPUCount), hostArg(srv.HostKnown, srv.Load1), hostArg(srv.HostKnown, srv.Load5),
		hostArg(srv.HostKnown, srv.LastSeen))
	return wrap("save server", err)
}

// Servers lists the fleet with each machine's occupied slot count.
//
// Used is counted here rather than kept as a column, because a counter that is
// incremented by the service is a counter that drifts the first time a process
// dies between starting an instance and bumping it. The tables already know;
// asking them is cheap and cannot be wrong.
//
// Two things occupy a slot, and both are counted: instances that are not
// removed, and purchases still being provisioned. The second is easy to forget
// because the instance row is only written when a purchase completes — but
// between asking a server for a container and the answer coming back, that
// server is doing the work. A count that ignored it would have placement keep
// choosing the same machine for a burst of purchases and overcommit it, with
// every one of them failing at the same time a minute later.
// hostArg is v when the agent reported host facts and NULL otherwise, so an
// old agent (or an older heartbeat) reads back as unknown, never as zero.
func hostArg(known bool, v any) any {
	if !known {
		return nil
	}
	if t, ok := v.(time.Time); ok {
		return nullTime(t)
	}
	return v
}

func (s *Store) Servers(ctx context.Context) ([]placement.Server, error) {
	rows, err := s.pool.Query(ctx, `
		select s.id, s.region, coalesce(s.capacity_override, s.capacity), s.capacity, s.placement_role, s.memory_free_mb, (s.draining or s.placement_paused or s.placement_role = 'backup'), s.placement_paused, s.last_seen, s.images,
		       coalesce(live.used, 0) + coalesce(pending.used, 0),
		       s.capacity_override, s.mem_total_mb, s.mem_available_mb, s.cpu_count, s.load1, s.load5, s.host_seen_at,
		       s.tags, not s.accept_untagged
		  from servers s
		  left join lateral (
		      select count(*) as used
		        from instances i
		       where i.server_id = s.id and i.desired <> 'removed'
		  ) live on true
		  left join lateral (
		      select count(*) as used
		        from purchases p
		       where p.server_id = s.id and p.state = 'provisioning'
		  ) pending on true
		 order by s.id`)
	if err != nil {
		return nil, wrap("list servers", err)
	}
	defer rows.Close()

	var out []placement.Server
	for rows.Next() {
		var (
			srv      placement.Server
			lastSeen *time.Time

			memTotal, memAvail *int64
			cpus               *int32
			l1, l5             *float64
			hostAt             *time.Time
		)
		if err := rows.Scan(&srv.ID, &srv.Region, &srv.Capacity, &srv.AgentCapacity, &srv.Role, &srv.MemoryFreeMB,
			&srv.Draining, &srv.PlacementPaused, &lastSeen, &srv.Images, &srv.Used,
			&srv.CapacityOverride, &memTotal, &memAvail, &cpus, &l1, &l5, &hostAt, &srv.Tags, &srv.RefuseUntagged); err != nil {
			return nil, wrap("list servers", err)
		}
		srv.LastSeen = timeOrZero(lastSeen)
		if memTotal != nil && cpus != nil && *memTotal > 0 && *cpus > 0 {
			srv.HostKnown = true
			srv.MemTotalMB, srv.CPUCount, srv.HostSeenAt = *memTotal, int(*cpus), timeOrZero(hostAt)
			if memAvail != nil {
				srv.MemAvailableMB = *memAvail
			}
			if l1 != nil {
				srv.Load1 = *l1
			}
			if l5 != nil {
				srv.Load5 = *l5
			}
		}
		out = append(out, srv)
	}
	return out, wrap("list servers", rows.Err())
}

// ── instances ──────────────────────────────────────────────────────────────

const instanceColumns = `id, subscription_id, product_id, version_id,
	coalesce(server_id, ''), desired, observed, observed_at, coalesce(failure_reason, ''),
	created_at, updated_at, title, username, free, platform_slots, admin_url, public_upstream`

func scanInstance(row pgx.Row) (instance.Instance, error) {
	var (
		i          instance.Instance
		observedAt *time.Time
	)
	if err := row.Scan(&i.ID, &i.Subscription, &i.Product, &i.Version, &i.Server,
		&i.Desired, &i.Observed, &observedAt, &i.FailureReason,
		&i.CreatedAt, &i.UpdatedAt, &i.Title, &i.Username, &i.Free, &i.PlatformSlots, &i.AdminURL, &i.PublicUpstream); err != nil {
		return instance.Instance{}, err
	}
	i.ObservedAt = timeOrZero(observedAt)
	return i, nil
}

func insertInstance(ctx context.Context, tx pgx.Tx, i instance.Instance) error {
	_, err := tx.Exec(ctx, `
		insert into instances (id, subscription_id, product_id, version_id, server_id,
		                       desired, observed, observed_at, failure_reason,
		                       created_at, updated_at, title, username, free, platform_slots, admin_url, public_upstream)
		values ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $10, $11, $12, $13, $14, $15, $16)`,
		string(i.ID), string(i.Subscription), string(i.Product), string(i.Version),
		nullable(string(i.Server)), string(i.Desired), string(i.Observed),
		nullTime(i.ObservedAt), nullable(i.FailureReason), i.CreatedAt,
		i.Title, i.Username, i.Free, i.PlatformSlots, i.AdminURL, i.PublicUpstream)
	return wrap("insert instance", err)
}

// SetPlatformSlots changes how many platform buttons an instance carries,
// zero included. A new free instance starts with one (saga); this is the
// operator's later word.
func (s *Store) SetPlatformSlots(ctx context.Context, id instance.ID, n int) (instance.Instance, error) {
	if n < 0 || n > 10 {
		return instance.Instance{}, fmt.Errorf("store: platform slots must be 0 to 10: %w", ErrInvalid)
	}
	i, err := scanInstance(s.pool.QueryRow(ctx, `
		update instances set platform_slots = $2 where id = $1
		returning `+instanceColumns, string(id), n))
	if err != nil {
		return instance.Instance{}, wrap("set platform slots", err)
	}
	return i, nil
}

// SetAdminURL records where an instance's panel listens, from a report.
func (s *Store) SetAdminURL(ctx context.Context, id instance.ID, url string) error {
	_, err := s.pool.Exec(ctx, `update instances set admin_url = $2 where id = $1`, string(id), url)
	return wrap("set admin url", err)
}

// SetPublicUpstream records where an instance's public surface listens, from a
// report, exactly as SetAdminURL does for the panel.
func (s *Store) SetPublicUpstream(ctx context.Context, id instance.ID, upstream string) error {
	_, err := s.pool.Exec(ctx, `update instances set public_upstream = $2 where id = $1`, string(id), upstream)
	return wrap("set public upstream", err)
}

// Instance reads one.
func (s *Store) Instance(ctx context.Context, id instance.ID) (instance.Instance, error) {
	i, err := scanInstance(s.pool.QueryRow(ctx,
		`select `+instanceColumns+` from instances where id = $1`, string(id)))
	if err != nil {
		return instance.Instance{}, wrap("read instance", err)
	}
	return i, nil
}

// InstanceFor reads the live instance serving a subscription.
func (s *Store) InstanceFor(ctx context.Context, sub subscription.ID) (instance.Instance, bool, error) {
	i, err := scanInstance(s.pool.QueryRow(ctx,
		`select `+instanceColumns+` from instances
		  where subscription_id = $1 and desired <> 'removed'`, string(sub)))
	if err == pgx.ErrNoRows {
		return instance.Instance{}, false, nil
	}
	if err != nil {
		return instance.Instance{}, false, wrap("read instance for subscription", err)
	}
	return i, true, nil
}

// Want records what creator wants an instance to be doing.
//
// Desired and observed are written by different callers for different reasons —
// one is a decision, the other is news — so they are never written together.
// Folding them into a single Save would let a report overwrite a decision that
// arrived while it was in flight.
func (s *Store) Want(ctx context.Context, id instance.ID, d instance.Desired, at time.Time) (instance.Instance, error) {
	var i instance.Instance
	err := s.inTx(ctx, func(tx pgx.Tx) error {
		var err error
		i, err = scanInstance(tx.QueryRow(ctx, `
			update instances set desired = $2 where id = $1
			returning `+instanceColumns, string(id), string(d)))
		if err != nil {
			return wrap("set desired state", err)
		}
		return nil
	})
	if err != nil {
		return instance.Instance{}, err
	}
	return i, nil
}

// Report records what an instance is observed to be doing.
//
// A report older than the one already stored is dropped rather than written.
// Reports travel over a network and arrive out of order; without this guard a
// delayed "provisioning" landing after "running" would make a healthy instance
// look stuck, and a reconciler would act on it.
//
// The guard is in the WHERE clause rather than in Go because two reports can be
// applied concurrently, and a read-then-write would let the older one win by
// arriving second.
func (s *Store) Report(ctx context.Context, id instance.ID, o instance.Observed, reason string, at time.Time) (instance.Instance, bool, error) {
	if at.IsZero() {
		return instance.Instance{}, false, fmt.Errorf("store: report on instance %q: a report needs a time", id)
	}
	if o == instance.ObservedUnknown {
		// The schema ties observed='unknown' to observed_at is null. "I have
		// heard nothing" is the absence of a report, not a report.
		return instance.Instance{}, false, fmt.Errorf(
			"store: report on instance %q: unknown is not something that can be observed", id)
	}
	i, err := scanInstance(s.pool.QueryRow(ctx, `
		update instances
		   set observed = $2, observed_at = $3, failure_reason = $4
		 where id = $1 and (observed_at is null or observed_at <= $3)
		returning `+instanceColumns,
		string(id), string(o), at, nullable(reason)))
	if err == pgx.ErrNoRows {
		// Either the instance is gone or this report is stale. Tell them apart,
		// because one is a bug and the other is Tuesday: a report for an
		// instance nobody knows about means creator and the provisioner
		// disagree about what exists, which nothing else will notice.
		var exists bool
		switch err := s.pool.QueryRow(ctx,
			`select true from instances where id = $1`, string(id)).Scan(&exists); {
		case err == pgx.ErrNoRows:
			return instance.Instance{}, false, wrap("report on instance", pgx.ErrNoRows)
		case err != nil:
			return instance.Instance{}, false, wrap("report on instance", err)
		}
		return instance.Instance{}, false, nil
	}
	if err != nil {
		return instance.Instance{}, false, wrap("report on instance", err)
	}
	return i, true, nil
}

// Unhealthy lists instances whose observed state does not match what creator
// wants, or that have not been heard from within maxAge.
//
// This is the reconciler's input. Silence is included deliberately: an instance
// nobody has heard from is not a running instance, and treating it as one is
// how a dead container keeps being billed.
func (s *Store) Unhealthy(ctx context.Context, now time.Time, maxAge time.Duration, limit int) ([]instance.Instance, error) {
	if limit <= 0 {
		limit = 100
	}
	rows, err := s.pool.Query(ctx, `
		select `+instanceColumns+` from instances
		 where desired <> 'removed'
		   and (
		        observed = 'unknown'
		     or observed = 'failed'
		     or (desired = 'running' and observed <> 'running')
		     or (desired = 'stopped' and observed = 'running')
		     or observed_at < $1
		   )
		 order by updated_at
		 limit $2`, now.Add(-maxAge), limit)
	if err != nil {
		return nil, wrap("list unhealthy instances", err)
	}
	defer rows.Close()

	var out []instance.Instance
	for rows.Next() {
		i, err := scanInstance(rows)
		if err != nil {
			return nil, wrap("list unhealthy instances", err)
		}
		out = append(out, i)
	}
	return out, wrap("list unhealthy instances", rows.Err())
}

// Utilisation reports how much of the usable fleet is in use, counting only
// machines something could actually be placed on.
func (s *Store) Utilisation(ctx context.Context, maxSilence time.Duration) (used, capacity int64, err error) {
	err = s.pool.QueryRow(ctx, `select used, capacity from fleet_utilisation($1)`, maxSilence).
		Scan(&used, &capacity)
	if err != nil {
		return 0, 0, wrap("read utilisation", err)
	}
	return used, capacity, nil
}

// SetServerPolicy records operator overrides independently of heartbeat state.
//
// The operator's capacity is the real limit: it is no longer clamped to the
// agent's reported capacity. The agent's CAPACITY is a technical ceiling that
// agentd enforces itself when asked to provision (and refuses on real
// available memory), so a number above it is harmless here — the agent says
// no — and a number below it simply wins.
func (s *Store) SetServerPolicy(ctx context.Context, id, operator string, paused *bool, capacity *int, role *string, reason string) error {
	var exists, permitted bool
	err := s.pool.QueryRow(ctx, `
		with target as materialized (
			select id, capacity from servers where id = $1 for update
		), changed as (
			update servers s
			set placement_paused = coalesce($2::boolean, placement_paused),
			    capacity_override = coalesce($3::integer, capacity_override),
			    placement_role = coalesce($4::text, placement_role)
			from target
			where s.id = target.id
			  and (placement_paused, capacity_override, placement_role) is distinct from
			      (coalesce($2::boolean, placement_paused), coalesce($3::integer, capacity_override), coalesce($4::text, placement_role))
			returning s.id, s.placement_paused, s.capacity_override, s.placement_role
		), recorded as (
			insert into server_placement_audit (server_id, operator_id, paused, reason, capacity_override, placement_role)
			select id, $5, placement_paused, $6, capacity_override, placement_role from changed
		)
		select exists(select 1 from target), true`,
		id, paused, capacity, role, operator, reason).Scan(&exists, &permitted)
	if err != nil {
		return wrap("set server policy", err)
	}
	if !exists {
		return ErrNotFound
	}
	if !permitted {
		return fmt.Errorf("capacity exceeds the agent limit: %w", ErrInvalid)
	}
	return nil
}
