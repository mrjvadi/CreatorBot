package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mrjvadi/creator/internal/domains"
)

// Unnamed lists live instances of these products without a default host under
// botsDomain; see domains.Backfiller.
func (s *Store) Unnamed(ctx context.Context, products domains.Products, botsDomain string, limit int) ([]domains.Unnamed, error) {
	rows, err := s.pool.Query(ctx, `
		select i.id,
		       coalesce((select p.id from purchases p where p.instance_id = i.id order by p.created_at, p.id limit 1), i.id)
		  from instances i
		  join products pr on pr.id = i.product_id and pr.slug = any($2)
		 where i.desired <> 'removed'
		   and not exists (select 1 from instance_domains d where d.instance_id = i.id and d.kind = 'default'
		                      and right(d.host, length($3) + 1) = '.' || $3)
		 order by i.created_at, i.id
		 limit $1`, limit, []string(products), botsDomain)
	if err != nil {
		return nil, wrap("list instances without a default host", err)
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByPos[domains.Unnamed])
	return out, wrap("list instances without a default host", err)
}

// AddDefault records an instance's default host after the fact; see
// domains.Backfiller. The host starts neither canonical nor preferred: the
// recompute makes it so unless the owner already chose their own, and bumps
// the reconfigure sequence when the bot's address changes.
func (s *Store) AddDefault(ctx context.Context, instanceID, host string, at time.Time) error {
	return s.inTx(ctx, func(tx pgx.Tx) error {
		var locked string
		if err := tx.QueryRow(ctx, `select id from instances where id = $1 for update`, instanceID).Scan(&locked); err != nil {
			return domainErr("lock instance", err)
		}
		// A default host under another domain moves; the old name stops
		// working, which is what changing the domain means.
		var canonical bool
		err := tx.QueryRow(ctx, `
			update instance_domains set host = $1, updated_at = $3
			 where instance_id = $2 and kind = 'default' and host <> $1
			returning canonical`, host, instanceID, at).Scan(&canonical)
		if err == nil {
			if canonical {
				_, err = tx.Exec(ctx, `update instances set reconfigure_seq = reconfigure_seq + 1 where id = $1`, instanceID)
			}
			return wrap("move default domain", err)
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return wrap("move default domain", err)
		}
		tag, err := tx.Exec(ctx, `
			insert into instance_domains (host, instance_id, kind, state, confirmed_at, verified_at,
			                              activated_at, checked_at, created_at, updated_at)
			select $1, $2, 'default', 'active', $3, $3, $3, $3, $3, $3
			  from instances i
			 where i.id = $2 and i.desired <> 'removed'
			   and not exists (select 1 from instance_domains d where d.instance_id = $2 and d.kind = 'default')`,
			host, instanceID, at)
		if err != nil || tag.RowsAffected() == 0 {
			return wrap("insert default domain", err)
		}
		_, err = recomputeCanonical(ctx, tx, instanceID)
		return err
	})
}
