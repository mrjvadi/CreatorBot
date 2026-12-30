package store

import (
	"context"
	"encoding/json"
	"time"

	"github.com/mrjvadi/ads/internal/creative"
)

// ── view creatives ─────────────────────────────────────────────────────────

// SaveImage stores a normalised photo under its own hash; storing the same
// photo twice is one row.
func (s *Store) SaveImage(ctx context.Context, im creative.Image) error {
	_, err := s.pool.Exec(ctx, `insert into creative_images (sha, bytes) values ($1, $2) on conflict (sha) do nothing`, im.SHA, im.Bytes)
	return wrap("save image", err)
}

// Image reads a stored photo's bytes.
func (s *Store) Image(ctx context.Context, sha string) ([]byte, error) {
	var b []byte
	err := s.pool.QueryRow(ctx, `select bytes from creative_images where sha = $1`, sha).Scan(&b)
	return b, wrap("read image", err)
}

func (s *Store) proposeView(ctx context.Context, c Campaign, key string) (Campaign, error) {
	out, err := scanCampaign(s.pool.QueryRow(ctx, `
		with ins as (
			insert into campaigns (kind, title, price_minor, price_per_100, price_asset, advertiser, state, create_key, creative, readiness, readiness_at)
			values ('view', $1, 0, $2, $3, $4, 'pending', $5, $6, 'covered', now()) returning *
		)
		select `+replaceAlias(campaignColumns, "ins")+` from ins`,
		c.Title, c.Price100, c.PriceAsset, c.Advertiser, key, json.RawMessage(c.Creative)))
	return out, wrap("propose view", err)
}

// ── views ──────────────────────────────────────────────────────────────────

// View is one reported showing of a view ad.
type View struct {
	Campaign  int64
	User      int64
	Instance  string
	MessageID int64
	At        time.Time
	Flagged   bool
}

// RecordView counts a view if this (campaign, person) is new on the whole
// platform: the first bot to report it keeps it, a later report is ignored.
// A flagged view (it tripped a per-bot cap) holds the pair only until an
// honest report arrives, so a flooding bot cannot use up other bots' users.
// Only a running campaign counts views. It reports whether this report is the
// one that counted.
func (s *Store) RecordView(ctx context.Context, v View) (bool, error) {
	tag, err := s.pool.Exec(ctx, `
		insert into views (campaign_id, user_id, instance, message_id, at, flagged)
		select $1, $2, $3, $4, $5, $6
		 where exists (select 1 from campaigns where id = $1 and kind = 'view' and state in ('active', 'paused', 'exhausted'))
		on conflict (campaign_id, user_id) do update
		   set instance = excluded.instance, message_id = excluded.message_id, at = excluded.at, flagged = false
		 where views.flagged and not excluded.flagged`,
		v.Campaign, v.User, v.Instance, v.MessageID, v.At, v.Flagged)
	if err != nil {
		return false, wrap("record view", err)
	}
	return tag.RowsAffected() == 1, nil
}

// ViewLoad is how much a bot has shown lately, for its sanity caps.
type ViewLoad struct {
	LastMinute int // by the bot, any user
	UserToday  int // by the bot to this user, last 24 hours
}

// ViewLoad counts the bot's recent views, flagged ones included (a flood must
// keep tripping the cap).
func (s *Store) ViewLoad(ctx context.Context, instance string, user int64, now time.Time) (ViewLoad, error) {
	var l ViewLoad
	err := s.pool.QueryRow(ctx, `
		select (select count(*) from views where instance = $1 and at > $3),
		       (select count(*) from views where instance = $1 and user_id = $2 and at > $4)`,
		instance, user, now.Add(-time.Minute), now.Add(-24*time.Hour)).Scan(&l.LastMinute, &l.UserToday)
	return l, wrap("view load", err)
}

// ViewDue is one bot's unpaid claim on one view campaign.
type ViewDue struct {
	Instance string
	Owner    string
	Free     bool
	RateBps  int
	Views    int64 // unflagged views the bot showed of the campaign
	Paid     int64 // gross minor settled so far for them
	Campaign Campaign
}

// ViewDues lists, per (campaign, bot), the counted views and what has been
// paid for them. Running campaigns only; a paused one is filtered by the
// caller like a join campaign.
func (s *Store) ViewDues(ctx context.Context) ([]ViewDue, error) {
	rows, err := s.pool.Query(ctx, `
		select v.instance, i.owner, i.free, cat.rate_bps, count(*), coalesce(max(vp.paid_minor), 0),
		       c.id, c.price_per_100, c.advertiser, c.state, c.budget_minor, c.spent_minor, c.refunded_minor
		  from views v
		  join campaigns c on c.id = v.campaign_id and c.kind = 'view'
		  join instances i on i.instance = v.instance
		  join categories cat on cat.id = i.category
		  left join view_payouts vp on vp.campaign_id = v.campaign_id and vp.instance = v.instance
		 where not v.flagged and i.owner <> '' and c.state in ('active', 'exhausted', 'paused')
		 group by v.instance, i.owner, i.free, cat.rate_bps, c.id
		 order by v.instance, c.id`)
	if err != nil {
		return nil, wrap("view dues", err)
	}
	defer rows.Close()
	var out []ViewDue
	for rows.Next() {
		var d ViewDue
		if err := rows.Scan(&d.Instance, &d.Owner, &d.Free, &d.RateBps, &d.Views, &d.Paid,
			&d.Campaign.ID, &d.Campaign.Price100, &d.Campaign.Advertiser, &d.Campaign.State,
			&d.Campaign.BudgetMinor, &d.Campaign.SpentMinor, &d.Campaign.RefundedMinor); err != nil {
			return nil, wrap("view dues", err)
		}
		out = append(out, d)
	}
	return out, wrap("view dues", rows.Err())
}

// ViewPaid is what a settlement pays for one campaign's views on the bot it
// settles.
type ViewPaid struct {
	Campaign int64
	Minor    int64
}

// InstanceViews counts a bot's counted views, for its console.
func (s *Store) InstanceViews(ctx context.Context, instance string) (int, error) {
	var n int
	err := s.pool.QueryRow(ctx, `select count(*) from views where instance = $1 and not flagged`, instance).Scan(&n)
	return n, wrap("instance views", err)
}
