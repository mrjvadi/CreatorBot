package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	aiv1 "github.com/mrjvadi/platform-contracts/ai/v1"
)

// Use is one instance's charged use.
type Use struct {
	Calls, Price  int64
	Input, Output int64
}

// InstanceUse sums the charges of one instance to one payer since a day.
func (s *Store) InstanceUse(ctx context.Context, instance, payer string, since time.Time) (Use, error) {
	var u Use
	err := s.pool.QueryRow(ctx, `select count(*), coalesce(sum(price),0)::bigint, coalesce(sum(input_tokens),0)::bigint,
		coalesce(sum(output_tokens),0)::bigint from ledger
		where payer = $2 and instance = $1 and day >= $3 and kind = 'charge'`, instance, payer, day(since)).
		Scan(&u.Calls, &u.Price, &u.Input, &u.Output)
	return u, wrap("instance use", err)
}

// PayerDay is what the payer is charged and reserved for on a day.
func (s *Store) PayerDay(ctx context.Context, payer string, at time.Time) (int64, error) {
	var v int64
	err := s.pool.QueryRow(ctx, `select coalesce((select price from payer_day where payer = $1 and day = $2), 0)`,
		payer, day(at)).Scan(&v)
	return v, wrap("payer day", err)
}

// Customers lists charged use by payer since a day, largest first.
func (s *Store) Customers(ctx context.Context, since time.Time, limit int) ([]aiv1.CustomerUsage, error) {
	rows, err := s.pool.Query(ctx, `select payer, count(*), sum(price)::bigint, sum(cost_nusd)::bigint,
		sum(input_tokens)::bigint, sum(output_tokens)::bigint from ledger
		where day >= $1 and kind = 'charge' group by payer order by 3 desc, payer limit $2`, day(since), limit)
	if err != nil {
		return nil, wrap("customers", err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (aiv1.CustomerUsage, error) {
		var c aiv1.CustomerUsage
		err := r.Scan(&c.Payer, &c.Calls, &c.PriceNano, &c.CostNanoUSD, &c.Usage.InputTokens, &c.Usage.OutputTokens)
		return c, err
	})
	if out == nil {
		out = []aiv1.CustomerUsage{}
	}
	return out, wrap("customers", err)
}

// Lost is the upstream spend the platform bore since a day.
func (s *Store) Lost(ctx context.Context, since time.Time) (calls, costNanoUSD int64, err error) {
	err = s.pool.QueryRow(ctx, `select count(*), coalesce(sum(cost_nusd),0)::bigint from ledger
		where day >= $1 and kind = 'lost'`, day(since)).Scan(&calls, &costNanoUSD)
	return calls, costNanoUSD, wrap("lost", err)
}

// Mismatches counts holds whose used or captured amount differs from the sum of
// their ledger rows.
func (s *Store) Mismatches(ctx context.Context) (int64, error) {
	var n int64
	err := s.pool.QueryRow(ctx, `select count(*) from holds h
		left join (select hold_id, sum(price) as total from ledger group by hold_id) l on l.hold_id = h.id
		where h.used <> coalesce(l.total, 0) or (h.state = 'closed' and h.captured <> coalesce(l.total, 0))`).Scan(&n)
	return n, wrap("mismatches", err)
}
