// Package store is creator's durable state, on Postgres, with pgx and
// hand-written SQL.
//
// The same rule as the wallet's store, for the same reason: no ORM. The
// invariants that matter here are constraints, triggers and partial unique
// indexes — "one live purchase of a plan per user", "a completed purchase
// carries a subscription", "a published price is never edited". None of those
// can be expressed as a struct tag, and an AutoMigrate that does not know about
// them can drop them.
//
// migrations/0001_creator.sql and 0002_placement.sql are the source of truth
// for the schema. This package writes to it; it never defines it.
//
// # Where the care is
//
// Almost all of this file is ordinary reading and writing. The part worth
// reading closely is purchases.go, because a purchase is the only thing here
// that spends someone's money. Two rules govern it:
//
//   - a state change is a guarded UPDATE — `where id = $1 and state = $from` —
//     never a read in Go followed by a blind write. Two saga runners that both
//     picked up the same held purchase would otherwise both capture it.
//   - the facts a state implies are written in the same transaction as the
//     state. A completed purchase, its subscription and its instance land
//     together or not at all.
package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	moneyv1 "github.com/mrjvadi/platform-contracts/money/v1"

	"github.com/mrjvadi/creator/internal/catalog"
)

// ErrNotFound reports a row that is not there.
var ErrNotFound = errors.New("store: not found")

// ErrConflict reports a write the schema refused because something equivalent
// already exists — a duplicate slug, a second in-flight purchase of a plan.
var ErrConflict = errors.New("store: conflicts with what is already stored")

// ErrBotInUse reports that the Telegram bot a purchase names already has a
// live instance, or a purchase on its way to one (0013).
var ErrBotInUse = errors.New("store: this bot already has a live instance or a purchase in flight")

// ErrStateMoved reports a guarded update that matched no row because the
// purchase is no longer in the state the caller read it in.
//
// This is not an error in the ordinary sense. It is the expected answer when
// two runners pick up the same purchase: one wins, the other is told to stop.
var ErrStateMoved = errors.New("store: the purchase has already moved on")

// Store is creator's state backed by Postgres.
type Store struct {
	pool        *pgxpool.Pool
	settingsKey []byte // nil: settings cannot be stored
}

// Open connects and verifies the connection.
func Open(ctx context.Context, dsn string) (*Store, error) {
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		return nil, fmt.Errorf("store: connect: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("store: ping: %w", err)
	}
	if err := checkRuntimeRole(ctx, pool); err != nil {
		pool.Close()
		return nil, err
	}
	return &Store{pool: pool}, nil
}

// WithSettingsKey gives the store the 32-byte key that encrypts renters'
// settings at rest (the bot token lives there). Without it, a purchase
// carrying settings is refused rather than stored in the clear (G-32).
func (s *Store) WithSettingsKey(key []byte) (*Store, error) {
	if len(key) != 32 {
		return nil, fmt.Errorf("store: the settings key must be 32 bytes, got %d", len(key))
	}
	s.settingsKey = append([]byte(nil), key...)
	return s, nil
}

// FromPool wraps an existing pool, for tests and for a service that owns its
// own pool lifecycle.
func FromPool(pool *pgxpool.Pool) *Store { return &Store{pool: pool} }

// Close releases the pool.
func (s *Store) Close() { s.pool.Close() }

// Pool exposes the underlying pool for callers that need it, such as a health
// check that wants to ping without going through a query here.
func (s *Store) Pool() *pgxpool.Pool { return s.pool }

// ── error translation ──────────────────────────────────────────────────────

// wrap turns a pgx error into one of this package's, keeping the database's own
// message. A caller deciding what to tell a buyer needs to distinguish "you
// already have this in flight" from "the database is down", and a bare error
// string does not let it.
func wrap(op string, err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("store: %s: %w", op, ErrNotFound)
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch pgErr.Code {
		case "23505": // unique_violation
			switch pgErr.ConstraintName {
			case "instances_one_live_per_bot", "purchases_one_in_flight_per_bot":
				return fmt.Errorf("store: %s: %w (%s)", op, ErrBotInUse, pgErr.ConstraintName)
			}
			return fmt.Errorf("store: %s: %w (%s)", op, ErrConflict, pgErr.ConstraintName)
		case "23514", "23503", "23502": // check, foreign key, not null
			if pgErr.ConstraintName == "migration_not_prepared" {
				return fmt.Errorf("store: %s: %w", op, ErrNotPrepared)
			}
			// A constraint the database enforces and Go also checks. Reaching
			// here means the two disagree, which is worth saying loudly rather
			// than folding into a generic failure.
			return fmt.Errorf("store: %s: the database refused this write: %s (%s)",
				op, pgErr.Message, pgErr.ConstraintName)
		}
	}
	return fmt.Errorf("store: %s: %w", op, err)
}

// ── prices ─────────────────────────────────────────────────────────────────

// price rebuilds a Positive from the two columns that store one.
//
// Minor units and their asset are always read together. A bigint on its own
// does not say whether 5000000000 is five TON or five credits, and a service
// that guesses is a service that will eventually guess wrong.
func price(minor int64, asset string) (moneyv1.Positive, error) {
	p, err := moneyv1.NewPositive(moneyv1.Asset(asset), minor)
	if err != nil {
		return moneyv1.Positive{}, fmt.Errorf("store: stored price is not a valid amount: %w", err)
	}
	return p, nil
}

// priceOrFree reads a stored price, which is the zero Positive for a free
// plan or purchase and must be a real amount otherwise.
func priceOrFree(minor int64, asset string, free bool) (moneyv1.Positive, error) {
	if free {
		if minor != 0 {
			return moneyv1.Positive{}, fmt.Errorf("store: a free row carries a price of %d", minor)
		}
		return moneyv1.Positive{}, nil
	}
	return price(minor, asset)
}

// priceColumns are what a Positive (or the zero value, for free) is stored as.
func priceColumns(p moneyv1.Positive, free bool) (int64, string) {
	if free {
		return 0, "-"
	}
	return p.Minor(), string(p.Asset())
}

// ── transactions ───────────────────────────────────────────────────────────

// inTx runs fn inside a transaction, committing on success and rolling back on
// any error or panic.
func (s *Store) inTx(ctx context.Context, fn func(pgx.Tx) error) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("store: begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if err := fn(tx); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("store: commit: %w", err)
	}
	return nil
}

// ── catalog ────────────────────────────────────────────────────────────────

// SaveProduct inserts or updates a product. The slug and title may change; the
// id never does.
func (s *Store) SaveProduct(ctx context.Context, p catalog.Product) error {
	if err := p.Validate(); err != nil {
		return err
	}
	_, err := s.pool.Exec(ctx, `
		insert into products (id, slug, title, description, archived, created_at)
		values ($1, $2, $3, $4, $5, $6)
		on conflict (id) do update
		   set slug = excluded.slug, title = excluded.title, description = excluded.description, archived = excluded.archived`,
		string(p.ID), p.Slug, p.Title, p.Description, p.Archived, p.CreatedAt)
	return wrap("save product", err)
}

// Product reads one product.
func (s *Store) Product(ctx context.Context, id catalog.ProductID) (catalog.Product, error) {
	var p catalog.Product
	err := s.pool.QueryRow(ctx,
		`select id, slug, title, description, archived, created_at from products where id = $1`, string(id)).
		Scan(&p.ID, &p.Slug, &p.Title, &p.Description, &p.Archived, &p.CreatedAt)
	if err != nil {
		return catalog.Product{}, wrap("read product", err)
	}
	return p, nil
}

// SaveVersion inserts or updates a version. Its artifact reference may be
// corrected before release; releasing it is a separate call.
func (s *Store) SaveVersion(ctx context.Context, v catalog.ProductVersion) error {
	if err := v.Validate(); err != nil {
		return err
	}
	_, err := s.pool.Exec(ctx, `
		insert into product_versions (id, product_id, version, artifact_ref, memory_mb, released, security, notes, created_at, fix)
		values ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
		on conflict (id) do update
		   set artifact_ref = excluded.artifact_ref, memory_mb = excluded.memory_mb,
		       released = excluded.released, security = excluded.security, notes = excluded.notes,
		       fix = case when product_versions.released_at is null then excluded.fix else product_versions.fix end`,
		string(v.ID), string(v.Product), v.Version, v.ArtifactRef, v.MemoryMB, v.Released, v.Security, v.Notes, v.CreatedAt, v.Fix && !v.Security)
	return wrap("save version", err)
}

// Version reads one version.
func (s *Store) Version(ctx context.Context, id catalog.VersionID) (catalog.ProductVersion, error) {
	var v catalog.ProductVersion
	err := s.pool.QueryRow(ctx, `
		select id, product_id, version, artifact_ref, memory_mb, released, security, notes, created_at, fix
		  from product_versions where id = $1`, string(id)).
		Scan(&v.ID, &v.Product, &v.Version, &v.ArtifactRef, &v.MemoryMB, &v.Released, &v.Security, &v.Notes, &v.CreatedAt, &v.Fix)
	if err != nil {
		return catalog.ProductVersion{}, wrap("read version", err)
	}
	return v, nil
}

// SavePlan inserts a plan, or updates the parts of one that may change.
//
// The version may move: pointing a plan at a newer release is how a release
// reaches customers — new buyers get it at once, existing ones when they
// renew (subscriptions pin the version they were sold). Price and term may
// not, see below.
//
// Price and term are written on the update too, even though they may not
// change. That is deliberate: it puts them in front of the trigger that refuses
// to move them, so a caller that tries to reprice a published plan gets an
// error. Leaving them out of the SET would have been safe in the sense that the
// price would not move — and a lie, because the call would report success while
// the buyer kept seeing the old number. A subscription already sold has to keep
// saying what it was sold at; repricing means archiving this plan and
// publishing another.
func (s *Store) SavePlan(ctx context.Context, p catalog.Plan) error {
	if err := p.Validate(); err != nil {
		return err
	}
	minor, asset := priceColumns(p.Price, p.Free)
	_, err := s.pool.Exec(ctx, `
		insert into plans (id, product_id, version_id, title,
		                   price_minor, price_asset, free,
		                   term_days, renewable, grace_period_days, archived, created_at, region, max_domains, server_tags, max_per_user, traffic_bytes)
		values ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17)
		on conflict (id) do update
		   set title = excluded.title,
		       version_id = excluded.version_id,
		       price_minor = excluded.price_minor,
		       price_asset = excluded.price_asset,
		       free = excluded.free,
		       term_days = excluded.term_days,
		       renewable = excluded.renewable,
		       grace_period_days = excluded.grace_period_days,
		       archived = excluded.archived,
		       region = excluded.region,
		       max_domains = excluded.max_domains,
		       server_tags = excluded.server_tags,
		       max_per_user = excluded.max_per_user,
		       traffic_bytes = excluded.traffic_bytes`,
		string(p.ID), string(p.Product), string(p.Version), p.Title,
		minor, asset, p.Free,
		p.Term.Days, p.Renewable, p.GracePeriodDays, p.Archived, p.CreatedAt, p.Region, p.MaxDomains, tagsOrEmpty(p.ServerTags), p.MaxPerUser, p.TrafficBytes)
	return wrap("save plan", err)
}

const planColumns = `p.id, p.product_id, p.version_id, p.title,
	p.price_minor, p.price_asset, p.free,
	p.term_days, p.renewable, p.grace_period_days, p.archived, p.created_at, p.region, p.max_domains, p.server_tags, p.max_per_user, p.traffic_bytes`

func scanPlan(row pgx.Row) (catalog.Plan, error) {
	var (
		pl       catalog.Plan
		minor    int64
		asset    string
		termDays int
	)
	if err := row.Scan(&pl.ID, &pl.Product, &pl.Version, &pl.Title,
		&minor, &asset, &pl.Free, &termDays, &pl.Renewable, &pl.GracePeriodDays,
		&pl.Archived, &pl.CreatedAt, &pl.Region, &pl.MaxDomains, &pl.ServerTags, &pl.MaxPerUser, &pl.TrafficBytes); err != nil {
		return catalog.Plan{}, err
	}
	pr, err := priceOrFree(minor, asset, pl.Free)
	if err != nil {
		return catalog.Plan{}, err
	}
	pl.Price = pr
	pl.Term = catalog.Term{Days: termDays}
	return pl, nil
}

// Plan reads one plan.
func (s *Store) Plan(ctx context.Context, id catalog.PlanID) (catalog.Plan, error) {
	pl, err := scanPlan(s.pool.QueryRow(ctx,
		`select `+planColumns+` from plans p where p.id = $1`, string(id)))
	if err != nil {
		return catalog.Plan{}, wrap("read plan", err)
	}
	return pl, nil
}

// PlansFor lists a product's plans. Archived ones are left out unless asked
// for, because the common question is "what can I buy".
func (s *Store) PlansFor(ctx context.Context, product catalog.ProductID, includeArchived bool) ([]catalog.Plan, error) {
	rows, err := s.pool.Query(ctx,
		`select `+planColumns+` from plans p
		  where p.product_id = $1 and ($2 or not p.archived)
		  order by p.created_at`, string(product), includeArchived)
	if err != nil {
		return nil, wrap("list plans", err)
	}
	defer rows.Close()

	var out []catalog.Plan
	for rows.Next() {
		pl, err := scanPlan(rows)
		if err != nil {
			return nil, wrap("list plans", err)
		}
		out = append(out, pl)
	}
	return out, wrap("list plans", rows.Err())
}

// Offer reads a plan together with the product and version it sells, in one
// query.
//
// This is what the purchase path asks for, and it asks for all three because
// Offer.Sellable checks all three. Reading them in three round trips would
// leave a window where the plan is still live and the product has just been
// archived, and the check would pass on a stale picture.
func (s *Store) Offer(ctx context.Context, id catalog.PlanID) (catalog.Offer, error) {
	var (
		o        catalog.Offer
		minor    int64
		asset    string
		termDays int
	)
	err := s.pool.QueryRow(ctx, `
		select pr.id, pr.slug, pr.title, pr.description, pr.archived, pr.created_at,
		       v.id, v.product_id, v.version, v.artifact_ref, v.memory_mb, v.released, v.created_at,
		       `+planColumns+`
		  from plans p
		  join products pr on pr.id = p.product_id
		  join product_versions v on v.id = p.version_id
		 where p.id = $1`, string(id)).
		Scan(&o.Product.ID, &o.Product.Slug, &o.Product.Title, &o.Product.Description, &o.Product.Archived, &o.Product.CreatedAt,
			&o.Version.ID, &o.Version.Product, &o.Version.Version, &o.Version.ArtifactRef, &o.Version.MemoryMB,
			&o.Version.Released, &o.Version.CreatedAt,
			&o.Plan.ID, &o.Plan.Product, &o.Plan.Version, &o.Plan.Title,
			&minor, &asset, &o.Plan.Free, &termDays, &o.Plan.Renewable, &o.Plan.GracePeriodDays,
			&o.Plan.Archived, &o.Plan.CreatedAt, &o.Plan.Region, &o.Plan.MaxDomains, &o.Plan.ServerTags, &o.Plan.MaxPerUser, &o.Plan.TrafficBytes)
	if err != nil {
		return catalog.Offer{}, wrap("read offer", err)
	}
	pr, err := priceOrFree(minor, asset, o.Plan.Free)
	if err != nil {
		return catalog.Offer{}, err
	}
	o.Plan.Price = pr
	o.Plan.Term = catalog.Term{Days: termDays}
	return o, nil
}
