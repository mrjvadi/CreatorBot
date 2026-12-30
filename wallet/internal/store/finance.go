package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mrjvadi/wallet/internal/ledger"
)

// The operator's read-only queries over the ledger. TON only. Every total is
// summed here, by the database, never by a caller.

// ErrTxNotFound reports a transaction id the ledger does not hold.
var ErrTxNotFound = errors.New("store: unknown transaction")

// FinanceTotals is the ledger as the overview shows it, in nanoton. Balances
// are current; the rest is of the asked period.
type FinanceTotals struct {
	UserBalances, Held                                  int64
	Deposited, ManualCredit, Withdrawn                  int64
	RevenueSales, RevenueAds, RevenueFees, RevenueOther int64
	// RevenueRefunds is what refunds took back out of revenue: zero or less.
	RevenueRefunds int64
}

// FinanceTotals sums balances now and the movements of [from, to).
func (s *Store) FinanceTotals(ctx context.Context, from, to time.Time) (FinanceTotals, error) {
	var t FinanceTotals
	err := s.pool.QueryRow(ctx, `
		select coalesce(sum(b.minor) filter (where a.type = 'user'), 0)::bigint,
		       coalesce(sum(b.minor) filter (where a.type = 'hold'), 0)::bigint
		  from balances b join accounts a on a.id = b.account_id
		 where b.asset = 'TON'`).Scan(&t.UserBalances, &t.Held)
	if err != nil {
		return t, fmt.Errorf("store: finance balances: %w", err)
	}
	// The period is written only when set, so a short one is found through the
	// index on created_at instead of by reading the ledger.
	where, args := "", []any{}
	add := func(cond string, v time.Time) {
		if v.IsZero() {
			return
		}
		args = append(args, v)
		where += fmt.Sprintf(" and x.created_at "+cond+" $%d", len(args))
	}
	add(">=", from)
	add("<", to)
	// One pass: each transaction of the period, reduced to its parts, then
	// added up. Revenue is classed by the reason and by who was on the other
	// side.
	err = s.pool.QueryRow(ctx, `
		with moves as (
			select x.reason,
			       sum(e.minor) filter (where a.type = 'external' and e.minor < 0) as deposited,
			       sum(e.minor) filter (where a.type = 'external' and e.minor > 0) as withdrawn,
			       sum(e.minor) filter (where e.account_id like 'system:treasury%' and e.minor < 0) as issued,
			       sum(e.minor) filter (where e.account_id like 'system:revenue%') as revenue,
			       bool_or(e.account_id like 'system:ads%') as from_ads,
			       bool_or(a.type in ('user', 'hold')) as from_user
			  from transactions x
			  join entries e on e.transaction_id = x.id and e.asset = 'TON'
			  join accounts a on a.id = e.account_id
			 where true`+where+`
			 group by x.id
		),
		classed as (
			select deposited, withdrawn, issued, revenue,
			       case
			           when reason = 'admin.refund' then 'refunds'
			           when reason = 'withdraw.sent' then 'fees'
			           when from_ads then 'ads'
			           when from_user then 'sales'
			           else 'other'
			       end as kind
			  from moves
		)
		select coalesce(-sum(deposited), 0)::bigint,
		       coalesce(-sum(issued), 0)::bigint,
		       coalesce(sum(withdrawn), 0)::bigint,
		       coalesce(sum(revenue) filter (where kind = 'sales'), 0)::bigint,
		       coalesce(sum(revenue) filter (where kind = 'ads'), 0)::bigint,
		       coalesce(sum(revenue) filter (where kind = 'fees'), 0)::bigint,
		       coalesce(sum(revenue) filter (where kind = 'other'), 0)::bigint,
		       coalesce(sum(revenue) filter (where kind = 'refunds'), 0)::bigint
		  from classed`, args...).Scan(&t.Deposited, &t.ManualCredit, &t.Withdrawn,
		&t.RevenueSales, &t.RevenueAds, &t.RevenueFees, &t.RevenueOther, &t.RevenueRefunds)
	if err != nil {
		return t, fmt.Errorf("store: finance movements: %w", err)
	}
	return t, nil
}

// LedgerFilter narrows the transaction list. Zero values do not filter.
type LedgerFilter struct {
	Reason             string
	Accounts           []ledger.AccountID // any of these is a side
	From, To           time.Time
	MinMinor, MaxMinor int64
	Before             int64 // cursor: only transactions below this seq
	Limit              int
}

// LedgerTransaction is one listed transaction.
type LedgerTransaction struct {
	ID, Reason string
	Seq        int64 // its newest entry, which orders the list
	At         time.Time
	Amount     int64 // what moved: the sum of the positive sides
	From, To   []string
}

// LedgerPage is a page of transactions.
type LedgerPage struct {
	Items      []LedgerTransaction
	NextBefore int64
}

// ledgerWhere turns the set filters into conditions on transactions x and the
// entry column that names the transaction. Only the set ones are written, so
// the planner can use each one's index.
func ledgerWhere(f LedgerFilter, tx string) (conds []string, args []any) {
	add := func(format string, v any) {
		args = append(args, v)
		conds = append(conds, fmt.Sprintf(format, len(args)))
	}
	if f.Reason != "" {
		add("x.reason = $%d", f.Reason)
	}
	if !f.From.IsZero() {
		add("x.created_at >= $%d", f.From)
	}
	if !f.To.IsZero() {
		add("x.created_at < $%d", f.To)
	}
	if len(f.Accounts) > 0 {
		add(tx+" in (select transaction_id from entries where account_id = any($%d::text[]))", accountStrings(f.Accounts))
	}
	return conds, args
}

// matched is one row per transaction that passes the filter: its id, its
// newest credited entry and what moved.
func matched(f LedgerFilter) (query string, args []any) {
	conds, args := ledgerWhere(f, "e.transaction_id")
	query = `select e.transaction_id, max(e.seq) as seq, sum(e.minor)::bigint as amount from entries e`
	if f.Reason != "" || !f.From.IsZero() || !f.To.IsZero() {
		query += ` join transactions x on x.id = e.transaction_id`
	}
	query += ` where e.asset = 'TON' and e.minor > 0`
	for _, c := range conds {
		query += " and " + c
	}
	query += ` group by e.transaction_id`
	having := []string{}
	for _, b := range []struct {
		op string
		v  int64
	}{{">=", f.MinMinor}, {"<=", f.MaxMinor}} {
		if b.v > 0 {
			args = append(args, b.v)
			having = append(having, fmt.Sprintf("sum(e.minor) %s $%d", b.op, len(args)))
		}
	}
	if len(having) > 0 {
		query += " having " + strings.Join(having, " and ")
	}
	return query, args
}

// walk is the page's candidates for a filter that matches often: the ledger
// read backwards from the cursor, stopping when the page is full.
func walk(f LedgerFilter) (query string, args []any) {
	conds, args := ledgerWhere(f, "last.transaction_id")
	query = `select last.transaction_id, last.seq from entries last`
	if f.Reason != "" {
		query += ` join transactions x on x.id = last.transaction_id`
	}
	// One row per transaction: its newest entry.
	query += ` where last.asset = 'TON'
		   and not exists (select 1 from entries n where n.transaction_id = last.transaction_id and n.seq > last.seq)`
	for _, c := range conds {
		query += " and " + c
	}
	return query, args
}

// LedgerTransactions lists transactions, newest first.
func (s *Store) LedgerTransactions(ctx context.Context, f LedgerFilter) (LedgerPage, error) {
	if f.Limit <= 0 {
		f.Limit = 50
	}
	// A period or an amount may match only old or rare rows, which a walk
	// would read the whole ledger to find, so those are matched first.
	pick := walk
	if !f.From.IsZero() || !f.To.IsZero() || f.MinMinor > 0 || f.MaxMinor > 0 {
		pick = matched
	}
	candidates, args := pick(f)
	cursor := ""
	if f.Before > 0 {
		args = append(args, f.Before)
		cursor = fmt.Sprintf(" where seq < $%d", len(args))
	}
	args = append(args, f.Limit+1)

	var page LedgerPage
	rows, err := s.pool.Query(ctx, fmt.Sprintf(`
		select x.id::text, x.reason, x.created_at, p.seq, sides.amount, sides.froms, sides.tos
		  from (select transaction_id, seq from (%s) c%s order by seq desc limit $%d) p
		  join transactions x on x.id = p.transaction_id
		 cross join lateral (
			select coalesce(sum(e.minor) filter (where e.minor > 0), 0)::bigint as amount,
			       coalesce(array_agg(e.account_id order by e.seq) filter (where e.minor < 0), '{}') as froms,
			       coalesce(array_agg(e.account_id order by e.seq) filter (where e.minor > 0), '{}') as tos
			  from entries e where e.transaction_id = p.transaction_id and e.asset = 'TON'
		 ) sides
		 order by p.seq desc`, candidates, cursor, len(args)), args...)
	if err != nil {
		return page, fmt.Errorf("store: ledger: %w", err)
	}
	page.Items, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (LedgerTransaction, error) {
		var x LedgerTransaction
		err := r.Scan(&x.ID, &x.Reason, &x.At, &x.Seq, &x.Amount, &x.From, &x.To)
		return x, err
	})
	if err != nil {
		return page, fmt.Errorf("store: ledger: %w", err)
	}
	if len(page.Items) > f.Limit {
		page.Items = page.Items[:f.Limit]
		page.NextBefore = page.Items[f.Limit-1].Seq
	}
	return page, nil
}

// LedgerTotals counts and sums everything that matches, whatever the page.
func (s *Store) LedgerTotals(ctx context.Context, f LedgerFilter) (count, sum int64, err error) {
	query, args := matched(f)
	err = s.pool.QueryRow(ctx, `select count(*), coalesce(sum(amount), 0)::bigint from (`+query+`) m`, args...).Scan(&count, &sum)
	if err != nil {
		return 0, 0, fmt.Errorf("store: ledger totals: %w", err)
	}
	return count, sum, nil
}

// LedgerReasons lists every reason the ledger holds, hopping the reason index
// from one value to the next.
func (s *Store) LedgerReasons(ctx context.Context) ([]string, error) {
	rows, err := s.pool.Query(ctx, `
		with recursive r as (
			(select reason from transactions order by reason limit 1)
			union all
			select (select reason from transactions where reason > r.reason order by reason limit 1) from r where r.reason is not null
		)
		select reason from r where reason is not null limit 200`)
	if err != nil {
		return nil, fmt.Errorf("store: ledger reasons: %w", err)
	}
	out, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, fmt.Errorf("store: ledger reasons: %w", err)
	}
	return out, nil
}

// LedgerSide is one entry of a transaction.
type LedgerSide struct {
	Seq          int64
	Account      string
	Type         string
	Asset        string
	Minor        int64
	BalanceAfter int64
}

// LedgerDetail is a transaction with all of its sides.
type LedgerDetail struct {
	ID, Reason, Reference string
	At                    time.Time
	Sides                 []LedgerSide
}

// LedgerDetail reads one transaction. A malformed id is simply not found.
func (s *Store) LedgerDetail(ctx context.Context, id string) (LedgerDetail, error) {
	d := LedgerDetail{}
	key, ok := parseUUID(id)
	if !ok {
		return d, ErrTxNotFound
	}
	err := s.pool.QueryRow(ctx,
		`select id::text, reason, idempotency_key, created_at from transactions where id = $1`, key).
		Scan(&d.ID, &d.Reason, &d.Reference, &d.At)
	if errors.Is(err, pgx.ErrNoRows) {
		return d, ErrTxNotFound
	}
	if err != nil {
		return d, fmt.Errorf("store: ledger transaction: %w", err)
	}
	rows, err := s.pool.Query(ctx, `
		select e.seq, e.account_id, a.type::text, e.asset, e.minor, e.balance_after
		  from entries e join accounts a on a.id = e.account_id
		 where e.transaction_id = $1 order by e.seq`, key)
	if err != nil {
		return d, fmt.Errorf("store: ledger sides: %w", err)
	}
	d.Sides, err = pgx.CollectRows(rows, pgx.RowToStructByPos[LedgerSide])
	if err != nil {
		return d, fmt.Errorf("store: ledger sides: %w", err)
	}
	return d, nil
}
