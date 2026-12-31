package store

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mrjvadi/creator/internal/catalog"
	"github.com/mrjvadi/creator/internal/instance"
	"github.com/mrjvadi/creator/internal/purchase"
	"github.com/mrjvadi/creator/internal/subscription"
)

// A purchase is the only thing in this service that spends someone's money, so
// every write here is either guarded by the state it expects to find, or is a
// transaction carrying a state change together with everything that state
// implies. There is no third kind.

const purchaseColumns = `id, user_id, plan_id, version_id, price_minor, price_asset,
	state, coalesce(subscription_id, ''), coalesce(instance_id, ''),
	coalesce(server_id, ''), coalesce(failure, ''), created_at, updated_at,
	kind, free, coalesce(renews_subscription_id, ''), title, username, settings_enc,
	coalesce(package_id, ''), quota_mb, quota_cpu_millis`

// scanPurchase reads a row. Settings come back sealed and are opened by the
// store method that has the key; a scan alone leaves them nil.
func (s *Store) scanPurchase(row pgx.Row) (purchase.Purchase, error) {
	var (
		p      purchase.Purchase
		minor  int64
		asset  string
		sealed []byte
	)
	if err := row.Scan(&p.ID, &p.User, &p.Plan, &p.Version, &minor, &asset,
		&p.State, &p.Subscription, &p.Instance, &p.Server, &p.Failure,
		&p.CreatedAt, &p.UpdatedAt,
		&p.Kind, &p.Free, &p.Renews, &p.Title, &p.Username, &sealed,
		&p.Package, &p.QuotaMB, &p.QuotaCPU); err != nil {
		return purchase.Purchase{}, err
	}
	pr, err := priceOrFree(minor, asset, p.Free)
	if err != nil {
		return purchase.Purchase{}, err
	}
	p.Price = pr
	if len(sealed) > 0 {
		plain, err := s.open(string(p.ID), sealed)
		if err != nil {
			return purchase.Purchase{}, err
		}
		p.Settings = plain
	}
	return p, nil
}

// nullable turns an empty string into a NULL, because the schema's constraints
// are written against NULL and an empty string would satisfy `is not null`
// while meaning the opposite.
func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// Begin records a new purchase in the requested state.
//
// It returns ErrConflict when the buyer already has a live purchase of this
// plan. That is the partial unique index doing its job: a second browser tab,
// or an impatient double-tap, must not open a second hold against the same
// balance. The caller turns it into "you already have this in progress", not
// into a second charge.
//
// The timestamps come from the database, not from the purchase the caller
// built. Every later write to this row is stamped by the touch trigger with the
// database's clock, and a created_at from anywhere else would put the first
// entry of the timeline on a different clock from all the rest. A caller
// running a few minutes fast would have its purchases born already looking
// overdue, and the sweeper would end them before they had a chance to do
// anything.
func (s *Store) Begin(ctx context.Context, p purchase.Purchase) error {
	if p.State != purchase.StateRequested {
		return fmt.Errorf("store: begin purchase %q: a new purchase starts as requested, not %s", p.ID, p.State)
	}
	if p.Kind == "" {
		p.Kind = purchase.KindNew
	}
	sealed, err := s.seal(string(p.ID), p.Settings)
	if err != nil {
		return err
	}
	minor, asset := priceColumns(p.Price, p.Free)
	const insert = `
		insert into purchases (id, user_id, plan_id, version_id,
		                       price_minor, price_asset, free, state, created_at, updated_at,
		                       kind, renews_subscription_id, title, username, settings_enc)
		values ($1, $2, $3, $4, $5, $6, $7, 'requested', now(), now(), $8, $9, $10, $11, $12)`
	args := []any{string(p.ID), string(p.User), string(p.Plan), string(p.Version),
		minor, asset, p.Free, string(p.Kind), nullable(string(p.Renews)), p.Title, p.Username, sealed}
	if p.Kind != purchase.KindNew || p.Username == "" {
		_, err = s.pool.Exec(ctx, insert, args...)
		return wrap("begin purchase", err)
	}

	// A new bot: one transaction under an advisory lock on the name, so the
	// check and the insert cannot interleave with another buyer's. The unique
	// indexes of 0013 are the backstop; this is what gives a clean answer.
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return wrap("begin purchase", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `select pg_advisory_xact_lock(hashtext('creator-bot:' || lower($1)))`, p.Username); err != nil {
		return wrap("begin purchase", err)
	}
	var taken bool
	// The buyer's own in-flight purchase of this same plan is left to
	// purchases_one_in_flight_per_plan, whose answer ("still in progress")
	// is the more useful one for a double tap.
	if err := tx.QueryRow(ctx, `
		select exists (select 1 from instances where lower(username) = lower($1) and desired <> 'removed')
		    or exists (select 1 from purchases
		                where lower(username) = lower($1) and kind = 'new'
		                  and state in ('requested', 'held', 'provisioning')
		                  and not (user_id = $2 and plan_id = $3))
		    or exists (select 1 from token_swaps where lower(to_username) = lower($1) and state = 'swapping')`,
		p.Username, string(p.User), string(p.Plan)).Scan(&taken); err != nil {
		return wrap("begin purchase", err)
	}
	if taken {
		return fmt.Errorf("store: begin purchase: %w", ErrBotInUse)
	}
	if _, err := tx.Exec(ctx, insert, args...); err != nil {
		return wrap("begin purchase", err)
	}
	return wrap("begin purchase", tx.Commit(ctx))
}

// Purchase reads one.
func (s *Store) Purchase(ctx context.Context, id purchase.ID) (purchase.Purchase, error) {
	p, err := s.scanPurchase(s.pool.QueryRow(ctx,
		`select `+purchaseColumns+` from purchases where id = $1`, string(id)))
	if err != nil {
		return purchase.Purchase{}, wrap("read purchase", err)
	}
	return p, nil
}

// Advance writes a purchase whose state has moved, refusing the write unless
// the stored row is still in the state the caller started from.
//
// The `and state = $from` is the whole point. Without it this would be a read
// in Go followed by a blind write, and two saga runners that both picked up the
// same held purchase would both believe they were the one provisioning it.
// With it, one update matches and the other matches nothing and is told
// ErrStateMoved — which is not a failure, just the answer that someone else got
// there first.
//
// Completion does not go through here. It has its own transaction, below,
// because a completed purchase and the subscription it bought have to land
// together.
func (s *Store) Advance(ctx context.Context, from purchase.State, p purchase.Purchase) (purchase.Purchase, error) {
	if p.State == purchase.StateCompleted {
		return purchase.Purchase{}, fmt.Errorf(
			"store: purchase %q: completing is not a plain state change — use Complete", p.ID)
	}
	if p.State == from {
		return purchase.Purchase{}, fmt.Errorf(
			"store: purchase %q: advancing from %s to itself would write nothing", p.ID, from)
	}

	out, err := s.scanPurchase(s.pool.QueryRow(ctx, `
		update purchases
		   set state = $3,
		       instance_id = $4,
		       server_id = $5,
		       failure = $6
		 where id = $1 and state = $2
		returning `+purchaseColumns,
		string(p.ID), string(from), string(p.State),
		nullable(p.Instance), nullable(p.Server), nullable(p.Failure)))
	if err == pgx.ErrNoRows {
		return purchase.Purchase{}, fmt.Errorf("store: purchase %q: %w", p.ID, ErrStateMoved)
	}
	if err != nil {
		return purchase.Purchase{}, wrap("advance purchase", err)
	}
	return out, nil
}

// Complete settles a purchase: the subscription it bought, the instance that
// serves it and the purchase's own final state, in one transaction.
//
// Splitting these would create states nobody could recover from. A purchase
// marked completed with no subscription row is a customer who paid and holds
// nothing. A subscription with no purchase pointing at it is revenue nobody can
// explain. The schema refuses the first outright; this transaction is what
// stops the service from trying.
//
// The arguments are checked against each other before the transaction opens,
// because three objects that disagree about which purchase they belong to
// would otherwise be written down and believed.
func (s *Store) Complete(
	ctx context.Context,
	p purchase.Purchase,
	sub subscription.Subscription,
	inst instance.Instance,
) (purchase.Purchase, error) {
	return s.CompleteWith(ctx, p, sub, inst, "")
}

// CompleteWith is Complete that also records the instance's default host
// (<slug>.<BOTS_DOMAIN>) in the same transaction, as its active and canonical
// domain. An empty host records none, which is what a platform without custom
// domains does. The host was already sent to the agent as the instance's public
// URL, so it must land with the instance or not at all.
func (s *Store) CompleteWith(
	ctx context.Context,
	p purchase.Purchase,
	sub subscription.Subscription,
	inst instance.Instance,
	defaultHost string,
) (purchase.Purchase, error) {
	switch {
	case p.State != purchase.StateCompleted:
		return purchase.Purchase{}, fmt.Errorf(
			"store: complete purchase %q: it is %s, not completed", p.ID, p.State)
	case p.Subscription != sub.ID:
		return purchase.Purchase{}, fmt.Errorf(
			"store: complete purchase %q: it points at subscription %q but %q was supplied",
			p.ID, p.Subscription, sub.ID)
	case inst.Subscription != sub.ID:
		return purchase.Purchase{}, fmt.Errorf(
			"store: complete purchase %q: instance %q serves subscription %q, not %q",
			p.ID, inst.ID, inst.Subscription, sub.ID)
	case p.Instance != string(inst.ID):
		return purchase.Purchase{}, fmt.Errorf(
			"store: complete purchase %q: it was provisioned as %q but instance %q was supplied",
			p.ID, p.Instance, inst.ID)
	case p.Server != string(inst.Server):
		return purchase.Purchase{}, fmt.Errorf(
			"store: complete purchase %q: it was placed on %q but instance %q is on %q",
			p.ID, p.Server, inst.ID, inst.Server)
	case sub.Plan != p.Plan:
		return purchase.Purchase{}, fmt.Errorf(
			"store: complete purchase %q: it bought plan %q but the subscription is for %q",
			p.ID, p.Plan, sub.Plan)
	case sub.Version != p.Version:
		return purchase.Purchase{}, fmt.Errorf(
			"store: complete purchase %q: it pinned version %q but the subscription carries %q",
			p.ID, p.Version, sub.Version)
	case string(sub.User) != string(p.User):
		return purchase.Purchase{}, fmt.Errorf(
			"store: complete purchase %q: it belongs to %q but the subscription to %q",
			p.ID, p.User, sub.User)
	}

	var out purchase.Purchase
	err := s.inTx(ctx, func(tx pgx.Tx) error {
		if err := insertSubscription(ctx, tx, sub); err != nil {
			return err
		}
		if err := insertInstance(ctx, tx, inst); err != nil {
			return err
		}
		if defaultHost != "" {
			if err := insertDefaultDomain(ctx, tx, string(inst.ID), defaultHost, inst.CreatedAt); err != nil {
				return err
			}
		}
		p2, err := s.scanPurchase(tx.QueryRow(ctx, `
			update purchases
			   set state = 'completed', subscription_id = $2
			 where id = $1 and state = 'provisioning'
			returning `+purchaseColumns,
			string(p.ID), string(sub.ID)))
		if err == pgx.ErrNoRows {
			return fmt.Errorf("store: purchase %q: %w", p.ID, ErrStateMoved)
		}
		if err != nil {
			return wrap("complete purchase", err)
		}
		if err := grantPlanTrafficTx(ctx, tx, string(p.ID), string(p.User), string(p.Plan)); err != nil {
			return err
		}
		out = p2
		return nil
	})
	if err != nil {
		return purchase.Purchase{}, err
	}
	return out, nil
}

// Unfinished lists purchases that have not reached a terminal state, oldest
// first.
//
// This is the resume sweep: a runner that has just started calls it, asks each
// purchase what it should do next, and does that. Because every wallet command
// is keyed by the purchase id, redoing a step that already happened is
// harmless.
func (s *Store) Unfinished(ctx context.Context, limit int) ([]purchase.Purchase, error) {
	if limit <= 0 {
		limit = 100
	}
	rows, err := s.pool.Query(ctx, `
		select `+purchaseColumns+` from purchases
		 where state in ('requested', 'held', 'provisioning')
		 order by updated_at
		 limit $1`, limit)
	if err != nil {
		return nil, wrap("list unfinished purchases", err)
	}
	return s.collectPurchases(rows)
}

// Stuck lists purchases that have sat in a non-terminal state for longer than
// the limit.
//
// A stuck purchase is money held and not settled, which is worse for the buyer
// than either outcome: they can neither use the thing nor spend the funds.
// Nothing else in the system notices this on its own, so the sweeper that calls
// this is not optional.
func (s *Store) Stuck(ctx context.Context, olderThan time.Duration) ([]purchase.Purchase, error) {
	rows, err := s.pool.Query(ctx, `
		select `+purchaseColumns+` from purchases
		 where id in (select id from stuck_purchases($1))
		 order by updated_at`, olderThan)
	if err != nil {
		return nil, wrap("list stuck purchases", err)
	}
	return s.collectPurchases(rows)
}

// PurchasesFor lists a buyer's purchases, newest first.
func (s *Store) PurchasesFor(ctx context.Context, user subscription.UserID, limit int) ([]purchase.Purchase, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := s.pool.Query(ctx, `
		select `+purchaseColumns+` from purchases
		 where user_id = $1
		 order by created_at desc
		 limit $2`, string(user), limit)
	if err != nil {
		return nil, wrap("list purchases", err)
	}
	return s.collectPurchases(rows)
}

// InFlightFor reports the buyer's live purchase of a plan, if there is one.
//
// A caller that has just been refused by the unique index asks this to find out
// what the buyer already has going, so it can say so rather than only refusing.
func (s *Store) InFlightFor(ctx context.Context, user subscription.UserID, plan catalog.PlanID) (purchase.Purchase, bool, error) {
	p, err := s.scanPurchase(s.pool.QueryRow(ctx, `
		select `+purchaseColumns+` from purchases
		 where user_id = $1 and plan_id = $2
		   and state in ('requested', 'held', 'provisioning')`,
		string(user), string(plan)))
	if err == pgx.ErrNoRows {
		return purchase.Purchase{}, false, nil
	}
	if err != nil {
		return purchase.Purchase{}, false, wrap("read in-flight purchase", err)
	}
	return p, true, nil
}

func (s *Store) collectPurchases(rows pgx.Rows) ([]purchase.Purchase, error) {
	defer rows.Close()
	var out []purchase.Purchase
	for rows.Next() {
		p, err := s.scanPurchase(rows)
		if err != nil {
			return nil, wrap("scan purchase", err)
		}
		out = append(out, p)
	}
	return out, wrap("scan purchase", rows.Err())
}
