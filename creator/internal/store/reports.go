package store

import (
	"context"
	"fmt"
	"sort"
	"time"

	"github.com/jackc/pgx/v5"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
)

// Reports computes the operator's trend report (creatorv1.Reports) in one
// read-only snapshot. Days are Asia/Tehran calendar days; every time bound is
// a plain `created_at >= ... and created_at < ...` on a day boundary, so the
// scans are bounded by the window (this one and the one before it).
//
// What counts (PACKAGES.md section 5):
//   - purchases/renewals: COMPLETED purchases with package_id is null (a bot
//     created inside a package is a hidden free child; the package order is
//     what was bought), plus COMPLETED package orders;
//   - revenue: the paid ones only, in TON; held, refused, failed and free rows
//     never reach it because the state filter drops them first.
//
// A row is dated by created_at: nothing stamps "completed at" (updated_at moves
// again when a token swap rewrites settings), and Counts uses the same clock.
func (s *Store) Reports(ctx context.Context, now time.Time, days int) (creatorv1.Reports, error) {
	var out creatorv1.Reports
	if days <= 0 || days > 400 {
		return out, fmt.Errorf("store: reports: days %d out of range", days)
	}
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return out, wrap("reports", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var today time.Time
	if err := tx.QueryRow(ctx, `select ($1::timestamptz at time zone 'Asia/Tehran')::date`, now).Scan(&today); err != nil {
		return out, wrap("reports today", err)
	}
	// Calendar arithmetic on dates only (UTC is just a carrier): no zone, no DST.
	from := today.AddDate(0, 0, -(days - 1))
	prevFrom := from.AddDate(0, 0, -days)
	const day = "2006-01-02"

	idx := map[string]int{}
	daily := make([]creatorv1.ReportDay, 0, 2*days)
	for d := prevFrom; !d.After(today); d = d.AddDate(0, 0, 1) {
		idx[d.Format(day)] = len(daily)
		daily = append(daily, creatorv1.ReportDay{Day: d.Format(day)})
	}
	at := func(d time.Time) *creatorv1.ReportDay { return &daily[idx[d.Format(day)]] }

	// Bounds as timestamptz at Tehran midnight, computed once by Postgres.
	const lo = `($1::date::timestamp at time zone 'Asia/Tehran')`
	const hi = `(($2::date + 1)::timestamp at time zone 'Asia/Tehran')`
	const dayOf = `(created_at at time zone 'Asia/Tehran')::date`

	// Purchases and package orders: the two sources share a shape.
	for _, table := range []string{"purchases", "package_orders"} {
		extra := ""
		if table == "purchases" {
			extra = " and package_id is null"
		}
		rows, err := tx.Query(ctx, `
			select `+dayOf+` as d,
			       count(*) filter (where kind = 'new'),
			       count(*) filter (where kind = 'renewal'),
			       count(*) filter (where not free),
			       coalesce(sum(price_minor) filter (where not free and price_asset = $3), 0)::bigint,
			       count(*) filter (where not free and price_asset <> $3)
			  from `+table+`
			 where state = 'completed'`+extra+` and created_at >= `+lo+` and created_at < `+hi+`
			 group by d`, prevFrom, today, creatorv1.ReportsRevenueAsset)
		if err != nil {
			return out, wrap("reports "+table, err)
		}
		for rows.Next() {
			var d time.Time
			var n, r, paid, other int
			var rev int64
			if err := rows.Scan(&d, &n, &r, &paid, &rev, &other); err != nil {
				rows.Close()
				return out, wrap("reports "+table, err)
			}
			c := at(d)
			c.Purchases += n
			c.Renewals += r
			c.PaidPurchases += paid
			c.RevenueMinor += rev
			c.OtherAssetPurchases += other
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return out, wrap("reports "+table, err)
		}
	}

	// A user is new on the day of their first activity of any kind (the same
	// definition and the same Telegram-user filter as the operator's user list).
	//
	// Bounded: candidates are users with a first-activity timestamp inside the
	// range (range scans, migration 0029); each is then checked for anything
	// earlier through the per-user indexes. last_seen_at is not looked at: a
	// user seen again in the range was first seen earlier and is not new.
	if err := countPerDay(ctx, tx, `
		with cand as (
			select user_id, min(at) as first_at from (
				select user_id, created_at as at from purchases where created_at >= `+lo+` and created_at < `+hi+`
				union all select user_id, started_at from subscriptions where started_at >= `+lo+` and started_at < `+hi+`
				union all select user_id, created_at from topups where created_at >= `+lo+` and created_at < `+hi+`
				union all select user_id, first_seen_at from creatorbot_users where first_seen_at >= `+lo+` and first_seen_at < `+hi+`
			) a where `+telegramUser+` group by user_id
		)
		select (first_at at time zone 'Asia/Tehran')::date, count(*) from cand c
		 where not exists (select 1 from purchases x where x.user_id = c.user_id and x.created_at < `+lo+`)
		   and not exists (select 1 from subscriptions x where x.user_id = c.user_id and x.started_at < `+lo+`)
		   and not exists (select 1 from topups x where x.user_id = c.user_id and x.created_at < `+lo+`)
		   and not exists (select 1 from creatorbot_users x where x.user_id = c.user_id and x.first_seen_at < `+lo+`)
		 group by 1`,
		prevFrom, today, func(d time.Time, n int) { at(d).NewUsers += n }); err != nil {
		return out, wrap("reports new users", err)
	}
	if err := countPerDay(ctx, tx, `
		select `+dayOf+`, count(*) from instances
		 where created_at >= `+lo+` and created_at < `+hi+` group by 1`,
		prevFrom, today, func(d time.Time, n int) { at(d).NewBots += n }); err != nil {
		return out, wrap("reports new bots", err)
	}
	// Ended for good: the term plus grace ran out and nothing renewed it
	// (a renewal moves grace_until forward), and only up to now.
	if err := countPerDay(ctx, tx, `
		select (s.grace_until at time zone 'Asia/Tehran')::date, count(distinct i.id)
		  from subscriptions s join instances i on i.subscription_id = s.id
		 where s.grace_until >= `+lo+` and s.grace_until < least(`+hi+`, $3::timestamptz)
		 group by 1`,
		prevFrom, today, func(d time.Time, n int) { at(d).Ended += n }, now); err != nil {
		return out, wrap("reports ended", err)
	}

	// Window split: the last `days` entries are this window.
	prev, cur := daily[:days], daily[days:]
	out = creatorv1.Reports{
		Days: days, From: from.Format(day), To: today.Format(day),
		PreviousFrom: prevFrom.Format(day), PreviousTo: from.AddDate(0, 0, -1).Format(day),
		RevenueAsset: creatorv1.ReportsRevenueAsset,
		Daily:        cur,
		ByProduct:    []creatorv1.ReportProduct{}, ByPlan: []creatorv1.ReportPlan{},
	}
	for _, d := range prev {
		addCounts(&out.Previous, d.ReportCounts)
	}
	for _, d := range cur {
		addCounts(&out.Totals, d.ReportCounts)
	}

	// By product: sales in this window, and bots running now.
	byProduct := map[string]*creatorv1.ReportProduct{}
	get := func(id, title string) *creatorv1.ReportProduct {
		p := byProduct[id]
		if p == nil {
			p = &creatorv1.ReportProduct{Product: id, Title: title}
			byProduct[id] = p
		}
		return p
	}
	rows, err := tx.Query(ctx, `
		select pl.product_id, pr.title, count(*),
		       coalesce(sum(pu.price_minor) filter (where not pu.free and pu.price_asset = $3), 0)::bigint
		  from purchases pu join plans pl on pl.id = pu.plan_id join products pr on pr.id = pl.product_id
		 where pu.state = 'completed' and pu.package_id is null
		   and pu.created_at >= ($1::date::timestamp at time zone 'Asia/Tehran')
		   and pu.created_at < (($2::date + 1)::timestamp at time zone 'Asia/Tehran')
		 group by pl.product_id, pr.title`, from, today, creatorv1.ReportsRevenueAsset)
	if err != nil {
		return out, wrap("reports by product", err)
	}
	for rows.Next() {
		var id, title string
		var n int
		var rev int64
		if err := rows.Scan(&id, &title, &n, &rev); err != nil {
			rows.Close()
			return out, wrap("reports by product", err)
		}
		p := get(id, title)
		p.Purchases, p.RevenueMinor = n, rev
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return out, wrap("reports by product", err)
	}
	rows, err = tx.Query(ctx, `
		select i.product_id, pr.title, count(*)
		  from instances i join products pr on pr.id = i.product_id
		 where i.desired = 'running' and i.observed = 'running'
		 group by i.product_id, pr.title`)
	if err != nil {
		return out, wrap("reports running", err)
	}
	for rows.Next() {
		var id, title string
		var n int
		if err := rows.Scan(&id, &title, &n); err != nil {
			rows.Close()
			return out, wrap("reports running", err)
		}
		get(id, title).Running = n
		out.ActiveBotsNow += n
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return out, wrap("reports running", err)
	}
	for _, p := range byProduct {
		out.ByProduct = append(out.ByProduct, *p)
	}
	sort.Slice(out.ByProduct, func(i, j int) bool {
		a, b := out.ByProduct[i], out.ByProduct[j]
		if a.RevenueMinor != b.RevenueMinor {
			return a.RevenueMinor > b.RevenueMinor
		}
		if a.Purchases != b.Purchases {
			return a.Purchases > b.Purchases
		}
		return a.Product < b.Product
	})

	// By plan, packages included: top 8 by revenue.
	rows, err = tx.Query(ctx, `
		select kind, plan, title, product, purchases, revenue from (
		  select 'plan' as kind, pl.id as plan, pl.title, pl.product_id as product, count(*) as purchases,
		         coalesce(sum(pu.price_minor) filter (where not pu.free and pu.price_asset = $3), 0)::bigint as revenue
		    from purchases pu join plans pl on pl.id = pu.plan_id
		   where pu.state = 'completed' and pu.package_id is null
		     and pu.created_at >= ($1::date::timestamp at time zone 'Asia/Tehran')
		     and pu.created_at < (($2::date + 1)::timestamp at time zone 'Asia/Tehran')
		   group by pl.id, pl.title, pl.product_id
		  union all
		  select 'package', pp.id, pp.title, '', count(*),
		         coalesce(sum(po.price_minor) filter (where not po.free and po.price_asset = $3), 0)::bigint
		    from package_orders po join package_plans pp on pp.id = po.plan_id
		   where po.state = 'completed'
		     and po.created_at >= ($1::date::timestamp at time zone 'Asia/Tehran')
		     and po.created_at < (($2::date + 1)::timestamp at time zone 'Asia/Tehran')
		   group by pp.id, pp.title
		) x order by revenue desc, purchases desc, kind, plan limit 8`, from, today, creatorv1.ReportsRevenueAsset)
	if err != nil {
		return out, wrap("reports by plan", err)
	}
	for rows.Next() {
		var p creatorv1.ReportPlan
		if err := rows.Scan(&p.Kind, &p.Plan, &p.Title, &p.Product, &p.Purchases, &p.RevenueMinor); err != nil {
			rows.Close()
			return out, wrap("reports by plan", err)
		}
		out.ByPlan = append(out.ByPlan, p)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return out, wrap("reports by plan", err)
	}

	// Paying customers: a live (unexpired) paid plan subscription, or a live
	// paid package. A package bot's own subscription is on a free hidden plan,
	// so it is not one; the package is.
	if err := tx.QueryRow(ctx, `
		select count(distinct user_id) from (
		  select s.user_id from subscriptions s join plans p on p.id = s.plan_id
		   where not p.free and s.package_id is null and s.expires_at > $1
		  union all
		  select k.user_id from packages k join package_plans pp on pp.id = k.plan_id
		   where not pp.free and k.expires_at > $1
		) paying where `+telegramUser, now).Scan(&out.PayingCustomers); err != nil {
		return out, wrap("reports paying customers", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return out, wrap("reports", err)
	}
	return out, nil
}

func addCounts(t *creatorv1.ReportCounts, c creatorv1.ReportCounts) {
	t.Purchases += c.Purchases
	t.Renewals += c.Renewals
	t.PaidPurchases += c.PaidPurchases
	t.RevenueMinor += c.RevenueMinor
	t.OtherAssetPurchases += c.OtherAssetPurchases
	t.NewUsers += c.NewUsers
	t.NewBots += c.NewBots
	t.Ended += c.Ended
}

// countPerDay runs a (date, count) query with $1 = first day, $2 = last day
// and any extra args after them.
func countPerDay(ctx context.Context, tx pgx.Tx, q string, lo, hi time.Time, set func(time.Time, int), extra ...any) error {
	rows, err := tx.Query(ctx, q, append([]any{lo, hi}, extra...)...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var d time.Time
		var n int
		if err := rows.Scan(&d, &n); err != nil {
			return err
		}
		set(d, n)
	}
	return rows.Err()
}
