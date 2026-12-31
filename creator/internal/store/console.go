package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
	moneyv1 "github.com/mrjvadi/platform-contracts/money/v1"

	"github.com/mrjvadi/creator/internal/catalog"
	"github.com/mrjvadi/creator/internal/instance"
	"github.com/mrjvadi/creator/internal/purchase"
	"github.com/mrjvadi/creator/internal/subscription"
)

// What the customer console and the platform admin read and write.

// ErrInvalid reports input refused before the database saw it.
var ErrInvalid = errors.New("invalid")

// ── renewals ───────────────────────────────────────────────────────────────

// Renew settles a renewal purchase: the extended term and the purchase's
// completion, in one transaction. The purchase must be held (the money is
// reserved) and name this subscription.
//
// A renewal changes nothing about WHICH release a bot runs (UPGRADE-CHOICE.md
// R3): it writes neither instances.version_id nor subscriptions.version_id,
// and it queues no upgrade. The version belongs to the customer; only they
// (SetInstanceVersion), or a security rollout, move it. An earlier version of
// this function moved the subscription's release and queued a 'renewal'
// rollout; both are gone.
func (s *Store) Renew(ctx context.Context, p purchase.Purchase, sub subscription.Subscription) (purchase.Purchase, error) {
	switch {
	case p.Kind != purchase.KindRenewal:
		return purchase.Purchase{}, fmt.Errorf("store: renew: purchase %q is not a renewal", p.ID)
	case p.State != purchase.StateCompleted:
		return purchase.Purchase{}, fmt.Errorf("store: renew: purchase %q is %s, not completed", p.ID, p.State)
	case p.Renews != sub.ID || p.Subscription != sub.ID:
		return purchase.Purchase{}, fmt.Errorf("store: renew: purchase %q renews %q but subscription %q was supplied", p.ID, p.Renews, sub.ID)
	case sub.Plan != p.Plan:
		return purchase.Purchase{}, fmt.Errorf("store: renew: plan mismatch on %q", p.ID)
	}
	var out purchase.Purchase
	err := s.inTx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `
			update subscriptions
			   set expires_at = $2, grace_until = $3, renewals = $4
			 where id = $1`,
			string(sub.ID), sub.ExpiresAt, sub.GraceUntil, sub.Renewals); err != nil {
			return wrap("renew subscription", err)
		}
		p2, err := s.scanPurchase(tx.QueryRow(ctx, `
			update purchases
			   set state = 'completed', subscription_id = $2
			 where id = $1 and state = 'held'
			returning `+purchaseColumns, string(p.ID), string(sub.ID)))
		if err == pgx.ErrNoRows {
			return fmt.Errorf("store: purchase %q: %w", p.ID, ErrStateMoved)
		}
		if err != nil {
			return wrap("complete renewal", err)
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

// ── catalogue ──────────────────────────────────────────────────────────────

// Offers lists everything for sale: each live product with its live plans,
// each plan resolved to the version it sells. Archived and unreleased things
// are left out — this is the shop window, not the inventory.
func (s *Store) Offers(ctx context.Context) ([]catalog.Offer, error) {
	rows, err := s.pool.Query(ctx, `
		select pr.id, pr.slug, pr.title, pr.description, pr.archived, pr.created_at,
		       v.id, v.product_id, v.version, v.artifact_ref, v.memory_mb, v.released, v.created_at,
		       `+planColumns+`
		  from plans p
		  join products pr on pr.id = p.product_id
		  join product_versions v on v.id = p.version_id
		 where not pr.archived and not p.archived and v.released
		 order by pr.created_at, p.free desc, p.price_minor, p.created_at`)
	if err != nil {
		return nil, wrap("list offers", err)
	}
	defer rows.Close()
	var out []catalog.Offer
	for rows.Next() {
		var (
			o        catalog.Offer
			minor    int64
			asset    string
			termDays int
		)
		if err := rows.Scan(&o.Product.ID, &o.Product.Slug, &o.Product.Title, &o.Product.Description, &o.Product.Archived, &o.Product.CreatedAt,
			&o.Version.ID, &o.Version.Product, &o.Version.Version, &o.Version.ArtifactRef, &o.Version.MemoryMB, &o.Version.Released, &o.Version.CreatedAt,
			&o.Plan.ID, &o.Plan.Product, &o.Plan.Version, &o.Plan.Title,
			&minor, &asset, &o.Plan.Free, &termDays, &o.Plan.Renewable, &o.Plan.GracePeriodDays,
			&o.Plan.Archived, &o.Plan.CreatedAt, &o.Plan.Region, &o.Plan.MaxDomains, &o.Plan.ServerTags, &o.Plan.MaxPerUser, &o.Plan.TrafficBytes); err != nil {
			return nil, wrap("list offers", err)
		}
		pr, err := priceOrFree(minor, asset, o.Plan.Free)
		if err != nil {
			return nil, err
		}
		o.Plan.Price = pr
		o.Plan.Term = catalog.Term{Days: termDays}
		out = append(out, o)
	}
	return out, wrap("list offers", rows.Err())
}

// ── instances as a person sees them ────────────────────────────────────────

// Owned is an instance together with what it was sold as: the subscription
// (for expiry), the plan (for price and renewability) and the product.
type Owned struct {
	Instance     instance.Instance
	Subscription subscription.Subscription
	Plan         catalog.Plan
	Product      catalog.Product
	Version      catalog.ProductVersion

	// PublicHost is the instance's canonical host, or "" when it has none
	// (the feature is off, or the instance predates it).
	PublicHost string

	// PrevVersion is the release name it ran before its last successful
	// upgrade, "" if it was never upgraded. Upgrade is its latest upgrade
	// attempt when that is pending, in flight or ended badly, else nil.
	PrevVersion string
	Upgrade     *creatorv1.InstanceUpgrade
}

// ownedInstanceColumns is instanceColumns with the table named, for the join.
const ownedInstanceColumns = `i.id, i.subscription_id, i.product_id, i.version_id,
	coalesce(i.server_id, ''), i.desired, i.observed, i.observed_at, coalesce(i.failure_reason, ''),
	i.created_at, i.updated_at, i.title, i.username, i.free, i.platform_slots, i.admin_url, i.public_upstream, i.public_id::text`

const ownedSelect = `
	select ` + ownedInstanceColumns + `,
	       s.id, s.user_id, s.plan_id, s.version_id, s.started_at, s.expires_at, s.grace_until, s.renewals, s.cancelled_at,
	       ` + planColumns + `,
	       pr.id, pr.slug, pr.title, pr.description, pr.archived, pr.created_at,
	       v.id, v.product_id, v.version, v.artifact_ref, v.memory_mb, v.released, v.created_at,
	       coalesce((select d.host from instance_domains d where d.instance_id = i.id and d.canonical), ''),
	       coalesce(pv.version, ''), lu.rollout_id, lu.kind, lu.state, lu.target, lu.reason, lu.phase, lu.at
	  from instances i
	  join subscriptions s on s.id = i.subscription_id
	  join plans p on p.id = s.plan_id
	  join products pr on pr.id = i.product_id
	  join product_versions v on v.id = i.version_id
	  left join product_versions pv on pv.id = i.prev_version_id
	  left join lateral (
	      select ri.rollout_id, r.kind, ri.state, tv.version as target, coalesce(ri.reason, '') as reason,
	             coalesce(ri.phase, '') as phase, ri.updated_at as at
	        from rollout_items ri
	        join rollouts r on r.id = ri.rollout_id
	        join product_versions tv on tv.id = ri.to_version_id
	       where ri.instance_id = i.id
	       order by ri.updated_at desc, ri.id desc limit 1) lu on true`

func scanOwned(row pgx.Row) (Owned, error) {
	var (
		o                                                       Owned
		observedAt                                              *time.Time
		cancelled                                               *time.Time
		upRollout, upKind, upState, upTarget, upReason, upPhase *string
		upAt                                                    *time.Time
		minor                                                   int64
		asset                                                   string
		termDays                                                int
	)
	i := &o.Instance
	sb := &o.Subscription
	pl := &o.Plan
	if err := row.Scan(&i.ID, &i.Subscription, &i.Product, &i.Version, &i.Server,
		&i.Desired, &i.Observed, &observedAt, &i.FailureReason,
		&i.CreatedAt, &i.UpdatedAt, &i.Title, &i.Username, &i.Free, &i.PlatformSlots, &i.AdminURL, &i.PublicUpstream, &i.PublicID,
		&sb.ID, &sb.User, &sb.Plan, &sb.Version, &sb.StartedAt, &sb.ExpiresAt, &sb.GraceUntil, &sb.Renewals, &cancelled,
		&pl.ID, &pl.Product, &pl.Version, &pl.Title, &minor, &asset, &pl.Free, &termDays, &pl.Renewable, &pl.GracePeriodDays, &pl.Archived, &pl.CreatedAt, &pl.Region, &pl.MaxDomains, &pl.ServerTags, &pl.MaxPerUser, &pl.TrafficBytes,
		&o.Product.ID, &o.Product.Slug, &o.Product.Title, &o.Product.Description, &o.Product.Archived, &o.Product.CreatedAt,
		&o.Version.ID, &o.Version.Product, &o.Version.Version, &o.Version.ArtifactRef, &o.Version.MemoryMB, &o.Version.Released, &o.Version.CreatedAt,
		&o.PublicHost,
		&o.PrevVersion, &upRollout, &upKind, &upState, &upTarget, &upReason, &upPhase, &upAt,
	); err != nil {
		return Owned{}, err
	}
	if upState != nil {
		switch creatorv1.ItemState(*upState) {
		case creatorv1.ItemPending, creatorv1.ItemUpgrading, creatorv1.ItemRolledBack, creatorv1.ItemFailed:
			o.Upgrade = &creatorv1.InstanceUpgrade{
				Rollout: *upRollout, Kind: creatorv1.RolloutKind(*upKind), State: creatorv1.ItemState(*upState),
				Target: *upTarget, Reason: *upReason, Phase: *upPhase, At: timeOrZero(upAt),
			}
		}
	}
	i.ObservedAt = timeOrZero(observedAt)
	sb.CancelledAt = timeOrZero(cancelled)
	pr, err := priceOrFree(minor, asset, pl.Free)
	if err != nil {
		return Owned{}, err
	}
	pl.Price = pr
	pl.Term = catalog.Term{Days: termDays}
	return o, nil
}

// InstancesFor lists a person's instances, newest first.
func (s *Store) InstancesFor(ctx context.Context, user subscription.UserID) ([]Owned, error) {
	rows, err := s.pool.Query(ctx, ownedSelect+` where s.user_id = $1 order by i.created_at desc`, string(user))
	if err != nil {
		return nil, wrap("list instances for user", err)
	}
	defer rows.Close()
	out := []Owned{}
	for rows.Next() {
		o, err := scanOwned(rows)
		if err != nil {
			return nil, wrap("list instances for user", err)
		}
		out = append(out, o)
	}
	return out, wrap("list instances for user", rows.Err())
}

// Owned reads one instance with its context, or ErrNotFound.
func (s *Store) Owned(ctx context.Context, id instance.ID) (Owned, error) {
	o, err := scanOwned(s.pool.QueryRow(ctx, ownedSelect+` where i.id = $1`, string(id)))
	if err != nil {
		return Owned{}, wrap("read instance", err)
	}
	return o, nil
}

// likePattern turns a free-text query into a case-insensitive "contains"
// pattern for ILIKE, with the LIKE metacharacters made literal: a search for
// "50%" or "a_b" finds exactly that, not "everything" or "a?b".
func likePattern(q string) string {
	q = strings.TrimSpace(q)
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return "%" + r.Replace(q) + "%"
}

// InstanceFilter narrows the operator's instance list. Status is a console
// Health word; Now and MaxAge are the clock and the staleness limit the view
// uses, so the filter and the row can never disagree.
type InstanceFilter struct {
	Server string
	Query  string
	Status string
	Now    time.Time
	MaxAge time.Duration
}

// Health words, mirrored from the api view. healthSQL must stay equivalent to
// instance.Instance.Health plus api.health; a test compares them row by row.
const (
	HealthHealthy   = "healthy"
	HealthStarting  = "starting"
	HealthUnhealthy = "unhealthy"
	HealthStopped   = "stopped"
	HealthUnknown   = "unknown"
)

// ValidHealth reports whether s is a Health word.
func ValidHealth(s string) bool {
	switch s {
	case HealthHealthy, HealthStarting, HealthUnhealthy, HealthStopped, HealthUnknown:
		return true
	}
	return false
}

// healthSQL computes the console's Health word in SQL. $1 is now, $2 the
// maximum age of a report in seconds.
const healthSQL = `(case
	when i.desired in ('stopped', 'removed') then 'stopped'
	when i.observed = 'unknown' or i.observed_at is null
	  or extract(epoch from ($1::timestamptz - i.observed_at)) > $2::float8 then 'unknown'
	when i.desired = 'running' and i.observed = 'running' then 'healthy'
	when i.desired = 'running' and i.observed = 'provisioning' then 'starting'
	else 'unhealthy' end)`

// AllInstances lists instances, newest first, for the platform admin. Total is
// the count after the filter, not the size of the table.
func (s *Store) AllInstances(ctx context.Context, f InstanceFilter, limit, offset int) ([]Owned, int, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}
	if f.Status != "" && !ValidHealth(f.Status) {
		return nil, 0, fmt.Errorf("store: unknown health %q: %w", f.Status, ErrInvalid)
	}
	where := ` where ($3 = '' or ` + healthSQL + ` = $3)
	   and ($4 = '' or i.title ilike $4 or i.username ilike $4 or s.user_id ilike $4
	        or i.id ilike $4 or p.title ilike $4)
 and ($5 = '' or i.server_id = $5)`
	pattern := ""
	if strings.TrimSpace(f.Query) != "" {
		pattern = likePattern(f.Query)
	}
	args := []any{f.Now, f.MaxAge.Seconds(), f.Status, pattern, f.Server}
	var total int
	if err := s.pool.QueryRow(ctx, `select count(*) from instances i
		join subscriptions s on s.id = i.subscription_id
		join plans p on p.id = s.plan_id`+where, args...).Scan(&total); err != nil {
		return nil, 0, wrap("count instances", err)
	}
	rows, err := s.pool.Query(ctx, ownedSelect+where+` order by i.created_at desc, i.id limit $6 offset $7`,
		append(args, limit, offset)...)
	if err != nil {
		return nil, 0, wrap("list instances", err)
	}
	defer rows.Close()
	out := []Owned{}
	for rows.Next() {
		o, err := scanOwned(rows)
		if err != nil {
			return nil, 0, wrap("list instances", err)
		}
		out = append(out, o)
	}
	return out, total, wrap("list instances", rows.Err())
}

// PurchaseFilter narrows the operator's purchase list.
type PurchaseFilter struct {
	Query string
	State string
}

// AllPurchases lists purchases, newest first, for the platform admin. Total is
// the count after the filter.
func (s *Store) AllPurchases(ctx context.Context, f PurchaseFilter, limit, offset int) ([]purchase.Purchase, int, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}
	if f.State != "" {
		switch purchase.State(f.State) {
		case purchase.StateRequested, purchase.StateHeld, purchase.StateProvisioning,
			purchase.StateCompleted, purchase.StateRefused, purchase.StateFailed:
		default:
			return nil, 0, fmt.Errorf("store: unknown purchase state %q: %w", f.State, ErrInvalid)
		}
	}
	pattern := ""
	if strings.TrimSpace(f.Query) != "" {
		pattern = likePattern(f.Query)
	}
	where := ` where ($1 = '' or state::text = $1)
	   and ($2 = '' or id ilike $2 or user_id ilike $2 or title ilike $2
	        or username ilike $2 or coalesce(instance_id, '') ilike $2
	        or coalesce((select pl.title from plans pl where pl.id = purchases.plan_id), '') ilike $2)`
	from := ` from purchases`
	args := []any{f.State, pattern}
	var total int
	if err := s.pool.QueryRow(ctx, `select count(*)`+from+where, args...).Scan(&total); err != nil {
		return nil, 0, wrap("count purchases", err)
	}
	rows, err := s.pool.Query(ctx, `select `+purchaseColumns+from+where+
		` order by created_at desc, id limit $3 offset $4`, append(args, limit, offset)...)
	if err != nil {
		return nil, 0, wrap("list purchases", err)
	}
	list, err := s.collectPurchases(rows)
	return list, total, err
}

// Counts is the platform admin's dashboard.
type Counts struct {
	Instances, Running, Unhealthy int
	Users                         int
	PurchasesToday, Purchases7d   int
	PendingTopups                 int
	Servers, ServersDraining      int
}

// Counts counts.
func (s *Store) Counts(ctx context.Context) (Counts, error) {
	var c Counts
	err := s.pool.QueryRow(ctx, `
		select (select count(*) from instances),
		       (select count(*) from instances where observed = 'running' and desired = 'running'),
		       (select count(*) from instances where observed <> 'running' and desired = 'running'),
		       (select count(distinct user_id) from (`+userActivity+`) activity where `+telegramUser+`),
		       (select count(*) from purchases where created_at > date_trunc('day', now())),
		       (select count(*) from purchases where created_at > now() - interval '7 days'),
		       (select count(*) from topups where state in ('pending', 'crediting')),
		       (select count(*) from servers),
		       (select count(*) from servers where draining or placement_paused)`).
		Scan(&c.Instances, &c.Running, &c.Unhealthy, &c.Users, &c.PurchasesToday, &c.Purchases7d, &c.PendingTopups, &c.Servers, &c.ServersDraining)
	return c, wrap("counts", err)
}

// ── top-ups ────────────────────────────────────────────────────────────────

// Topup is a request to add money to a wallet.
type Topup struct {
	ID        int64
	User      subscription.UserID
	Amount    moneyv1.Positive
	Method    string
	Reference string
	Memo      string // "TP-XXXXXXXX" (older rows: "TP-<uuid>"): what the payer writes in the transfer comment
	State     string // pending, approved, rejected
	Note      string
	DecidedBy string
	DecidedAt time.Time
	CreatedAt time.Time
	// Source is the wallet party the credit is taken from, fixed when the
	// approval is claimed; "" before that, and on a claim made before
	// migration 0012 (credited from the treasury).
	Source string
}

const (
	TopupPending = "pending"
	// TopupCrediting is an approval in flight: claimed, wallet credit not yet
	// recorded. It is undecided (no decided_at) and cannot be rejected.
	TopupCrediting = "crediting"
	TopupApproved  = "approved"
	TopupRejected  = "rejected"
)

// TransferKey is the wallet idempotency key for crediting this top-up:
// derived, so a retried approval credits once.
func (t Topup) TransferKey() string { return fmt.Sprintf("topup:%d", t.ID) }

const topupColumns = `id, user_id, amount_minor, amount_asset, method, reference, memo, state, note, decided_by, decided_at, created_at, coalesce(source_account, '')`

func scanTopup(row pgx.Row) (Topup, error) {
	var (
		t       Topup
		minor   int64
		asset   string
		decided *time.Time
	)
	if err := row.Scan(&t.ID, &t.User, &minor, &asset, &t.Method, &t.Reference, &t.Memo, &t.State, &t.Note, &t.DecidedBy, &decided, &t.CreatedAt, &t.Source); err != nil {
		return Topup{}, err
	}
	pr, err := price(minor, asset)
	if err != nil {
		return Topup{}, err
	}
	t.Amount = pr
	t.DecidedAt = timeOrZero(decided)
	return t, nil
}

// RequestTopup records a request.
func (s *Store) RequestTopup(ctx context.Context, user subscription.UserID, amount moneyv1.Positive, method, reference string) (Topup, error) {
	if user == "" || method == "" {
		return Topup{}, fmt.Errorf("store: a top-up needs a user and a method: %w", ErrInvalid)
	}
	if err := amount.Validate(); err != nil {
		return Topup{}, fmt.Errorf("store: top-up amount: %w", ErrInvalid)
	}
	// The memo is 40 random bits, so two requests can collide; the unique
	// index decides and we draw again.
	var (
		t   Topup
		err error
	)
	for attempt := 0; attempt < memoAttempts; attempt++ {
		t, err = scanTopup(s.pool.QueryRow(ctx, `
		insert into topups (user_id, amount_minor, amount_asset, method, reference, memo)
		values ($1, $2, $3, $4, $5, $6) returning `+topupColumns,
			string(user), amount.Minor(), string(amount.Asset()), method, reference, newMemo()))
		if !errors.Is(err, ErrConflict) || !strings.Contains(err.Error(), "topups_memo") {
			break
		}
	}
	return t, wrap("request topup", err)
}

// TopupsFor lists a person's requests, newest first.
func (s *Store) TopupsFor(ctx context.Context, user subscription.UserID, limit int) ([]Topup, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := s.pool.Query(ctx, `select `+topupColumns+` from topups where user_id = $1 order by id desc limit $2`, string(user), limit)
	if err != nil {
		return nil, wrap("list topups", err)
	}
	return collectTopups(rows)
}

// TopupFilter narrows the admin's top-up list.
type TopupFilter struct {
	PendingOnly bool
	Query       string // user id, reference or memo
}

// Topups lists requests for the admin: pending ones first, then the rest.
// Total is the count after the filter. Limit defaults to 50 and is capped at
// 200.
func (s *Store) Topups(ctx context.Context, f TopupFilter, limit, offset int) ([]Topup, int, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}
	pattern := ""
	if strings.TrimSpace(f.Query) != "" {
		pattern = likePattern(f.Query)
	}
	where := ` where (not $1 or state in ('pending', 'crediting'))
	   and ($2 = '' or user_id ilike $2 or reference ilike $2 or memo ilike $2)`
	var total int
	if err := s.pool.QueryRow(ctx, `select count(*) from topups`+where, f.PendingOnly, pattern).Scan(&total); err != nil {
		return nil, 0, wrap("count topups", err)
	}
	rows, err := s.pool.Query(ctx, `select `+topupColumns+` from topups`+where+`
		 order by state in ('pending', 'crediting') desc, id desc limit $3 offset $4`, f.PendingOnly, pattern, limit, offset)
	if err != nil {
		return nil, 0, wrap("list topups", err)
	}
	list, err := collectTopups(rows)
	return list, total, err
}

// TopupByMemo reads the top-up a transfer comment names. memo must already be
// canonical ("TP-" and 8 upper-case Crockford characters, or "TP-" and a lower-case uuid).
func (s *Store) TopupByMemo(ctx context.Context, memo string) (Topup, error) {
	t, err := scanTopup(s.pool.QueryRow(ctx, `select `+topupColumns+` from topups where memo = $1`, memo))
	return t, wrap("read topup by memo", err)
}

// Topup reads one.
func (s *Store) Topup(ctx context.Context, id int64) (Topup, error) {
	t, err := scanTopup(s.pool.QueryRow(ctx, `select `+topupColumns+` from topups where id = $1`, id))
	return t, wrap("read topup", err)
}

// ClaimTopup moves a pending request to crediting: the first step of an
// approval, before any money moves. Only one caller can win it; a second
// gets ErrStateMoved. Once claimed, a reject can no longer succeed.
//
// source is the wallet party the credit will be taken from. It is written once
// (an earlier value, from a claim that was released, is kept), so every retry
// of the same top-up credits from the same account.
func (s *Store) ClaimTopup(ctx context.Context, id int64, source string) (Topup, error) {
	t, err := scanTopup(s.pool.QueryRow(ctx, `
		update topups set state = 'crediting', source_account = coalesce(source_account, $2)
		 where id = $1 and state = 'pending' returning `+topupColumns, id, source))
	if err == pgx.ErrNoRows {
		return Topup{}, fmt.Errorf("store: topup %d: %w", id, ErrStateMoved)
	}
	return t, wrap("claim topup", err)
}

// ReleaseTopup puts a claimed request back to pending with a note, after the
// wallet refused the credit for good.
func (s *Store) ReleaseTopup(ctx context.Context, id int64, note string) (Topup, error) {
	t, err := scanTopup(s.pool.QueryRow(ctx, `
		update topups set state = 'pending', note = $2
		 where id = $1 and state = 'crediting' returning `+topupColumns, id, note))
	if err == pgx.ErrNoRows {
		return Topup{}, fmt.Errorf("store: topup %d: %w", id, ErrStateMoved)
	}
	return t, wrap("release topup", err)
}

// DecideTopup records the decision. An approval is recorded only for a claimed
// request (crediting), after the wallet credit; a rejection only for a pending
// one, so it can never land on a request whose money is moving. The credit is
// the caller's, done between ClaimTopup and this, with the key TransferKey.
func (s *Store) DecideTopup(ctx context.Context, id int64, approve bool, by, note string) (Topup, error) {
	state, from := TopupRejected, TopupPending
	if approve {
		state, from = TopupApproved, TopupCrediting
	}
	t, err := scanTopup(s.pool.QueryRow(ctx, `
		update topups set state = $2, decided_by = $3, decided_at = now(), note = $4
		 where id = $1 and state = $5 returning `+topupColumns, id, state, by, note, from))
	if err == pgx.ErrNoRows {
		return Topup{}, fmt.Errorf("store: topup %d: %w", id, ErrStateMoved)
	}
	return t, wrap("decide topup", err)
}

func collectTopups(rows pgx.Rows) ([]Topup, error) {
	defer rows.Close()
	out := []Topup{}
	for rows.Next() {
		t, err := scanTopup(rows)
		if err != nil {
			return nil, wrap("scan topup", err)
		}
		out = append(out, t)
	}
	return out, wrap("list topups", rows.Err())
}
