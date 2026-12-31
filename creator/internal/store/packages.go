package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	moneyv1 "github.com/mrjvadi/platform-contracts/money/v1"

	"github.com/mrjvadi/creator/internal/catalog"
	"github.com/mrjvadi/creator/internal/instance"
	"github.com/mrjvadi/creator/internal/packages"
	"github.com/mrjvadi/creator/internal/purchase"
	"github.com/mrjvadi/creator/internal/subscription"
)

// Resource packages (PACKAGES.md). Everything here is additive to the tables
// the single-bot path uses; see migrations/0027_packages.sql for the model.

// BotPlanPrefix names the hidden plan every package bot's purchase and
// subscription point at. The row exists only because both tables reference a
// plan; it is archived, free and not renewable, so nothing can buy or renew it.
const BotPlanPrefix = "pkgbot:"

// ── package plans ──────────────────────────────────────────────────────────

const packagePlanColumns = `id, title, free, price_minor, price_asset, term_days, renewable,
	grace_period_days, max_bots, ram_mb, cpu_millis, products, server_tags, max_per_user, archived, created_at, traffic_bytes`

func scanPackagePlan(row pgx.Row) (packages.Plan, error) {
	var (
		p     packages.Plan
		minor int64
		asset string
		term  int
	)
	if err := row.Scan(&p.ID, &p.Title, &p.Free, &minor, &asset, &term, &p.Renewable, &p.GraceDays,
		&p.MaxBots, &p.RAMMB, &p.CPUMillis, &p.Products, &p.ServerTags, &p.MaxPerUser, &p.Archived, &p.CreatedAt, &p.TrafficBytes); err != nil {
		return packages.Plan{}, err
	}
	pr, err := priceOrFree(minor, asset, p.Free)
	if err != nil {
		return packages.Plan{}, err
	}
	p.Price, p.Term = pr, catalog.Term{Days: term}
	return p, nil
}

// CreatePackagePlan inserts a package plan. The same id with identical fields
// is a no-op (a retried form); the same id with different fields is
// ErrConflict.
func (s *Store) CreatePackagePlan(ctx context.Context, p packages.Plan) error {
	if err := p.Validate(); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	minor, asset := priceColumns(p.Price, p.Free)
	return s.inTx(ctx, func(tx pgx.Tx) error {
		var identical bool
		var exists bool
		if err := tx.QueryRow(ctx, `
			select exists(select 1 from package_plans where id = $1),
			       exists(select 1 from package_plans where id = $1 and title = $2 and free = $3 and price_minor = $4
			          and price_asset = $5 and term_days = $6 and renewable = $7 and grace_period_days = $8
			          and max_bots = $9 and ram_mb = $10 and cpu_millis = $11 and products = $12
			          and server_tags = $13 and max_per_user is not distinct from $14 and traffic_bytes = $15)`,
			string(p.ID), p.Title, p.Free, minor, asset, p.Term.Days, p.Renewable, p.GraceDays,
			p.MaxBots, p.RAMMB, p.CPUMillis, tagsOrEmpty(p.Products), tagsOrEmpty(p.ServerTags), p.MaxPerUser, p.TrafficBytes).
			Scan(&exists, &identical); err != nil {
			return wrap("check package plan", err)
		}
		if exists {
			if !identical {
				return ErrConflict
			}
			return nil
		}
		for _, id := range p.Products {
			var ok bool
			if err := tx.QueryRow(ctx, `select exists(select 1 from products where id = $1)`, id).Scan(&ok); err != nil || !ok {
				return fmt.Errorf("%w: unknown product %q", ErrInvalid, id)
			}
		}
		_, err := tx.Exec(ctx, `
			insert into package_plans (id, title, free, price_minor, price_asset, term_days, renewable,
				grace_period_days, max_bots, ram_mb, cpu_millis, products, server_tags, max_per_user, created_at, traffic_bytes)
			values ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16)`,
			string(p.ID), p.Title, p.Free, minor, asset, p.Term.Days, p.Renewable, p.GraceDays,
			p.MaxBots, p.RAMMB, p.CPUMillis, tagsOrEmpty(p.Products), tagsOrEmpty(p.ServerTags), p.MaxPerUser, p.CreatedAt, p.TrafficBytes)
		return wrap("insert package plan", err)
	})
}

func (s *Store) PackagePlan(ctx context.Context, id packages.PlanID) (packages.Plan, error) {
	p, err := scanPackagePlan(s.pool.QueryRow(ctx, `select `+packagePlanColumns+` from package_plans where id = $1`, string(id)))
	return p, wrap("read package plan", err)
}

// PackagePlans lists package plans, archived ones only when asked.
func (s *Store) PackagePlans(ctx context.Context, includeArchived bool) ([]packages.Plan, error) {
	rows, err := s.pool.Query(ctx, `select `+packagePlanColumns+` from package_plans
		where $1 or not archived order by archived, price_minor, created_at, id`, includeArchived)
	if err != nil {
		return nil, wrap("list package plans", err)
	}
	defer rows.Close()
	var out []packages.Plan
	for rows.Next() {
		p, err := scanPackagePlan(rows)
		if err != nil {
			return nil, wrap("scan package plan", err)
		}
		out = append(out, p)
	}
	return out, wrap("scan package plan", rows.Err())
}

func (s *Store) SetPackagePlanArchived(ctx context.Context, id string, archived bool) error {
	tag, err := s.pool.Exec(ctx, `update package_plans set archived = $2 where id = $1`, id, archived)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return wrap("set package plan visibility", err)
}

// ── packages ───────────────────────────────────────────────────────────────

const packageColumns = `id, user_id, plan_id, started_at, expires_at, grace_until, renewals, cancelled_at`

func scanPackage(row pgx.Row) (packages.Package, error) {
	var (
		p         packages.Package
		cancelled *time.Time
	)
	if err := row.Scan(&p.ID, &p.User, &p.Plan, &p.StartedAt, &p.ExpiresAt, &p.GraceUntil, &p.Renewals, &cancelled); err != nil {
		return packages.Package{}, err
	}
	p.CancelledAt = timeOrZero(cancelled)
	return p, nil
}

func (s *Store) Package(ctx context.Context, id packages.ID) (packages.Package, error) {
	p, err := scanPackage(s.pool.QueryRow(ctx, `select `+packageColumns+` from packages where id = $1`, string(id)))
	return p, wrap("read package", err)
}

// PackagesFor lists a user's packages, newest first.
func (s *Store) PackagesFor(ctx context.Context, user string) ([]packages.Package, error) {
	rows, err := s.pool.Query(ctx, `select `+packageColumns+` from packages where user_id = $1 order by started_at desc, id`, user)
	if err != nil {
		return nil, wrap("list packages", err)
	}
	defer rows.Close()
	var out []packages.Package
	for rows.Next() {
		p, err := scanPackage(rows)
		if err != nil {
			return nil, wrap("scan package", err)
		}
		out = append(out, p)
	}
	return out, wrap("scan package", rows.Err())
}

// LivePackagesOfPlan counts a user's packages of one plan whose term (and
// grace) has not ended, plus buys still in flight (the per-user cap of S3).
func (s *Store) LivePackagesOfPlan(ctx context.Context, user string, plan packages.PlanID, now time.Time) (int, error) {
	var n int
	err := s.pool.QueryRow(ctx, `
		select (select count(*) from packages where user_id = $1 and plan_id = $2 and grace_until > $3)
		     + (select count(*) from package_orders where user_id = $1 and plan_id = $2 and kind = 'new'
		           and state in ('requested', 'held'))`, user, string(plan), now).Scan(&n)
	return n, wrap("count packages of plan", err)
}

// PackageUsage is what a package's bots already count for: live instances plus
// bots being created. A removed bot no longer counts; that is how removing one
// frees the quota.
func (s *Store) PackageUsage(ctx context.Context, id packages.ID) (packages.Usage, error) {
	return packageUsage(ctx, s.pool, id)
}

type queryer interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

func packageUsage(ctx context.Context, q queryer, id packages.ID) (packages.Usage, error) {
	var u packages.Usage
	err := q.QueryRow(ctx, `
		select count(*), coalesce(sum(quota_mb), 0)::int, coalesce(sum(quota_cpu_millis), 0)::int from (
			select quota_mb, quota_cpu_millis from instances where package_id = $1 and desired <> 'removed'
			union all
			select quota_mb, quota_cpu_millis from purchases where package_id = $1 and kind = 'new'
			   and state in ('requested', 'held', 'provisioning')
		) u`, string(id)).Scan(&u.Bots, &u.RAMMB, &u.CPUMillis)
	return u, wrap("package usage", err)
}

// PackageIDsOf maps instance ids to their package id (absent = not in one).
func (s *Store) PackageIDsOf(ctx context.Context, ids []string) (map[string]string, error) {
	out := map[string]string{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := s.pool.Query(ctx, `select id, package_id from instances where id = any($1) and package_id is not null`, ids)
	if err != nil {
		return nil, wrap("package of instances", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id, pk string
		if err := rows.Scan(&id, &pk); err != nil {
			return nil, wrap("package of instances", err)
		}
		out[id] = pk
	}
	return out, wrap("package of instances", rows.Err())
}

// PackageBot is one bot of a package as the customer sees it.
type PackageBot struct {
	Instance string
	PublicID string
	Title    string
	Username string
	Product  string // slug
	Observed string
	QuotaMB  int
	Creating bool
}

// PackageBots lists a package's bots: live instances, then the ones still
// being created, oldest first.
func (s *Store) PackageBots(ctx context.Context, id packages.ID) ([]PackageBot, error) {
	rows, err := s.pool.Query(ctx, `
		select i.id, coalesce(i.public_id::text, ''), i.title, i.username, pr.slug, i.observed::text, i.quota_mb, false, i.created_at
		  from instances i join products pr on pr.id = i.product_id
		 where i.package_id = $1 and i.desired <> 'removed'
		union all
		select '', '', p.title, p.username, pr.slug, 'provisioning', p.quota_mb, true, p.created_at
		  from purchases p join product_versions v on v.id = p.version_id join products pr on pr.id = v.product_id
		 where p.package_id = $1 and p.kind = 'new' and p.state in ('requested', 'held', 'provisioning')
		 order by 9, 1`, string(id))
	if err != nil {
		return nil, wrap("package bots", err)
	}
	defer rows.Close()
	var out []PackageBot
	for rows.Next() {
		var b PackageBot
		var at time.Time
		if err := rows.Scan(&b.Instance, &b.PublicID, &b.Title, &b.Username, &b.Product, &b.Observed, &b.QuotaMB, &b.Creating, &at); err != nil {
			return nil, wrap("package bots", err)
		}
		out = append(out, b)
	}
	return out, wrap("package bots", rows.Err())
}

// CancelPackageRenewal / ResumePackageRenewal move the package and every bot
// subscription together, in one transaction. Same meaning as for one
// subscription: cancelling is "do not renew", not "stop now".
func (s *Store) CancelPackageRenewal(ctx context.Context, id packages.ID, now time.Time) (bool, error) {
	var changed bool
	err := s.inTx(ctx, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `update packages set cancelled_at = $2 where id = $1 and cancelled_at is null`, string(id), now)
		if err != nil {
			return wrap("cancel package", err)
		}
		changed = tag.RowsAffected() == 1
		if changed {
			_, err = tx.Exec(ctx, `update subscriptions set cancelled_at = $2 where package_id = $1 and cancelled_at is null`, string(id), now)
		}
		return wrap("cancel package bots", err)
	})
	return changed, err
}

func (s *Store) ResumePackageRenewal(ctx context.Context, id packages.ID, now time.Time) (bool, error) {
	var changed bool
	err := s.inTx(ctx, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `update packages set cancelled_at = null
			where id = $1 and cancelled_at is not null and expires_at > $2`, string(id), now)
		if err != nil {
			return wrap("resume package", err)
		}
		changed = tag.RowsAffected() == 1
		if changed {
			_, err = tx.Exec(ctx, `update subscriptions set cancelled_at = null where package_id = $1`, string(id))
		}
		return wrap("resume package bots", err)
	})
	return changed, err
}

// ── orders: the money path of buying and renewing a package ────────────────

type OrderState string

const (
	OrderRequested OrderState = "requested"
	OrderHeld      OrderState = "held"
	OrderCompleted OrderState = "completed"
	OrderRefused   OrderState = "refused"
	OrderFailed    OrderState = "failed"
)

// Order is a purchase of a package, or of one more term for one.
type Order struct {
	ID        string
	User      string
	Plan      packages.PlanID
	Renewal   bool
	Free      bool
	Price     moneyv1.Positive
	State     OrderState
	Package   packages.ID // the package created, or renewed
	Failure   string
	CreatedAt time.Time
	UpdatedAt time.Time
}

// Idempotency keys, derived from the order id exactly like a purchase's.
func (o Order) HoldID() string            { return "order:" + o.ID }
func (o Order) HoldKey() string           { return "order:" + o.ID + ":hold" }
func (o Order) CaptureKey() string        { return "order:" + o.ID + ":capture" }
func (o Order) ReleaseKey() string        { return "order:" + o.ID + ":release" }
func (o Order) NewPackageID() packages.ID { return packages.ID("pkg:" + o.ID) }

const orderColumns = `id, user_id, plan_id, kind = 'renewal', free, price_minor, price_asset, state,
	coalesce(package_id, ''), coalesce(failure, ''), created_at, updated_at`

func scanOrder(row pgx.Row) (Order, error) {
	var (
		o     Order
		minor int64
		asset string
	)
	if err := row.Scan(&o.ID, &o.User, &o.Plan, &o.Renewal, &o.Free, &minor, &asset, &o.State, &o.Package,
		&o.Failure, &o.CreatedAt, &o.UpdatedAt); err != nil {
		return Order{}, err
	}
	pr, err := priceOrFree(minor, asset, o.Free)
	if err != nil {
		return Order{}, err
	}
	o.Price = pr
	return o, nil
}

// BeginOrder records a new order as requested. ErrConflict means the user
// already has this order open (the unique indexes), which the caller turns
// into "still in progress" rather than a second hold.
func (s *Store) BeginOrder(ctx context.Context, o Order) error {
	minor, asset := priceColumns(o.Price, o.Free)
	kind := "new"
	if o.Renewal {
		kind = "renewal"
	}
	_, err := s.pool.Exec(ctx, `
		insert into package_orders (id, user_id, plan_id, kind, free, price_minor, price_asset, package_id)
		values ($1,$2,$3,$4,$5,$6,$7,$8)`,
		o.ID, o.User, string(o.Plan), kind, o.Free, minor, asset, nullable(string(o.Package)))
	return wrap("begin package order", err)
}

func (s *Store) Order(ctx context.Context, id string) (Order, error) {
	o, err := scanOrder(s.pool.QueryRow(ctx, `select `+orderColumns+` from package_orders where id = $1`, id))
	return o, wrap("read package order", err)
}

// OpenOrders lists orders still to be advanced, oldest first.
func (s *Store) OpenOrders(ctx context.Context, limit int) ([]Order, error) {
	return s.orders(ctx, `select `+orderColumns+` from package_orders where state in ('requested','held') order by updated_at limit $1`, limit)
}

// StuckOrders lists open orders older than the limit, by the database's clock.
func (s *Store) StuckOrders(ctx context.Context, olderThan time.Duration) ([]Order, error) {
	return s.orders(ctx, `select `+orderColumns+` from package_orders
		where state in ('requested','held') and now() - updated_at > make_interval(secs => $1) order by updated_at limit 100`,
		olderThan.Seconds())
}

func (s *Store) orders(ctx context.Context, q string, arg any) ([]Order, error) {
	rows, err := s.pool.Query(ctx, q, arg)
	if err != nil {
		return nil, wrap("list package orders", err)
	}
	defer rows.Close()
	var out []Order
	for rows.Next() {
		o, err := scanOrder(rows)
		if err != nil {
			return nil, wrap("scan package order", err)
		}
		out = append(out, o)
	}
	return out, wrap("scan package order", rows.Err())
}

// OrdersFor lists a user's orders, newest first.
func (s *Store) OrdersFor(ctx context.Context, user string, limit int) ([]Order, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := s.pool.Query(ctx, `select `+orderColumns+` from package_orders where user_id = $1 order by created_at desc limit $2`, user, limit)
	if err != nil {
		return nil, wrap("list package orders", err)
	}
	defer rows.Close()
	var out []Order
	for rows.Next() {
		o, err := scanOrder(rows)
		if err != nil {
			return nil, wrap("scan package order", err)
		}
		out = append(out, o)
	}
	return out, wrap("scan package order", rows.Err())
}

// AdvanceOrder moves an order between non-completing states, guarded by the
// state the caller started from (two runners cannot both win).
func (s *Store) AdvanceOrder(ctx context.Context, id string, from, to OrderState, failure string) (Order, error) {
	o, err := scanOrder(s.pool.QueryRow(ctx, `
		update package_orders set state = $3, failure = $4 where id = $1 and state = $2
		returning `+orderColumns, id, string(from), string(to), nullable(failure)))
	if errors.Is(err, pgx.ErrNoRows) {
		return Order{}, fmt.Errorf("store: package order %q: %w", id, ErrStateMoved)
	}
	return o, wrap("advance package order", err)
}

// CompleteOrderNew creates the package and completes the order together: a
// completed order without a package is a customer who paid and holds nothing.
func (s *Store) CompleteOrderNew(ctx context.Context, o Order, pk packages.Package) (Order, error) {
	var out Order
	err := s.inTx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `
			insert into packages (id, user_id, plan_id, started_at, expires_at, grace_until, renewals, cancelled_at)
			values ($1,$2,$3,$4,$5,$6,$7,$8)`,
			string(pk.ID), pk.User, string(pk.Plan), pk.StartedAt, pk.ExpiresAt, pk.GraceUntil, pk.Renewals, nullTime(pk.CancelledAt)); err != nil {
			return wrap("insert package", err)
		}
		if err := s.completeOrder(ctx, tx, o.ID, pk.ID, &out); err != nil {
			return err
		}
		return grantPackageTrafficTx(ctx, tx, o.ID, o.User, string(pk.Plan))
	})
	return out, err
}

// CompleteOrderRenew extends the package and every bot subscription in it, and
// completes the order, in one transaction: package and bots cannot disagree.
func (s *Store) CompleteOrderRenew(ctx context.Context, o Order, pk packages.Package) (Order, error) {
	var out Order
	err := s.inTx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `update packages set expires_at = $2, grace_until = $3, renewals = $4 where id = $1`,
			string(pk.ID), pk.ExpiresAt, pk.GraceUntil, pk.Renewals); err != nil {
			return wrap("renew package", err)
		}
		if _, err := tx.Exec(ctx, `update subscriptions set expires_at = $2, grace_until = $3, renewals = $4 where package_id = $1`,
			string(pk.ID), pk.ExpiresAt, pk.GraceUntil, pk.Renewals); err != nil {
			return wrap("renew package bots", err)
		}
		if err := s.completeOrder(ctx, tx, o.ID, pk.ID, &out); err != nil {
			return err
		}
		return grantPackageTrafficTx(ctx, tx, o.ID, o.User, string(pk.Plan))
	})
	return out, err
}

func (s *Store) completeOrder(ctx context.Context, tx pgx.Tx, id string, pk packages.ID, out *Order) error {
	o, err := scanOrder(tx.QueryRow(ctx, `
		update package_orders set state = 'completed', package_id = $2 where id = $1 and state = 'held'
		returning `+orderColumns, id, string(pk)))
	if errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("store: package order %q: %w", id, ErrStateMoved)
	}
	if err != nil {
		return wrap("complete package order", err)
	}
	*out = o
	return nil
}

// ── bots inside a package ──────────────────────────────────────────────────

// ProductQuota is what one bot of the product counts for (accounting only).
func (s *Store) ProductQuota(ctx context.Context, id catalog.ProductID) (mb, cpu int, err error) {
	err = s.pool.QueryRow(ctx, `select quota_mb, quota_cpu_millis from products where id = $1`, string(id)).Scan(&mb, &cpu)
	return mb, cpu, wrap("read product quota", err)
}

// NewestVersion is the newest released, prepared release of a product that is
// not below its security floor: what a bot created in a package runs.
func (s *Store) NewestVersion(ctx context.Context, product catalog.ProductID) (catalog.ProductVersion, error) {
	var v catalog.ProductVersion
	err := s.pool.QueryRow(ctx, `
		select v.id, v.product_id, v.version, v.artifact_ref, v.memory_mb, v.released, v.security, v.notes, v.created_at
		  from product_versions v
		  join products p on p.id = v.product_id
		  left join product_versions f on f.id = p.security_floor_version_id
		 where v.product_id = $1 and v.released and version_is_prepared(v.id)
		   and (f.id is null or not release_before(v.id, f.id))
		   and not schema_blocked(v.id, null)
		 order by release_key(v.id) desc, v.id desc limit 1`, string(product)).
		Scan(&v.ID, &v.Product, &v.Version, &v.ArtifactRef, &v.MemoryMB, &v.Released, &v.Security, &v.Notes, &v.CreatedAt)
	return v, wrap("newest version", err)
}

// PackageOffer is the offer a package bot's purchase is placed with: the real
// product and the version pinned on the purchase, with the package's server
// tags. It is never "free" (no platform ad slot: the package paid for it).
func (s *Store) PackageOffer(ctx context.Context, p purchase.Purchase) (catalog.Offer, error) {
	var o catalog.Offer
	var tags []string
	var pkgFree bool
	err := s.pool.QueryRow(ctx, `
		select pr.id, pr.slug, pr.title, pr.description, pr.archived, pr.created_at,
		       v.id, v.product_id, v.version, v.artifact_ref, v.memory_mb, v.released, v.created_at,
		       pp.server_tags, pp.free
		  from packages pk
		  join package_plans pp on pp.id = pk.plan_id
		  join product_versions v on v.id = $2
		  join products pr on pr.id = v.product_id
		 where pk.id = $1`, p.Package, string(p.Version)).
		Scan(&o.Product.ID, &o.Product.Slug, &o.Product.Title, &o.Product.Description, &o.Product.Archived, &o.Product.CreatedAt,
			&o.Version.ID, &o.Version.Product, &o.Version.Version, &o.Version.ArtifactRef, &o.Version.MemoryMB,
			&o.Version.Released, &o.Version.CreatedAt, &tags, &pkgFree)
	if err != nil {
		return catalog.Offer{}, wrap("read package offer", err)
	}
	o.Plan = catalog.Plan{ID: p.Plan, Product: o.Product.ID, Version: o.Version.ID, Title: "package bot",
		Free: pkgFree, ServerTags: tags, Term: catalog.Term{Days: 1}, CreatedAt: o.Product.CreatedAt}
	return o, nil
}

// BeginPackageBot reserves a bot's place in a package and records the
// purchase that will build it, atomically. It locks the package row first, so
// two tabs are serialised and the second sees the first's reservation; the
// trigger of migration 0027 repeats the check for any other writer.
//
// The refusal is a *packages.Refusal; ErrBotInUse and ErrConflict mean what
// they mean for Begin.
func (s *Store) BeginPackageBot(ctx context.Context, p purchase.Purchase, now time.Time) error {
	if p.Package == "" || p.QuotaMB <= 0 || p.QuotaCPU <= 0 || p.Username == "" {
		return fmt.Errorf("store: a package bot needs a package, a quota and a bot username")
	}
	sealed, err := s.seal(string(p.ID), p.Settings)
	if err != nil {
		return err
	}
	return s.inTx(ctx, func(tx pgx.Tx) error {
		pk, err := scanPackage(tx.QueryRow(ctx, `select `+packageColumns+` from packages where id = $1 for update`, p.Package))
		if err != nil {
			return wrap("lock package", err)
		}
		plan, err := scanPackagePlan(tx.QueryRow(ctx, `select `+packagePlanColumns+` from package_plans where id = $1`, string(pk.Plan)))
		if err != nil {
			return wrap("read package plan", err)
		}
		var product catalog.ProductID
		if err := tx.QueryRow(ctx, `select product_id from product_versions where id = $1`, string(p.Version)).Scan(&product); err != nil {
			return wrap("read version", err)
		}
		used, err := packageUsage(ctx, tx, pk.ID)
		if err != nil {
			return err
		}
		if err := packages.Fits(plan, pk, used, product, p.QuotaMB, p.QuotaCPU, now); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `select pg_advisory_xact_lock(hashtext('creator-bot:' || lower($1)))`, p.Username); err != nil {
			return wrap("lock bot name", err)
		}
		var taken bool
		if err := tx.QueryRow(ctx, `
			select exists (select 1 from instances where lower(username) = lower($1) and desired <> 'removed')
			    or exists (select 1 from purchases where lower(username) = lower($1) and kind = 'new'
			                and state in ('requested', 'held', 'provisioning'))
			    or exists (select 1 from token_swaps where lower(to_username) = lower($1) and state = 'swapping')`,
			p.Username).Scan(&taken); err != nil {
			return wrap("check bot name", err)
		}
		if taken {
			return fmt.Errorf("store: begin package bot: %w", ErrBotInUse)
		}
		if err := s.ensureBotPlan(ctx, tx, product, p.Version); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `
			insert into purchases (id, user_id, plan_id, version_id, price_minor, price_asset, free, state,
			                       created_at, updated_at, kind, title, username, settings_enc,
			                       package_id, quota_mb, quota_cpu_millis)
			values ($1,$2,$3,$4,0,'-',true,'requested',now(),now(),'new',$5,$6,$7,$8,$9,$10)`,
			string(p.ID), string(p.User), BotPlanPrefix+string(product), string(p.Version),
			p.Title, p.Username, sealed, string(pk.ID), p.QuotaMB, p.QuotaCPU)
		return wrap("begin package bot", err)
	})
}

// BotPlanID is the hidden plan id for a product.
func BotPlanID(product catalog.ProductID) catalog.PlanID {
	return catalog.PlanID(BotPlanPrefix + string(product))
}

func (s *Store) ensureBotPlan(ctx context.Context, tx pgx.Tx, product catalog.ProductID, version catalog.VersionID) error {
	_, err := tx.Exec(ctx, `
		insert into plans (id, product_id, version_id, title, price_minor, price_asset, free, term_days,
		                   renewable, grace_period_days, archived, created_at)
		values ($1, $2, $3, 'package bot', 0, '-', true, 1, false, 0, true, now())
		on conflict (id) do nothing`, BotPlanPrefix+string(product), string(product), string(version))
	return wrap("ensure package bot plan", err)
}

// CompletePackageBot settles a package bot like CompleteWith does a purchase,
// and additionally stamps the package and its quota on the subscription and
// the instance in the same transaction.
func (s *Store) CompletePackageBot(ctx context.Context, p purchase.Purchase, sub subscription.Subscription, inst instance.Instance, defaultHost string) (purchase.Purchase, error) {
	if p.State != purchase.StateCompleted || p.Package == "" || p.Subscription != sub.ID || inst.Subscription != sub.ID {
		return purchase.Purchase{}, fmt.Errorf("store: complete package bot %q: the purchase, subscription and instance disagree", p.ID)
	}
	var out purchase.Purchase
	err := s.inTx(ctx, func(tx pgx.Tx) error {
		if err := insertSubscription(ctx, tx, sub); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `update subscriptions set package_id = $2 where id = $1`, string(sub.ID), p.Package); err != nil {
			return wrap("stamp subscription package", err)
		}
		if err := insertInstance(ctx, tx, inst); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `update instances set package_id = $2, quota_mb = $3, quota_cpu_millis = $4 where id = $1`,
			string(inst.ID), p.Package, p.QuotaMB, p.QuotaCPU); err != nil {
			return wrap("stamp instance package", err)
		}
		if defaultHost != "" {
			if err := insertDefaultDomain(ctx, tx, string(inst.ID), defaultHost, inst.CreatedAt); err != nil {
				return err
			}
		}
		p2, err := s.scanPurchase(tx.QueryRow(ctx, `
			update purchases set state = 'completed', subscription_id = $2
			 where id = $1 and state = 'provisioning' returning `+purchaseColumns, string(p.ID), string(sub.ID)))
		if errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("store: purchase %q: %w", p.ID, ErrStateMoved)
		}
		if err != nil {
			return wrap("complete package bot", err)
		}
		out = p2
		return nil
	})
	return out, err
}

// PackageOf reports the package an instance lives in ("" when none) together
// with the owner, for the customer-facing checks.
func (s *Store) PackageOf(ctx context.Context, inst instance.ID) (packages.ID, error) {
	var pk *string
	err := s.pool.QueryRow(ctx, `select package_id from instances where id = $1`, string(inst)).Scan(&pk)
	if err != nil {
		return "", wrap("package of instance", err)
	}
	if pk == nil {
		return "", nil
	}
	return packages.ID(*pk), nil
}

// Products lists every product, oldest first (package plans refer to them).
func (s *Store) Products(ctx context.Context) ([]catalog.Product, error) {
	rows, err := s.pool.Query(ctx, `select id, slug, title, description, archived, created_at from products order by created_at, id`)
	if err != nil {
		return nil, wrap("list products", err)
	}
	defer rows.Close()
	var out []catalog.Product
	for rows.Next() {
		var p catalog.Product
		if err := rows.Scan(&p.ID, &p.Slug, &p.Title, &p.Description, &p.Archived, &p.CreatedAt); err != nil {
			return nil, wrap("list products", err)
		}
		out = append(out, p)
	}
	return out, wrap("list products", rows.Err())
}
