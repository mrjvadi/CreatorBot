// Package store is the ads service's Postgres.
package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mrjvadi/ads/internal/settle"
)

// ErrNotFound reports a row that is not there.
var ErrNotFound = errors.New("store: not found")

// ErrConflict reports a unique violation.
var ErrConflict = errors.New("store: conflict")

// ErrBudgetExhausted reports that a settlement asked a campaign for more than
// its budget still holds (or the campaign is no longer active). Nothing was
// written: the settlement, the members' paid amounts and every campaign's
// spend rolled back together, so the caller may simply try again later.
var ErrBudgetExhausted = errors.New("store: budget exhausted")

// ErrInvalid reports input refused before the database saw it.
var ErrInvalid = errors.New("store: invalid")

// Store is the database.
type Store struct{ pool *pgxpool.Pool }

// Open connects.
func Open(ctx context.Context, dsn string) (*Store, error) {
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		return nil, fmt.Errorf("store: connect: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("store: ping: %w", err)
	}
	return &Store{pool: pool}, nil
}

// FromPool wraps a pool.
func FromPool(pool *pgxpool.Pool) *Store { return &Store{pool: pool} }

// Close releases the pool.
func (s *Store) Close() { s.pool.Close() }

// Pool exposes the pool, for health.
func (s *Store) Pool() *pgxpool.Pool { return s.pool }

func wrap(op string, err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("store: %s: %w", op, ErrNotFound)
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		return fmt.Errorf("store: %s: %w (%s)", op, ErrConflict, pgErr.ConstraintName)
	}
	return fmt.Errorf("store: %s: %w", op, err)
}

// ── categories ─────────────────────────────────────────────────────────────

// Category is a kind of bot with a rate.
type Category struct {
	ID          string
	Title       string
	Description string
	RateBps     int
	Archived    bool
	Instances   int
}

// SaveCategory creates or updates.
func (s *Store) SaveCategory(ctx context.Context, c Category) error {
	_, err := s.pool.Exec(ctx, `
		insert into categories (id, title, description, rate_bps, archived)
		values ($1, $2, $3, $4, $5)
		on conflict (id) do update set title = excluded.title, description = excluded.description,
		    rate_bps = excluded.rate_bps, archived = excluded.archived`,
		c.ID, c.Title, c.Description, c.RateBps, c.Archived)
	return wrap("save category", err)
}

// Categories lists all, with how many bots are in each.
func (s *Store) Categories(ctx context.Context) ([]Category, error) {
	rows, err := s.pool.Query(ctx, `
		select c.id, c.title, c.description, c.rate_bps, c.archived,
		       (select count(*) from instances i where i.category = c.id)
		  from categories c order by c.created_at`)
	if err != nil {
		return nil, wrap("list categories", err)
	}
	defer rows.Close()
	out := []Category{}
	for rows.Next() {
		var c Category
		if err := rows.Scan(&c.ID, &c.Title, &c.Description, &c.RateBps, &c.Archived, &c.Instances); err != nil {
			return nil, wrap("list categories", err)
		}
		out = append(out, c)
	}
	return out, wrap("list categories", rows.Err())
}

// Category reads one.
func (s *Store) Category(ctx context.Context, id string) (Category, error) {
	var c Category
	err := s.pool.QueryRow(ctx, `select id, title, description, rate_bps, archived from categories where id = $1`, id).
		Scan(&c.ID, &c.Title, &c.Description, &c.RateBps, &c.Archived)
	return c, wrap("read category", err)
}

// ── campaigns ──────────────────────────────────────────────────────────────

// Campaign is a sponsor chat at a price, and whose money is behind it.
type Campaign struct {
	ID         int64
	ChatID     int64 // 0 for a view campaign
	Title      string
	JoinURL    string // "" for a view campaign
	PriceAsset string
	Main       bool

	// Kind is KindJoin or KindView. Price100 is the price per 100 members or
	// unique views; Creative is a view campaign's ad (JSON, adsv1.Creative).
	Kind     string
	Price100 int64
	Creative []byte
	Views    int // unique, unflagged views of a view campaign

	// Advertiser is "" for the platform's own campaigns, which have no
	// budget; otherwise the paying user, whose budget caps what is spent.
	Advertiser    string
	State         string // pending, active, paused, rejected, exhausted, deleted
	BudgetMinor   int64
	SpentMinor    int64
	RefundedMinor int64
	Note          string
	DecidedBy     string
	DecidedAt     time.Time

	// Readiness is whether the member-bot is admin in the chat; see Placeable.
	Readiness   string
	ReadinessAt time.Time

	Members   int
	Joined    int
	CreatedAt time.Time

	// Publishers sends the campaign to publishers' chats too; PostHours is how
	// long each post stays up (0 = the service's default).
	Publishers bool
	PostHours  int

	// LegacyURL is the link a join campaign had before links were made per
	// bot: a bot shows it until its own is made. LinksMade, LinksWaiting and
	// LinksFailed count the bots' live links (failed ones are also waiting).
	LegacyURL                            string
	LinksMade, LinksWaiting, LinksFailed int
	// Stopped: a cap ended it, or its start time has not come.
	Stopped bool
}

// Campaign states.
const (
	CampaignPending   = "pending"
	CampaignActive    = "active"
	CampaignPaused    = "paused"
	CampaignRejected  = "rejected"
	CampaignExhausted = "exhausted"
	CampaignDeleted   = "deleted"
)

// Campaign kinds.
const (
	KindJoin = "join"
	KindView = "view"
)

// Campaign readiness: whether the member-bot can count joins to the chat.
const (
	ReadinessUnchecked = "unchecked"
	ReadinessCovered   = "covered"
	ReadinessNeeds     = "needs_member_bot"
)

// Active reports whether the campaign's state allows it to run.
func (c Campaign) Active() bool { return c.State == CampaignActive && !c.Stopped }

// Covered reports whether the member-bot is known to be admin in the chat.
func (c Campaign) Covered() bool { return c.Readiness == ReadinessCovered }

// Placeable reports whether the campaign may sit on a bot's seat: it is
// running and its joins can be counted. Anything else spends nothing. A bot
// shows it once it has a link for it.
func (c Campaign) Placeable() bool { return c.Active() && c.Covered() }

// Platform reports whether this is the platform's own (no budget).
func (c Campaign) Platform() bool { return c.Advertiser == "" }

// Remaining is what the budget can still pay; unbounded for the platform's.
func (c Campaign) Remaining() int64 {
	if c.Platform() {
		return -1
	}
	r := c.BudgetMinor - c.SpentMinor - c.RefundedMinor
	if r < 0 {
		return 0
	}
	return r
}

const campaignColumns = `c.id, coalesce(c.chat_id, 0), c.title, coalesce(c.join_url, ''), c.price_per_100, c.price_asset, c.main,
	c.advertiser, c.state, c.budget_minor, c.spent_minor, c.refunded_minor, c.note, c.decided_by, c.decided_at, c.created_at,
	c.readiness, c.readiness_at,
	(select count(distinct m.user_id) from memberships m where m.chat_id = c.chat_id and m.joined_at is not null and m.left_at is null and m.void_reason = ''),
	(select count(distinct m.user_id) from memberships m where m.chat_id = c.chat_id and m.joined_at is not null and m.void_reason = ''),
	c.kind, c.creative, (select count(*) from views v where v.campaign_id = c.id and not v.flagged),
		c.publishers, c.post_hours, c.legacy_url,
	(select count(*) from campaign_links l where l.campaign_id = c.id and l.dropped_at is null and l.url <> ''),
	(select count(*) from campaign_links l where l.campaign_id = c.id and l.dropped_at is null and l.url = ''),
	(select count(*) from campaign_links l where l.campaign_id = c.id and l.dropped_at is null and l.url = '' and l.error <> ''),
	(c.ended_at is not null or coalesce(c.start_at > now(), false) or coalesce(c.end_at <= now(), false))`

func scanCampaign(row pgx.Row) (Campaign, error) {
	var (
		c       Campaign
		decided *time.Time
		checked *time.Time
	)
	err := row.Scan(&c.ID, &c.ChatID, &c.Title, &c.JoinURL, &c.Price100, &c.PriceAsset, &c.Main,
		&c.Advertiser, &c.State, &c.BudgetMinor, &c.SpentMinor, &c.RefundedMinor, &c.Note, &c.DecidedBy, &decided, &c.CreatedAt,
		&c.Readiness, &checked, &c.Members, &c.Joined, &c.Kind, &c.Creative, &c.Views, &c.Publishers, &c.PostHours,
		&c.LegacyURL, &c.LinksMade, &c.LinksWaiting, &c.LinksFailed, &c.Stopped)
	if decided != nil {
		c.DecidedAt = *decided
	}
	if checked != nil {
		c.ReadinessAt = *checked
	}
	return c, err
}

// SaveCampaign creates (ID 0) or updates. Making one main unmakes the
// previous main in the same transaction: there is one main sponsor.
func (s *Store) SaveCampaign(ctx context.Context, c Campaign) (Campaign, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Campaign{}, wrap("save campaign", err)
	}
	defer tx.Rollback(ctx)
	if c.Main {
		if _, err := tx.Exec(ctx, `update campaigns set main = false where main and id <> $1`, c.ID); err != nil {
			return Campaign{}, wrap("save campaign", err)
		}
	}
	var id int64
	if c.State == "" {
		c.State = CampaignActive
	}
	if c.ID == 0 {
		err = tx.QueryRow(ctx, `
			insert into campaigns (chat_id, title, join_url, price_minor, price_per_100, price_asset, main, advertiser, state, publishers, post_hours)
			values ($1, $2, '', 0, $3, $4, $5, $6, $7, $8, $9) returning id`,
			c.ChatID, c.Title, c.Price100, c.PriceAsset, c.Main, c.Advertiser, c.State, c.Publishers, c.PostHours).Scan(&id)
	} else {
		id = c.ID
		var tag pgconn.CommandTag
		tag, err = tx.Exec(ctx, `
			update campaigns set chat_id = $2, title = $3, price_per_100 = $4, price_asset = $5, main = $6, state = $7,
			       publishers = $8, post_hours = $9,
			       -- another chat: the old link does not lead there
			       join_url   = case when chat_id = $2 then join_url else '' end,
			       legacy_url = case when chat_id = $2 then legacy_url else '' end
			 where id = $1 and state <> 'deleted' and kind = 'join'`, c.ID, c.ChatID, c.Title, c.Price100, c.PriceAsset, c.Main, c.State, c.Publishers, c.PostHours)
		if err == nil && tag.RowsAffected() == 0 {
			err = pgx.ErrNoRows
		}
	}
	if err != nil {
		return Campaign{}, wrap("save campaign", err)
	}
	out, err := scanCampaign(tx.QueryRow(ctx, `select `+campaignColumns+` from campaigns c where c.id = $1`, id))
	if err != nil {
		return Campaign{}, wrap("save campaign", err)
	}
	return out, wrap("save campaign", tx.Commit(ctx))
}

// Campaigns lists all but deleted: main first, then pending (the operator's
// queue), then the rest.
func (s *Store) Campaigns(ctx context.Context) ([]Campaign, error) {
	rows, err := s.pool.Query(ctx, `select `+campaignColumns+` from campaigns c where c.state <> 'deleted' order by c.main desc, c.state = 'pending' desc, c.id`)
	if err != nil {
		return nil, wrap("list campaigns", err)
	}
	return collectCampaigns(rows)
}

// CampaignsFor lists an advertiser's, newest first.
func (s *Store) CampaignsFor(ctx context.Context, user string) ([]Campaign, error) {
	rows, err := s.pool.Query(ctx, `select `+campaignColumns+` from campaigns c where c.advertiser = $1 and c.state <> 'deleted' order by c.id desc`, user)
	if err != nil {
		return nil, wrap("list campaigns", err)
	}
	return collectCampaigns(rows)
}

// Campaign reads one.
func (s *Store) Campaign(ctx context.Context, id int64) (Campaign, error) {
	c, err := scanCampaign(s.pool.QueryRow(ctx, `select `+campaignColumns+` from campaigns c where c.id = $1`, id))
	return c, wrap("read campaign", err)
}

// CampaignByKey finds an advertiser's campaign created with this key, for
// an idempotent create.
func (s *Store) CampaignByKey(ctx context.Context, user, key string) (Campaign, error) {
	c, err := scanCampaign(s.pool.QueryRow(ctx, `
		select `+campaignColumns+` from campaigns c where c.advertiser = $1 and c.create_key = $2`, user, key))
	return c, wrap("read campaign by key", err)
}

// Propose creates an advertiser's campaign, pending, remembering the key.
// The same key again is a conflict, which the caller turns into the
// original.
func (s *Store) Propose(ctx context.Context, c Campaign, key string) (Campaign, error) {
	if c.Kind == KindView {
		return s.proposeView(ctx, c, key)
	}
	out, err := scanCampaign(s.pool.QueryRow(ctx, `
		with ins as (
			insert into campaigns (chat_id, title, join_url, price_minor, price_per_100, price_asset, advertiser, state, create_key, publishers, post_hours)
			values ($1, $2, '', 0, $3, $4, $5, 'pending', $6, $7, $8) returning *
		)
		select `+strings.ReplaceAll(campaignColumns, "c.", "ins.")+` from ins`,
		c.ChatID, c.Title, c.Price100, c.PriceAsset, c.Advertiser, key, c.Publishers, c.PostHours))
	return out, wrap("propose", err)
}

// Fund adds to a campaign's budget once per key. A second call with the
// same key is a conflict, which the caller reads as "already done". An
// exhausted campaign with money again is active again.
func (s *Store) Fund(ctx context.Context, id int64, user, key string, minor int64) (Campaign, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Campaign{}, wrap("fund", err)
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `insert into funds (campaign_id, key, user_id, minor) values ($1, $2, $3, $4)`, id, key, user, minor); err != nil {
		return Campaign{}, wrap("fund", err)
	}
	if _, err := tx.Exec(ctx, `
		update campaigns set budget_minor = budget_minor + $2,
		       state = case when state = 'exhausted' then 'active'::campaign_state else state end
		 where id = $1`, id, minor); err != nil {
		return Campaign{}, wrap("fund", err)
	}
	out, err := scanCampaign(tx.QueryRow(ctx, `select `+campaignColumns+` from campaigns c where c.id = $1`, id))
	if err != nil {
		return Campaign{}, wrap("fund", err)
	}
	return out, wrap("fund", tx.Commit(ctx))
}

// SetState moves a campaign, optionally recording a decision and a refund.
func (s *Store) SetState(ctx context.Context, id int64, state, by, note string, refundMinor int64, at time.Time) (Campaign, error) {
	c, err := scanCampaign(s.pool.QueryRow(ctx, `
		update campaigns c0 set state = $2::campaign_state,
		       decided_by = case when $3 <> '' then $3 else decided_by end,
		       decided_at = case when $3 <> '' then $6::timestamptz else decided_at end,
		       note = case when $3 <> '' then $4 else note end,
		       refunded_minor = refunded_minor + $5
		 where id = $1
		returning `+strings.ReplaceAll(campaignColumns, "c.", "c0.")+``, id, state, by, note, refundMinor, at))
	return c, wrap("set campaign state", err)
}

// SetReadiness records the member service's answer and reports the state it
// replaced, so exactly one caller sees a transition (the row lock serializes
// two checks racing each other).
func (s *Store) SetReadiness(ctx context.Context, id int64, readiness string, at time.Time) (prev string, err error) {
	err = s.pool.QueryRow(ctx, `
		with old as (select readiness from campaigns where id = $1 for update),
		     upd as (update campaigns set readiness = $2, readiness_at = $3 where id = $1 returning 1)
		select old.readiness from old, upd`, id, readiness, at).Scan(&prev)
	return prev, wrap("set readiness", err)
}

// CampaignsByChat lists the live campaigns on a chat.
func (s *Store) CampaignsByChat(ctx context.Context, chatID int64) ([]Campaign, error) {
	rows, err := s.pool.Query(ctx, `select `+campaignColumns+` from campaigns c where c.chat_id = $1 and c.state not in ('deleted', 'rejected') order by c.id`, chatID)
	if err != nil {
		return nil, wrap("list campaigns by chat", err)
	}
	return collectCampaigns(rows)
}

func collectCampaigns(rows pgx.Rows) ([]Campaign, error) {
	defer rows.Close()
	out := []Campaign{}
	for rows.Next() {
		c, err := scanCampaign(rows)
		if err != nil {
			return nil, wrap("list campaigns", err)
		}
		out = append(out, c)
	}
	return out, wrap("list campaigns", rows.Err())
}

// ── settings ───────────────────────────────────────────────────────────────

// Tier mirrors the wire shape for JSON storage.
type Tier struct {
	MinStaySeconds int64 `json:"min_stay_s"`
	ShareBps       int   `json:"share_bps"`
}

// Settings is the policy row.
type Settings struct {
	FeeBps       int
	FreeShareBps int
	HoldBelow    int // trust score under which a payout is held for the operator
	Asset        string
	Tiers        []Tier

	// PublisherDailyCap and GroupMinScore are 0 when unset: the defaults apply.
	PublisherDailyCap int
	GroupMinScore     int

	// PlatformButtons is which bots carry the platform's buttons (adsv1
	// PlatformFree, PlatformAll, PlatformOff). "" on a save keeps the stored one.
	PlatformButtons string
}

// Publisher defaults, where a setting is 0.
const (
	DefaultDailyCap      = 3
	DefaultGroupMinScore = 50
)

// DailyCap is the operator's per-chat cap, defaulted.
func (st Settings) DailyCap() int {
	if st.PublisherDailyCap <= 0 {
		return DefaultDailyCap
	}
	return st.PublisherDailyCap
}

// MinGroupScore is the score a group needs to leave measuring, defaulted.
func (st Settings) MinGroupScore() int {
	if st.GroupMinScore <= 0 {
		return DefaultGroupMinScore
	}
	return st.GroupMinScore
}

// Policy is the settings as the arithmetic wants them.
func (st Settings) Policy() settle.Policy {
	p := settle.Policy{Fee: st.FeeBps}
	for _, t := range st.Tiers {
		p.Tiers = append(p.Tiers, settle.Tier{MinStay: time.Duration(t.MinStaySeconds) * time.Second, Share: t.ShareBps})
	}
	return p.Normalised()
}

// Settings reads the policy.
func (s *Store) Settings(ctx context.Context) (Settings, error) {
	var (
		st  Settings
		raw []byte
	)
	if err := s.pool.QueryRow(ctx, `select fee_bps, free_share_bps, hold_below_score, asset, tiers, publisher_daily_cap, group_min_score, platform_buttons from settings where id = 1`).Scan(&st.FeeBps, &st.FreeShareBps, &st.HoldBelow, &st.Asset, &raw, &st.PublisherDailyCap, &st.GroupMinScore, &st.PlatformButtons); err != nil {
		return Settings{}, wrap("read settings", err)
	}
	if err := json.Unmarshal(raw, &st.Tiers); err != nil {
		return Settings{}, fmt.Errorf("store: settings tiers: %w", err)
	}
	return st, nil
}

// SaveSettings replaces the policy and reports the platform-buttons mode
// before and after; the row lock makes the pair exact when two operators save
// at once.
func (s *Store) SaveSettings(ctx context.Context, st Settings) (prevButtons, buttons string, err error) {
	raw, err := json.Marshal(st.Tiers)
	if err != nil {
		return "", "", fmt.Errorf("store: settings tiers: %w", err)
	}
	err = s.pool.QueryRow(ctx, `
		with old as (select platform_buttons from settings where id = 1 for update)
		update settings set fee_bps = $1, asset = $2, tiers = $3, free_share_bps = $4, hold_below_score = $5,
		       publisher_daily_cap = $6, group_min_score = $7,
		       platform_buttons = coalesce(nullif($8, ''), settings.platform_buttons)
		  from old where id = 1
		returning old.platform_buttons, settings.platform_buttons`,
		st.FeeBps, st.Asset, raw, st.FreeShareBps, st.HoldBelow, st.PublisherDailyCap, st.GroupMinScore, st.PlatformButtons).Scan(&prevButtons, &buttons)
	return prevButtons, buttons, wrap("save settings", err)
}

// ── instances ──────────────────────────────────────────────────────────────

// Instance is a bot as the ads service knows it.
type Instance struct {
	Instance      string
	Owner         string
	Free          bool
	PlatformSlots int
	Offered       int
	Category      string
	RefreshedAt   time.Time

	// Trust, as of the last settlement pass (AD-07). Zero TrustAt: never scored.
	TrustScore   int
	TrustReasons []string
	TrustAt      time.Time
}

// UpsertInstance records what creator said about a bot and what the bot
// said about its granted seats. The category is kept.
func (s *Store) UpsertInstance(ctx context.Context, i Instance) error {
	_, err := s.pool.Exec(ctx, `
		insert into instances (instance, owner, free, platform_slots, offered, refreshed_at)
		values ($1, $2, $3, $4, $5, $6)
		on conflict (instance) do update set owner = excluded.owner, free = excluded.free,
		    platform_slots = excluded.platform_slots, offered = excluded.offered, refreshed_at = excluded.refreshed_at`,
		i.Instance, i.Owner, i.Free, i.PlatformSlots, i.Offered, nullTime(i.RefreshedAt))
	return wrap("upsert instance", err)
}

// Instance reads one.
func (s *Store) Instance(ctx context.Context, id string) (Instance, error) {
	var (
		i  Instance
		at *time.Time
	)
	var (
		score   *int
		trustAt *time.Time
	)
	err := s.pool.QueryRow(ctx, `select instance, owner, free, platform_slots, offered, category, refreshed_at, trust_score, trust_reasons, trust_at from instances where instance = $1`, id).
		Scan(&i.Instance, &i.Owner, &i.Free, &i.PlatformSlots, &i.Offered, &i.Category, &at, &score, &i.TrustReasons, &trustAt)
	if at != nil {
		i.RefreshedAt = *at
	}
	if score != nil {
		i.TrustScore = *score
	}
	if trustAt != nil {
		i.TrustAt = *trustAt
	}
	return i, wrap("read instance", err)
}

// SetTrust records a bot's score and why.
func (s *Store) SetTrust(ctx context.Context, instance string, score int, reasons []string, at time.Time) error {
	if reasons == nil {
		reasons = []string{}
	}
	_, err := s.pool.Exec(ctx, `update instances set trust_score = $2, trust_reasons = $3, trust_at = $4 where instance = $1`, instance, score, reasons, at)
	return wrap("set trust", err)
}

// TrustStats counts what the trust score is made of, for one bot, over the
// window ending now. Thresholds are the trust package's (passed in so the
// query and the score agree).
func (s *Store) TrustStats(ctx context.Context, instance string, since, now time.Time, shortSec, bucketSec, farmThreshold int) (TrustStats, error) {
	var t TrustStats
	err := s.pool.QueryRow(ctx, `
		with w as (
		    select user_id, joined_at, left_at from memberships
		     where instance = $1 and joined_at is not null and joined_at >= $2 and joined_at <= $3
		),
		bursts as (
		    select count(*) as n from w group by floor(extract(epoch from joined_at) / $5)
		),
		farmers as (
		    select m.user_id from memberships m
		     where m.user_id in (select user_id from w)
		       and m.left_at is not null and extract(epoch from (m.left_at - m.joined_at)) < $4
		     group by m.user_id having count(*) >= $6
		)
		select (select count(*) from w),
		       (select count(*) from w where left_at is not null),
		       (select count(*) from w where left_at is not null and extract(epoch from (left_at - joined_at)) < $4),
		       (select count(*) from w where left_at is not null and extract(epoch from (left_at - joined_at)) < 86400),
		       (select coalesce(max(n), 0) from bursts),
		       (select count(*) from farmers),
		       (select count(*) from memberships where instance = $1 and joined_at is not null and left_at is null),
		       (select count(*) from views where instance = $1 and at >= $2 and at <= $3),
		       (select count(*) from views where instance = $1 and flagged and at >= $2 and at <= $3)`,
		instance, since, now, shortSec, bucketSec, farmThreshold).
		Scan(&t.Joins, &t.Left, &t.Short, &t.UnderDay, &t.MaxBurst, &t.Farmers, &t.Inside, &t.Views, &t.ViewsFlagged)
	return t, wrap("trust stats", err)
}

// TrustStats is the raw material of a trust score.
type TrustStats struct {
	Joins, Left, Short, UnderDay, MaxBurst, Farmers, Inside int
	Views, ViewsFlagged                                     int
}

// SetCategory moves a bot to a category.
func (s *Store) SetCategory(ctx context.Context, id, category string) error {
	tag, err := s.pool.Exec(ctx, `update instances set category = $2 where instance = $1`, id, category)
	if err == nil && tag.RowsAffected() == 0 {
		err = pgx.ErrNoRows
	}
	return wrap("set category", err)
}

// ── placements ─────────────────────────────────────────────────────────────

// Placement is one campaign in one seat of one bot.
type Placement struct {
	Seat   int
	ChatID int64
	Kind   string // owned, granted
}

// SetPlacements replaces a bot's placements.
func (s *Store) SetPlacements(ctx context.Context, instance string, ps []Placement) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return wrap("set placements", err)
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `delete from placements where instance = $1`, instance); err != nil {
		return wrap("set placements", err)
	}
	for _, p := range ps {
		if _, err := tx.Exec(ctx, `insert into placements (instance, seat, chat_id, kind) values ($1, $2, $3, $4)`,
			instance, p.Seat, p.ChatID, p.Kind); err != nil {
			return wrap("set placements", err)
		}
	}
	return wrap("set placements", tx.Commit(ctx))
}

// PlacementKind reports whose seat a chat sits in on a bot, or "" if it
// is not placed there.
func (s *Store) PlacementKind(ctx context.Context, instance string, chat int64) (string, error) {
	var kind string
	err := s.pool.QueryRow(ctx, `select kind from placements where instance = $1 and chat_id = $2 limit 1`, instance, chat).Scan(&kind)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return kind, wrap("placement kind", err)
}

// ── memberships ────────────────────────────────────────────────────────────

// Membership is one person in one sponsor chat through one bot.
type Membership struct {
	Instance  string
	ChatID    int64
	UserID    int64
	Kind      string
	JoinedAt  time.Time
	LeftAt    time.Time
	LastSeen  time.Time
	PaidMinor int64
}

// Observe applies what a product's check or a re-check saw about a person
// already counted through this bot: seen inside, or gone. It never counts a
// join and so never creates money.
func (s *Store) Observe(ctx context.Context, instance string, chat, user int64, member bool, at time.Time) error {
	_, err := s.pool.Exec(ctx, `
		update memberships set
		    last_seen  = case when $4::boolean then $5::timestamptz else last_seen end,
		    left_at    = case when $4::boolean then null else coalesce(left_at, $5::timestamptz) end,
		    -- a check is not the moment it happened: the times are approximate
		    join_exact = join_exact and not ($4::boolean and left_at is not null),
		    left_exact = left_exact and left_at is not null
		 where instance = $1 and chat_id = $2 and user_id = $3 and joined_at is not null and joined_at <= $5::timestamptz`,
		instance, chat, user, member, at)
	return wrap("observe membership", err)
}

// Credit counts a person a product saw inside, while a bot still shows a
// campaign's legacy link. joined_at is set on the first sight and never
// cleared; rejoining is not rewarded twice. A person already counted through
// another bot is not counted again.
func (s *Store) Credit(ctx context.Context, instance string, chat, user int64, kind string, at time.Time) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return wrap("credit membership", err)
	}
	defer tx.Rollback(ctx)
	elsewhere, err := countedElsewhere(ctx, tx, instance, chat, user)
	if err != nil || elsewhere {
		return wrap("credit membership", err)
	}
	if _, err := tx.Exec(ctx, `
		insert into memberships (instance, chat_id, user_id, kind, joined_at, last_seen, first_seen, clicked_at)
		values ($1, $2, $3, $4, $5, $5, $5, $5)
		on conflict (instance, chat_id, user_id) do update set
		    joined_at = coalesce(memberships.joined_at, excluded.joined_at),
		    clicked_at = coalesce(memberships.clicked_at, excluded.clicked_at),
		    last_seen = excluded.last_seen, left_at = null,
		    join_exact = memberships.join_exact and memberships.left_at is null`,
		instance, chat, user, kind, at); err != nil {
		return wrap("credit membership", err)
	}
	return wrap("credit membership", tx.Commit(ctx))
}

// countedElsewhere takes the lock on one (chat, user) for the transaction and
// reports whether their join is already counted for another source: a person
// is counted once per chat, whichever source came first.
func countedElsewhere(ctx context.Context, tx pgx.Tx, instance string, chat, user int64) (bool, error) {
	if _, err := tx.Exec(ctx, `select pg_advisory_xact_lock(hashtextextended($1::bigint::text || ':' || $2::bigint::text, 0))`, chat, user); err != nil {
		return false, err
	}
	var ok bool
	err := tx.QueryRow(ctx, `
		select exists (select 1 from memberships where chat_id = $1 and user_id = $2 and instance <> $3 and joined_at is not null
		                 and void_reason not in ('after_end', 'before_start'))`,
		chat, user, instance).Scan(&ok)
	return ok, err
}

// Open lists members currently inside (joined, not left) on a bot's
// granted seats whose stay may still be growing, for a re-check.
func (s *Store) Open(ctx context.Context, before time.Time, limit int) ([]Membership, error) {
	rows, err := s.pool.Query(ctx, `
		select instance, chat_id, user_id, kind, joined_at, coalesce(last_seen, joined_at), paid_minor
		  from memberships m
		 where joined_at is not null and left_at is null and coalesce(last_seen, joined_at) < $1
		   and not `+openGap+`
		   and not exists (select 1 from coverage_rechecks r where r.chat_id = m.chat_id and r.user_id = m.user_id and r.instance = m.instance and r.done_at is null)
		 order by coalesce(last_seen, joined_at) limit $2`, before, limit)
	if err != nil {
		return nil, wrap("open memberships", err)
	}
	defer rows.Close()
	var out []Membership
	for rows.Next() {
		var m Membership
		if err := rows.Scan(&m.Instance, &m.ChatID, &m.UserID, &m.Kind, &m.JoinedAt, &m.LastSeen, &m.PaidMinor); err != nil {
			return nil, wrap("open memberships", err)
		}
		out = append(out, m)
	}
	return out, wrap("open memberships", rows.Err())
}

// Due is one bot's members with something possibly owed: joined, on a
// granted seat, with the campaign's current price and the bot's rate.
type Due struct {
	Membership
	Price100 int64
	RateBps  int
	Owner    string
	Free     bool // the bot is on the free plan: paid at the free share
	Campaign Campaign
	Stayed   time.Duration // the time paid for: inside and seen, over all stays
}

// Dues lists, per bot, every joined member on any seat, with what the
// arithmetic needs. Free bots are flagged: their renter is paid the free
// share of it, the platform keeps the rest.
func (s *Store) Dues(ctx context.Context, now time.Time) ([]Due, error) {
	rows, err := s.pool.Query(ctx, `
		select m.instance, m.chat_id, m.user_id, m.kind, m.joined_at, coalesce(m.left_at, 'epoch'::timestamptz), m.paid_minor,
		       c.price_per_100, cat.rate_bps, i.owner, i.free,
		       c.id, c.advertiser, c.state, c.budget_minor, c.spent_minor, c.refunded_minor, coalesce(t.seconds, 0)
		  from memberships m
		  join campaigns c on c.chat_id = m.chat_id
		  join instances i on i.instance = m.instance
		  join categories cat on cat.id = i.category
		  `+stayed+`
		 where m.joined_at is not null and i.owner <> ''
		   and c.state in ('active', 'exhausted', 'paused')
		   and (c.readiness = 'covered' or `+openGap+`) and c.kind = 'join' and m.void_reason = ''
		 order by m.instance, m.chat_id, m.user_id`, now)
	if err != nil {
		return nil, wrap("dues", err)
	}
	defer rows.Close()
	var out []Due
	for rows.Next() {
		var (
			d    Due
			paid int64
		)
		if err := rows.Scan(&d.Instance, &d.ChatID, &d.UserID, &d.Kind, &d.JoinedAt, &d.LeftAt, &d.PaidMinor, &d.Price100, &d.RateBps, &d.Owner, &d.Free,
			&d.Campaign.ID, &d.Campaign.Advertiser, &d.Campaign.State, &d.Campaign.BudgetMinor, &d.Campaign.SpentMinor, &d.Campaign.RefundedMinor, &paid); err != nil {
			return nil, wrap("dues", err)
		}
		d.Stayed = time.Duration(paid) * time.Second
		if d.LeftAt.Unix() == 0 {
			d.LeftAt = time.Time{}
		}
		out = append(out, d)
	}
	return out, wrap("dues", rows.Err())
}

// ── settlements ────────────────────────────────────────────────────────────

// Settlement is one day's payout for one bot.
type Settlement struct {
	ID         int64
	Day        time.Time
	Instance   string
	Owner      string
	Members    int
	GrossMinor int64
	FeeMinor   int64
	Asset      string
	State      string // pending, paid, held, voided
	CreatedAt  time.Time
	PaidAt     time.Time

	// Score and Reasons are the bot's trust at the time (AD-07).
	Score   int
	Reasons []string
}

// Settlement states.
const (
	SettlementPending = "pending"
	SettlementPaid    = "paid"
	SettlementHeld    = "held"
	SettlementVoided  = "voided"
)

// NetMinor is what the renter receives.
func (st Settlement) NetMinor() int64 { return st.GrossMinor - st.FeeMinor }

// Key is the wallet idempotency key for the renter's transfer; FeeKey the
// platform's. Derived, so a retried settlement pays once.
func (st Settlement) Key() string {
	return fmt.Sprintf("settle:%s:%s", st.Instance, st.Day.Format("2006-01-02"))
}
func (st Settlement) FeeKey() string { return st.Key() + ":fee" }

// Paid is what one member is being paid in a settlement.
type Paid struct {
	ChatID, UserID int64
	Minor          int64
}

// Spend is what a settlement draws from one campaign's budget.
type Spend struct {
	Campaign int64
	Minor    int64
}

// OpenSettlement records a day's payout, the members' paid amounts and the
// campaigns' spend in one transaction. A second settlement for the same bot
// and day is a conflict: one per day, by design. An advertiser's campaign
// whose budget is now spent is marked exhausted here, so the next slots
// request stops placing it.
func (s *Store) OpenSettlement(ctx context.Context, st Settlement, paid []Paid, spends []Spend, viewPaid ...ViewPaid) (Settlement, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Settlement{}, wrap("open settlement", err)
	}
	defer tx.Rollback(ctx)
	if st.State == "" {
		st.State = SettlementPending
	}
	if st.Reasons == nil {
		st.Reasons = []string{}
	}
	err = tx.QueryRow(ctx, `
		insert into settlements (day, instance, owner, members, gross_minor, fee_minor, asset, state, score, reasons)
		values ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
		on conflict (instance, day) do nothing
		returning id, created_at`,
		st.Day, st.Instance, st.Owner, st.Members, st.GrossMinor, st.FeeMinor, st.Asset, st.State, st.Score, st.Reasons).Scan(&st.ID, &st.CreatedAt)
	// The day is already settled: ordinary when settling runs again, so the
	// database is not made to log an error for it.
	if errors.Is(err, pgx.ErrNoRows) {
		return Settlement{}, fmt.Errorf("store: open settlement: %w", ErrConflict)
	}
	if err != nil {
		return Settlement{}, wrap("open settlement", err)
	}
	for _, p := range paid {
		if _, err := tx.Exec(ctx, `update memberships set paid_minor = paid_minor + $4 where instance = $1 and chat_id = $2 and user_id = $3`,
			st.Instance, p.ChatID, p.UserID, p.Minor); err != nil {
			return Settlement{}, wrap("open settlement", err)
		}
	}
	for _, vp := range viewPaid {
		if _, err := tx.Exec(ctx, `
			insert into view_payouts (campaign_id, instance, paid_minor) values ($1, $2, $3)
			on conflict (campaign_id, instance) do update set paid_minor = view_payouts.paid_minor + excluded.paid_minor`,
			vp.Campaign, st.Instance, vp.Minor); err != nil {
			return Settlement{}, wrap("open settlement", err)
		}
	}
	for _, sp := range spends {
		if _, err := tx.Exec(ctx, `insert into settlement_spend (settlement_id, campaign_id, minor) values ($1, $2, $3)`, st.ID, sp.Campaign, sp.Minor); err != nil {
			return Settlement{}, wrap("open settlement", err)
		}
		// The budget is the ceiling, checked where the money is counted: the
		// row lock this update takes serializes two settlements racing for
		// the same campaign, and the second sees what the first spent. An
		// advertiser's campaign that was paused, deleted or refunded since
		// the caller read it spends nothing. The platform's own has no budget.
		tag, err := tx.Exec(ctx, `
			update campaigns set spent_minor = spent_minor + $2,
			       state = case when advertiser <> '' and state = 'active' and spent_minor + $2 + refunded_minor >= budget_minor
			                    then 'exhausted'::campaign_state else state end
			 where id = $1 and (readiness = 'covered'
			        -- in a gap, what was earned up to its start is still owed
			        or exists (select 1 from coverage_gaps g where g.chat_id = campaigns.chat_id and g.returned_at is null))
			   and (advertiser = '' or (state = 'active' and spent_minor + refunded_minor + $2 <= budget_minor))`, sp.Campaign, sp.Minor)
		if err != nil {
			return Settlement{}, wrap("open settlement", err)
		}
		if tag.RowsAffected() == 0 {
			return Settlement{}, fmt.Errorf("store: open settlement: campaign %d: %w", sp.Campaign, ErrBudgetExhausted)
		}
	}
	return st, wrap("open settlement", tx.Commit(ctx))
}

// Reserved is the money in the ads account that is already spoken for: what
// advertisers have paid in and not spent or been refunded, plus everything
// earmarked by a settlement that is still pending or held. Whatever the wallet
// holds beyond this is the platform's own, and only that may fund a platform
// campaign's payouts.
func (s *Store) Reserved(ctx context.Context) (int64, error) {
	var n int64
	err := s.pool.QueryRow(ctx, `
		select coalesce((select sum(budget_minor - spent_minor - refunded_minor) from campaigns where advertiser <> ''), 0)
		     + coalesce((select sum(sp.minor) from settlement_spend sp
		                   join settlements st on st.id = sp.settlement_id
		                  where st.state in ('pending', 'held')), 0)`).Scan(&n)
	return n, wrap("reserved", err)
}

// Release turns a held settlement into a pending one, to be paid.
func (s *Store) Release(ctx context.Context, id int64) (Settlement, error) {
	tag, err := s.pool.Exec(ctx, `update settlements set state = 'pending' where id = $1 and state = 'held'`, id)
	if err != nil {
		return Settlement{}, wrap("release settlement", err)
	}
	if tag.RowsAffected() == 0 {
		return Settlement{}, ErrNotFound
	}
	return s.Settlement(ctx, id)
}

// Void drops a held settlement: nobody is paid, and every campaign gets
// the spend back (an exhausted one wakes up if that leaves it money). The
// members' paid_minor is kept, so those stays never earn again — a loop
// is not paid on the second try either.
func (s *Store) Void(ctx context.Context, id int64) (Settlement, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Settlement{}, wrap("void settlement", err)
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, `update settlements set state = 'voided' where id = $1 and state = 'held'`, id)
	if err != nil {
		return Settlement{}, wrap("void settlement", err)
	}
	if tag.RowsAffected() == 0 {
		return Settlement{}, ErrNotFound
	}
	if _, err := tx.Exec(ctx, `
		update campaigns c set spent_minor = c.spent_minor - sp.minor,
		       state = case when c.advertiser <> '' and c.state = 'exhausted' and c.spent_minor - sp.minor + c.refunded_minor < c.budget_minor
		                    then 'active'::campaign_state else c.state end
		  from settlement_spend sp where sp.campaign_id = c.id and sp.settlement_id = $1`, id); err != nil {
		return Settlement{}, wrap("void settlement", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return Settlement{}, wrap("void settlement", err)
	}
	return s.Settlement(ctx, id)
}

// Settlement reads one.
func (s *Store) Settlement(ctx context.Context, id int64) (Settlement, error) {
	st, err := scanSettlement(s.pool.QueryRow(ctx, `select `+settlementColumns+` from settlements where id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return Settlement{}, ErrNotFound
	}
	return st, wrap("read settlement", err)
}

// Held lists settlements waiting for the operator, oldest first.
func (s *Store) Held(ctx context.Context) ([]Settlement, error) {
	rows, err := s.pool.Query(ctx, `select `+settlementColumns+` from settlements where state = 'held' order by created_at`)
	if err != nil {
		return nil, wrap("held settlements", err)
	}
	return collectSettlements(rows)
}

// MarkPaid closes a settlement once the wallet has it.
func (s *Store) MarkPaid(ctx context.Context, id int64, at time.Time) error {
	_, err := s.pool.Exec(ctx, `update settlements set state = 'paid', paid_at = $2 where id = $1 and state = 'pending'`, id, at)
	return wrap("mark paid", err)
}

const settlementColumns = `id, day, instance, owner, members, gross_minor, fee_minor, asset, state, created_at, paid_at, coalesce(score, 0), reasons`

func scanSettlement(row pgx.Row) (Settlement, error) {
	var (
		st Settlement
		at *time.Time
	)
	err := row.Scan(&st.ID, &st.Day, &st.Instance, &st.Owner, &st.Members, &st.GrossMinor, &st.FeeMinor, &st.Asset, &st.State, &st.CreatedAt, &at, &st.Score, &st.Reasons)
	if at != nil {
		st.PaidAt = *at
	}
	return st, err
}

// Pending lists settlements not yet paid, oldest first.
func (s *Store) Pending(ctx context.Context) ([]Settlement, error) {
	rows, err := s.pool.Query(ctx, `select `+settlementColumns+` from settlements where state = 'pending' order by created_at`)
	if err != nil {
		return nil, wrap("pending settlements", err)
	}
	return collectSettlements(rows)
}

// Settlements lists, newest first, all or one bot's.
func (s *Store) Settlements(ctx context.Context, instance string, limit int) ([]Settlement, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	rows, err := s.pool.Query(ctx, `
		select `+settlementColumns+` from settlements
		 where ($1 = '' or instance = $1) order by id desc limit $2`, instance, limit)
	if err != nil {
		return nil, wrap("list settlements", err)
	}
	return collectSettlements(rows)
}

func collectSettlements(rows pgx.Rows) ([]Settlement, error) {
	defer rows.Close()
	out := []Settlement{}
	for rows.Next() {
		st, err := scanSettlement(rows)
		if err != nil {
			return nil, wrap("scan settlement", err)
		}
		out = append(out, st)
	}
	return out, wrap("list settlements", rows.Err())
}

// InstanceStats is what a bot has done and earned.
type InstanceStats struct {
	Joined, Inside int
	NetPaidMinor   int64
}

// InstanceStats counts for one bot.
func (s *Store) InstanceStats(ctx context.Context, instance string) (InstanceStats, error) {
	var st InstanceStats
	err := s.pool.QueryRow(ctx, `
		select (select count(*) from memberships where instance = $1 and joined_at is not null),
		       (select count(*) from memberships where instance = $1 and joined_at is not null and left_at is null),
		       (select coalesce(sum(gross_minor - fee_minor), 0) from settlements where instance = $1 and state = 'paid')`, instance).
		Scan(&st.Joined, &st.Inside, &st.NetPaidMinor)
	return st, wrap("instance stats", err)
}

// Stats is the operator's dashboard.
type Stats struct {
	Campaigns, Categories, Bots, Inside, JoinedToday, Held int
	PaidMinor, FeeMinor                                    int64
}

// Stats counts.
func (s *Store) Stats(ctx context.Context) (Stats, error) {
	var st Stats
	err := s.pool.QueryRow(ctx, `
		select (select count(*) from campaigns where state = 'active'),
		       (select count(*) from categories where not archived),
		       (select count(distinct instance) from placements),
		       (select count(*) from memberships where joined_at is not null and left_at is null),
		       (select count(*) from memberships where joined_at > date_trunc('day', now())),
		       (select coalesce(sum(gross_minor - fee_minor), 0) from settlements where state = 'paid'),
		       (select coalesce(sum(fee_minor), 0) from settlements where state = 'paid'),
		       (select count(*) from settlements where state = 'held')`).
		Scan(&st.Campaigns, &st.Categories, &st.Bots, &st.Inside, &st.JoinedToday, &st.PaidMinor, &st.FeeMinor, &st.Held)
	return st, wrap("stats", err)
}

func nullTime(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}

// replaceAlias points campaignColumns (written against alias c) at another
// table alias.
func replaceAlias(cols, alias string) string { return strings.ReplaceAll(cols, "c.", alias+".") }
