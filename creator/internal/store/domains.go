package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/mrjvadi/creator/internal/domains"
)

// The hosts an instance answers on (migrations/0007_domains.sql). Every write
// that can change which host is canonical does it in the same transaction as
// the change itself and bumps the instance's reconfigure sequence there, so a
// crash can lose neither the flag nor the duty to tell the agent.

const domainColumns = `host, instance_id, kind, state, txt_value, canonical, preferred, failure,
	checked_at, confirmed_at, verified_at, activated_at, dangling_since, created_at, updated_at`

func scanDomain(row pgx.Row) (domains.Domain, error) {
	var (
		d                                                 domains.Domain
		checked, confirmed, verified, activated, dangling *time.Time
	)
	if err := row.Scan(&d.Host, &d.Instance, &d.Kind, &d.State, &d.TXTValue, &d.Canonical, &d.Preferred, &d.Failure,
		&checked, &confirmed, &verified, &activated, &dangling, &d.CreatedAt, &d.UpdatedAt); err != nil {
		return domains.Domain{}, err
	}
	d.CheckedAt, d.ConfirmedAt = timeOrZero(checked), timeOrZero(confirmed)
	d.VerifiedAt, d.ActivatedAt = timeOrZero(verified), timeOrZero(activated)
	d.DanglingSince = timeOrZero(dangling)
	return d, nil
}

func domainErr(op string, err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("store: %s: %w", op, domains.ErrNotFound)
	}
	return wrap(op, err)
}

// insertDefaultDomain records an instance's default host: active, canonical
// and preferred (a new instance has chosen nothing else), born when the
// instance was.
func insertDefaultDomain(ctx context.Context, tx pgx.Tx, instanceID, host string, at time.Time) error {
	_, err := tx.Exec(ctx, `
		insert into instance_domains (host, instance_id, kind, state, canonical, preferred,
		                              confirmed_at, verified_at, activated_at, checked_at, created_at, updated_at)
		values ($1, $2, 'default', 'active', true, true, $3, $3, $3, $3, $3, $3)`,
		host, instanceID, at)
	return wrap("insert default domain", err)
}

// Domain reads the non-removed row for a host.
func (s *Store) Domain(ctx context.Context, host string) (domains.Domain, error) {
	d, err := scanDomain(s.pool.QueryRow(ctx,
		`select `+domainColumns+` from instance_domains where host = $1 and state <> 'removed'`, host))
	return d, domainErr("read domain", err)
}

// Domains lists an instance's non-removed hosts, the default first.
func (s *Store) Domains(ctx context.Context, instanceID string) ([]domains.Domain, error) {
	rows, err := s.pool.Query(ctx, `
		select `+domainColumns+` from instance_domains
		 where instance_id = $1 and state <> 'removed'
		 order by kind = 'default' desc, id`, instanceID)
	if err != nil {
		return nil, wrap("list domains", err)
	}
	defer rows.Close()
	out := []domains.Domain{}
	for rows.Next() {
		d, err := scanDomain(rows)
		if err != nil {
			return nil, wrap("list domains", err)
		}
		out = append(out, d)
	}
	return out, wrap("list domains", rows.Err())
}

// ProductSlug is the slug of an instance's product; see domains.Store.
func (s *Store) ProductSlug(ctx context.Context, instance string) (string, error) {
	var slug string
	err := s.pool.QueryRow(ctx, `select pr.slug from instances i join products pr on pr.id = i.product_id
		 where i.id = $1`, instance).Scan(&slug)
	return slug, domainErr("product of instance", err)
}

// planDomainLimit is the custom-domain limit of the instance's current plan
// (the plan of its subscription); def when the plan sets none.
func planDomainLimit(ctx context.Context, tx pgx.Tx, instanceID string, def int) (int, error) {
	var limit int
	err := tx.QueryRow(ctx, `
		select coalesce(p.max_domains, $2)
		  from instances i
		  join subscriptions s on s.id = i.subscription_id
		  join plans p on p.id = s.plan_id
		 where i.id = $1`, instanceID, def).Scan(&limit)
	return limit, domainErr("read plan domain limit", err)
}

// Quota reads the instance's custom-domain limit and how many it holds.
func (s *Store) Quota(ctx context.Context, instanceID string, def int) (int, int, error) {
	var limit, used int
	err := s.pool.QueryRow(ctx, `
		select coalesce((select p.max_domains
		                   from instances i
		                   join subscriptions s on s.id = i.subscription_id
		                   join plans p on p.id = s.plan_id
		                  where i.id = $1), $2),
		       (select count(*) from instance_domains
		         where instance_id = $1 and kind = 'custom' and state <> 'removed')`,
		instanceID, def).Scan(&limit, &used)
	return limit, used, wrap("read domain quota", err)
}

// AddCustom inserts a pending custom host. The instance row is locked first,
// so two concurrent adds cannot both pass the cap. The cap is the limit of the
// instance's current plan; a lowered limit does not touch existing hosts, it
// only refuses new ones.
func (s *Store) AddCustom(ctx context.Context, instanceID, host, token string, def int, at time.Time) (domains.Domain, error) {
	var out domains.Domain
	err := s.inTx(ctx, func(tx pgx.Tx) error {
		var locked string
		if err := tx.QueryRow(ctx, `select id from instances where id = $1 for update`, instanceID).Scan(&locked); err != nil {
			return domainErr("lock instance", err)
		}
		max, err := planDomainLimit(ctx, tx, instanceID, def)
		if err != nil {
			return err
		}
		if max == 0 {
			return domains.ErrPlanNoDomains
		}
		var n int
		if err := tx.QueryRow(ctx,
			`select count(*) from instance_domains where instance_id = $1 and kind = 'custom' and state <> 'removed'`,
			instanceID).Scan(&n); err != nil {
			return wrap("count domains", err)
		}
		if n >= max {
			return domains.ErrLimit
		}
		d, err := scanDomain(tx.QueryRow(ctx, `
			insert into instance_domains (host, instance_id, kind, state, txt_value, created_at, updated_at)
			values ($1, $2, 'custom', 'pending', $3, $4, $4)
			returning `+domainColumns, host, instanceID, token, at))
		if err != nil {
			var pg *pgconn.PgError
			if errors.As(err, &pg) && pg.Code == "23505" {
				return domains.ErrTaken
			}
			return wrap("insert domain", err)
		}
		out = d
		return nil
	})
	return out, err
}

// Apply writes a check's outcome; see domains.Store.
func (s *Store) Apply(ctx context.Context, host, from string, u domains.Update, at time.Time) (domains.Domain, bool, error) {
	var (
		out     domains.Domain
		changed bool
	)
	err := s.inTx(ctx, func(tx pgx.Tx) error {
		// Lock the instance before touching its domains, so two changes to one
		// instance's hosts are applied one after the other and the canonical
		// host is computed from a settled picture.
		var instanceID string
		if err := tx.QueryRow(ctx,
			`select instance_id from instance_domains where host = $1 and state <> 'removed'`, host).Scan(&instanceID); err != nil {
			return domainErr("read domain", err)
		}
		if _, err := tx.Exec(ctx, `select 1 from instances where id = $1 for update`, instanceID); err != nil {
			return wrap("lock instance", err)
		}
		d, err := scanDomain(tx.QueryRow(ctx, `
			update instance_domains
			   set state = $3::text,
			       failure = $4,
			       checked_at = $5,
			       confirmed_at = case when $6 then $5 else confirmed_at end,
			       verified_at = case when $7 then $5 else verified_at end,
			       activated_at = case when $8 then $5 else activated_at end,
			       dangling_since = case when $3::text = 'dangling'
			                             then coalesce(case when $9 then $5 end, dangling_since)
			                        end,
			       canonical = canonical and $3::text = 'active',
			       preferred = preferred and $3::text <> 'removed'
			 where host = $1 and state = $2::text and state <> 'removed'
			returning `+domainColumns,
			host, from, u.State, u.Failure, at, u.Confirmed, u.SetVerified, u.SetActivated, u.SetDangling))
		if err != nil {
			return domainErr("apply domain check", err)
		}
		changed, err = recomputeCanonical(ctx, tx, instanceID)
		if err != nil {
			return err
		}
		// Read the row back after the canonical flag may have moved. The
		// newest row of that host is the one just written (older ones are
		// removed history).
		out, err = scanDomain(tx.QueryRow(ctx, `
			select `+domainColumns+` from instance_domains
			 where host = $1 and instance_id = $2 order by id desc limit 1`, d.Host, instanceID))
		return domainErr("read domain", err)
	})
	if err != nil {
		return domains.Domain{}, false, err
	}
	return out, changed, nil
}

// SetPreferred makes an active host the owner's main address; see
// domains.Store.
func (s *Store) SetPreferred(ctx context.Context, instanceID, host string, at time.Time) (domains.Domain, bool, error) {
	var (
		out     domains.Domain
		changed bool
	)
	err := s.inTx(ctx, func(tx pgx.Tx) error {
		var locked string
		if err := tx.QueryRow(ctx, `select id from instances where id = $1 for update`, instanceID).Scan(&locked); err != nil {
			return domainErr("lock instance", err)
		}
		var state string
		if err := tx.QueryRow(ctx,
			`select state from instance_domains where host = $1 and instance_id = $2 and state <> 'removed'`,
			host, instanceID).Scan(&state); err != nil {
			return domainErr("read domain", err)
		}
		if state != domains.StateActive {
			return domains.ErrNotActive
		}
		// Clear first: the unique index is checked per statement.
		if _, err := tx.Exec(ctx,
			`update instance_domains set preferred = false where instance_id = $1 and preferred and host <> $2`,
			instanceID, host); err != nil {
			return wrap("clear preferred host", err)
		}
		if _, err := tx.Exec(ctx,
			`update instance_domains set preferred = true where instance_id = $1 and host = $2 and state = 'active'`,
			instanceID, host); err != nil {
			return wrap("set preferred host", err)
		}
		var err error
		if changed, err = recomputeCanonical(ctx, tx, instanceID); err != nil {
			return err
		}
		out, err = scanDomain(tx.QueryRow(ctx, `
			select `+domainColumns+` from instance_domains
			 where host = $1 and instance_id = $2 and state <> 'removed'`, host, instanceID))
		return domainErr("read domain", err)
	})
	if err != nil {
		return domains.Domain{}, false, err
	}
	return out, changed, nil
}

// recomputeCanonical sets the instance's canonical host to its preferred host
// while that is active, else its default, and bumps the reconfigure sequence
// when that is not what it was. An instance with no preferred host (the
// preferred one was just removed) goes back to preferring its default. The
// caller holds the instance lock.
func recomputeCanonical(ctx context.Context, tx pgx.Tx, instanceID string) (bool, error) {
	if _, err := tx.Exec(ctx, `
		update instance_domains d set preferred = true
		 where d.instance_id = $1 and d.kind = 'default'
		   and not exists (select 1 from instance_domains p where p.instance_id = $1 and p.preferred)`,
		instanceID); err != nil {
		return false, wrap("restore preferred default", err)
	}
	want := ""
	err := tx.QueryRow(ctx, `
		select host from instance_domains
		 where instance_id = $1 and preferred and state = 'active'`, instanceID).Scan(&want)
	if errors.Is(err, pgx.ErrNoRows) {
		err = tx.QueryRow(ctx, `
			select host from instance_domains
			 where instance_id = $1 and kind = 'default' and state = 'active'`, instanceID).Scan(&want)
		if errors.Is(err, pgx.ErrNoRows) {
			want, err = "", nil
		}
	}
	if err != nil {
		return false, wrap("choose canonical host", err)
	}
	cur := ""
	if err := tx.QueryRow(ctx,
		`select coalesce((select host from instance_domains where instance_id = $1 and canonical), '')`,
		instanceID).Scan(&cur); err != nil {
		return false, wrap("read canonical host", err)
	}
	if cur == want {
		return false, nil
	}
	if _, err := tx.Exec(ctx, `update instance_domains set canonical = false where instance_id = $1 and canonical`, instanceID); err != nil {
		return false, wrap("clear canonical host", err)
	}
	if want != "" {
		if _, err := tx.Exec(ctx,
			`update instance_domains set canonical = true where instance_id = $1 and host = $2 and state = 'active'`,
			instanceID, want); err != nil {
			return false, wrap("set canonical host", err)
		}
	}
	if _, err := tx.Exec(ctx, `update instances set reconfigure_seq = reconfigure_seq + 1 where id = $1`, instanceID); err != nil {
		return false, wrap("bump reconfigure sequence", err)
	}
	return true, nil
}

// Due lists custom hosts to re-check.
func (s *Store) Due(ctx context.Context, activeBefore, otherBefore time.Time, limit int) ([]domains.Domain, error) {
	if limit <= 0 {
		limit = 100
	}
	// An active host is due when its last confirmation is old; it is tried no
	// more often than the other states are, so an unreachable resolver does
	// not make every active host due on every pass.
	rows, err := s.pool.Query(ctx, `
		select `+domainColumns+` from instance_domains
		 where kind = 'custom' and state <> 'removed'
		   and coalesce(checked_at, '-infinity') <= $2
		   and (state <> 'active' or coalesce(confirmed_at, '-infinity') <= $1)
		 order by coalesce(checked_at, '-infinity'), id
		 limit $3`, activeBefore, otherBefore, limit)
	if err != nil {
		return nil, wrap("list due domains", err)
	}
	defer rows.Close()
	out := []domains.Domain{}
	for rows.Next() {
		d, err := scanDomain(rows)
		if err != nil {
			return nil, wrap("list due domains", err)
		}
		out = append(out, d)
	}
	return out, wrap("list due domains", rows.Err())
}

// EndForRemovedInstances removes the custom hosts of instances that are gone.
func (s *Store) EndForRemovedInstances(ctx context.Context, at time.Time) (int, error) {
	tag, err := s.pool.Exec(ctx, `
		update instance_domains
		   set state = 'removed', canonical = false, preferred = false, dangling_since = null,
		       failure = $1, checked_at = $2
		 where kind = 'custom' and state <> 'removed'
		   and instance_id in (select id from instances where desired = 'removed')`,
		domains.Failure(domains.FailInstanceGone, ""), at)
	if err != nil {
		return 0, wrap("end domains of removed instances", err)
	}
	return int(tag.RowsAffected()), nil
}

// Routed reads a host with the live instance behind it. A removed instance and
// a lapsed subscription (grace over) are both "not found": the edge must stop
// serving a bot nobody pays for, even in the minutes before the reconciler
// removes it.
func (s *Store) Routed(ctx context.Context, host string, now time.Time) (domains.Routed, error) {
	var (
		r                                                 domains.Routed
		checked, confirmed, verified, activated, dangling *time.Time
	)
	err := s.pool.QueryRow(ctx, `
		select d.host, d.instance_id, d.kind, d.state, d.txt_value, d.canonical, d.preferred, d.failure,
		       d.checked_at, d.confirmed_at, d.verified_at, d.activated_at, d.dangling_since,
		       d.created_at, d.updated_at,
		       coalesce(i.server_id, ''), i.public_upstream,
		       coalesce((select c.host from instance_domains c where c.instance_id = i.id and c.canonical), ''),
		       pr.slug
		  from instance_domains d
		  join instances i on i.id = d.instance_id
		  join products pr on pr.id = i.product_id
		  join subscriptions s on s.id = i.subscription_id
		 where d.host = $1 and d.state <> 'removed'
		   and i.desired <> 'removed' and s.grace_until >= $2`, host, now).
		Scan(&r.Host, &r.Instance, &r.Kind, &r.State, &r.TXTValue, &r.Canonical, &r.Preferred, &r.Failure,
			&checked, &confirmed, &verified, &activated, &dangling, &r.CreatedAt, &r.UpdatedAt,
			&r.Server, &r.Upstream, &r.CanonicalHost, &r.Product)
	if err != nil {
		return domains.Routed{}, domainErr("route host", err)
	}
	r.CheckedAt, r.ConfirmedAt = timeOrZero(checked), timeOrZero(confirmed)
	r.VerifiedAt, r.ActivatedAt = timeOrZero(verified), timeOrZero(activated)
	r.DanglingSince = timeOrZero(dangling)
	return r, nil
}

// PendingReconfigures lists running instances whose agent has not been told the
// canonical host. An instance with no public upstream is left out: it has no
// public surface to point anywhere, and the URL it was provisioned with is all
// it will ever need until an upstream is reported.
func (s *Store) PendingReconfigures(ctx context.Context, limit int) ([]domains.Reconfigure, error) {
	if limit <= 0 {
		limit = 100
	}
	rows, err := s.pool.Query(ctx, `
		select i.id, coalesce(i.server_id, ''), i.reconfigure_seq,
		       coalesce((select c.host from instance_domains c where c.instance_id = i.id and c.canonical), '')
		  from instances i
		 where i.reconfigure_seq > i.reconfigure_acked
		   and i.desired = 'running' and i.server_id is not null and i.public_upstream <> ''
		 order by i.updated_at
		 limit $1`, limit)
	if err != nil {
		return nil, wrap("list pending reconfigures", err)
	}
	defer rows.Close()
	var out []domains.Reconfigure
	for rows.Next() {
		var r domains.Reconfigure
		if err := rows.Scan(&r.Instance, &r.Server, &r.Seq, &r.CanonicalHost); err != nil {
			return nil, wrap("list pending reconfigures", err)
		}
		out = append(out, r)
	}
	return out, wrap("list pending reconfigures", rows.Err())
}

// AckReconfigure records that the agent accepted the command for seq. A later
// change (a higher sequence) stays pending.
func (s *Store) AckReconfigure(ctx context.Context, instanceID string, seq int) error {
	_, err := s.pool.Exec(ctx, `
		update instances set reconfigure_acked = greatest(reconfigure_acked, $2)
		 where id = $1 and $2 <= reconfigure_seq`, instanceID, seq)
	return wrap("ack reconfigure", err)
}
