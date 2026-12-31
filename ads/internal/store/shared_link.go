package store

// The campaign's one shared join-request link and the click intents that
// attribute joins through it (LAW-ADS-LINK-01). See migration 0012.

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// Shared link sources and states.
const (
	LinkSourceSystem     = "system"
	LinkSourceAdvertiser = "advertiser"

	LinkMaking       = "making"
	LinkAwaitingTest = "awaiting_test"
	LinkActive       = "active"
	LinkDropped      = "dropped"
)

// SharedLink is a campaign's one join-request link.
type SharedLink struct {
	ID           int64
	Campaign     int64
	ChatID       int64
	Source       string
	URL          string
	Name         string
	Bot          string
	State        string
	Error        string
	Attempts     int
	MissingSince time.Time
	VerifiedAt   time.Time
	ActiveAt     time.Time
	Dropped      bool
}

const sharedLinkColumns = `l.id, l.campaign_id, l.chat_id, l.source, l.url, l.name, l.bot, l.state, l.error, l.attempts, l.missing_since, l.verified_at, l.active_at, l.dropped_at is not null`

func scanSharedLink(row pgx.Row) (SharedLink, error) {
	var (
		l        SharedLink
		missing  *time.Time
		verified *time.Time
		active   *time.Time
	)
	err := row.Scan(&l.ID, &l.Campaign, &l.ChatID, &l.Source, &l.URL, &l.Name, &l.Bot, &l.State, &l.Error, &l.Attempts, &missing, &verified, &active, &l.Dropped)
	if missing != nil {
		l.MissingSince = *missing
	}
	if verified != nil {
		l.VerifiedAt = *verified
	}
	if active != nil {
		l.ActiveAt = *active
	}
	return l, err
}

func (s *Store) sharedLinks(ctx context.Context, op, query string, args ...any) ([]SharedLink, error) {
	rows, err := s.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, wrap(op, err)
	}
	defer rows.Close()
	out := []SharedLink{}
	for rows.Next() {
		l, err := scanSharedLink(rows)
		if err != nil {
			return nil, wrap(op, err)
		}
		out = append(out, l)
	}
	return out, wrap(op, rows.Err())
}

// SharedLinks is every campaign's live shared link, by campaign.
func (s *Store) SharedLinks(ctx context.Context) (map[int64]SharedLink, error) {
	list, err := s.sharedLinks(ctx, "shared links",
		`select `+sharedLinkColumns+` from campaign_shared_links l where l.dropped_at is null`)
	if err != nil {
		return nil, err
	}
	out := make(map[int64]SharedLink, len(list))
	for _, l := range list {
		out[l.Campaign] = l
	}
	return out, nil
}

// SharedLinkOf is a campaign's live shared link; ok is false when it has none.
func (s *Store) SharedLinkOf(ctx context.Context, campaign int64) (SharedLink, bool, error) {
	l, err := scanSharedLink(s.pool.QueryRow(ctx,
		`select `+sharedLinkColumns+` from campaign_shared_links l where l.campaign_id = $1 and l.dropped_at is null`, campaign))
	if errors.Is(err, pgx.ErrNoRows) {
		return SharedLink{}, false, nil
	}
	return l, err == nil, wrap("shared link", err)
}

// SharedLinkByURL finds the live link with this URL, whichever campaign
// registered it. ok is false when no campaign's link it is.
func (s *Store) SharedLinkByURL(ctx context.Context, url string) (SharedLink, bool, error) {
	l, err := scanSharedLink(s.pool.QueryRow(ctx,
		`select `+sharedLinkColumns+` from campaign_shared_links l where l.url = $1 and l.dropped_at is null`, url))
	if errors.Is(err, pgx.ErrNoRows) {
		return SharedLink{}, false, nil
	}
	return l, err == nil, wrap("shared link by url", err)
}

// EnsureSystemLink queues the system-made link of a campaign that has no
// live shared link. A campaign whose advertiser supplied a link keeps it:
// nothing is queued over it.
func (s *Store) EnsureSystemLink(ctx context.Context, campaign, chat int64, name string, now time.Time) error {
	_, err := s.pool.Exec(ctx, `
		insert into campaign_shared_links (campaign_id, chat_id, source, name, state, retry_at)
		values ($1, $2, 'system', $3, 'making', $4)
		on conflict (campaign_id) where dropped_at is null do nothing`,
		campaign, chat, name, now)
	return wrap("ensure shared link", err)
}

// RegisterAdvertiserLink makes url the campaign's shared link, awaiting its
// proving join request, and drops the link it replaces (a system link among
// them is revoked by the maintainer). The same URL live on another campaign
// is a conflict. Registering the URL already live here changes nothing.
func (s *Store) RegisterAdvertiserLink(ctx context.Context, campaign, chat int64, url string, now time.Time) (SharedLink, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return SharedLink{}, wrap("register advertiser link", err)
	}
	defer tx.Rollback(ctx)
	cur, err := scanSharedLink(tx.QueryRow(ctx,
		`select `+sharedLinkColumns+` from campaign_shared_links l where l.campaign_id = $1 and l.dropped_at is null for update`, campaign))
	switch {
	case err == nil && cur.Source == LinkSourceAdvertiser && cur.URL == url && cur.ChatID == chat:
		return cur, wrap("register advertiser link", tx.Commit(ctx))
	case err != nil && !errors.Is(err, pgx.ErrNoRows):
		return SharedLink{}, wrap("register advertiser link", err)
	}
	if _, err := tx.Exec(ctx, `
		update campaign_shared_links set state = 'dropped', dropped_at = $2, retry_at = $2, updated_at = $2
		 where campaign_id = $1 and dropped_at is null`, campaign, now); err != nil {
		return SharedLink{}, wrap("register advertiser link", err)
	}
	out, err := scanSharedLink(tx.QueryRow(ctx, `
		insert into campaign_shared_links (campaign_id, chat_id, source, url, state, retry_at)
		values ($1, $2, 'advertiser', $3, 'awaiting_test', $4)
		returning `+strings.ReplaceAll(sharedLinkColumns, "l.", ""), campaign, chat, url, now))
	if err != nil {
		return SharedLink{}, wrap("register advertiser link", err)
	}
	return out, wrap("register advertiser link", tx.Commit(ctx))
}

// DropSharedLink drops a campaign's live shared link so the system makes
// one instead (or the campaign moved chat / ended). A dropped system link
// is revoked by the maintainer; an advertiser's is simply no longer used.
func (s *Store) DropSharedLink(ctx context.Context, campaign int64, now time.Time) error {
	_, err := s.pool.Exec(ctx, `
		update campaign_shared_links set state = 'dropped', dropped_at = $2, retry_at = $2, updated_at = $2
		 where campaign_id = $1 and dropped_at is null`, campaign, now)
	return wrap("drop shared link", err)
}

// DueSharedLinks claims up to limit system links to make, one per chat so a
// chat is asked about once a pass, until retry. Only a campaign that is
// running and covered gets its link made.
func (s *Store) DueSharedLinks(ctx context.Context, now, retry time.Time, limit int) ([]SharedLink, error) {
	return s.sharedLinks(ctx, "due shared links", `
		with due as (
		    select id from (
		        select distinct on (l.chat_id) l.id, l.retry_at
		          from campaign_shared_links l
		          join campaigns c on c.id = l.campaign_id and c.chat_id = l.chat_id
		         where l.dropped_at is null and l.state = 'making' and l.retry_at <= $1
		           and c.kind = 'join' and c.state = 'active' and c.readiness = 'covered'
		           and c.ended_at is null and coalesce(c.start_at <= now(), true) and coalesce(c.end_at > now(), true)
		         order by l.chat_id, l.retry_at, l.id
		    ) x order by retry_at, id limit $3
		)
		update campaign_shared_links l set retry_at = $2, updated_at = $1 from due
		 where l.id = due.id and l.retry_at <= $1
		returning `+sharedLinkColumns, now, retry, limit)
}

// SharedLinkMade activates a system link the member-bot confirmed Telegram
// made as a join-request link.
func (s *Store) SharedLinkMade(ctx context.Context, id int64, url, bot string, now time.Time) error {
	_, err := s.pool.Exec(ctx, `
		update campaign_shared_links
		   set url = $2, bot = $3, state = 'active', made_at = $4, active_at = $4,
		       error = '', attempts = 0, retry_at = $4, updated_at = $4
		 where id = $1 and state = 'making' and dropped_at is null`, id, url, bot, now)
	return wrap("shared link made", err)
}

// SharedLinkFailed records a failed attempt to make a system link.
func (s *Store) SharedLinkFailed(ctx context.Context, id int64, reason string, retry time.Time) error {
	_, err := s.pool.Exec(ctx, `
		update campaign_shared_links set error = $2, attempts = attempts + 1, retry_at = $3, updated_at = now()
		 where id = $1`, id, reason, retry)
	return wrap("shared link failed", err)
}

// DelaySharedChat holds a chat's system link back until then.
func (s *Store) DelaySharedChat(ctx context.Context, chat int64, until time.Time) error {
	_, err := s.pool.Exec(ctx, `
		update campaign_shared_links set retry_at = greatest(retry_at, $2), updated_at = now()
		 where chat_id = $1 and dropped_at is null and state = 'making'`, chat, until)
	return wrap("delay shared link", err)
}

// VerifyAdvertiserLink activates an advertiser's link a real join request
// just proved. It reports whether this call was the proving one.
func (s *Store) VerifyAdvertiserLink(ctx context.Context, id int64, now time.Time) (bool, error) {
	tag, err := s.pool.Exec(ctx, `
		update campaign_shared_links
		   set state = 'active', verified_at = $2, active_at = $2, error = '', updated_at = $2
		 where id = $1 and state = 'awaiting_test' and dropped_at is null`, id, now)
	return tag.RowsAffected() == 1, wrap("verify advertiser link", err)
}

// DropUnwantedShared drops the shared links of campaigns that were
// rejected or deleted, or moved to another chat. An exhausted campaign
// keeps its link: funding reactivates it, and an advertiser's proved link
// must not need proving again.
func (s *Store) DropUnwantedShared(ctx context.Context, now time.Time) error {
	_, err := s.pool.Exec(ctx, `
		update campaign_shared_links l
		   set state = 'dropped', dropped_at = $1, retry_at = $1, updated_at = $1
		  from campaigns c
		 where c.id = l.campaign_id and l.dropped_at is null
		   and (c.state in ('rejected', 'deleted') or c.chat_id is distinct from l.chat_id)`, now)
	return wrap("drop unwanted shared links", err)
}

// MadeSharedLinks lists live, active system links whose maker is known.
func (s *Store) MadeSharedLinks(ctx context.Context) ([]SharedLink, error) {
	return s.sharedLinks(ctx, "made shared links", `
		select `+sharedLinkColumns+` from campaign_shared_links l
		 where l.dropped_at is null and l.source = 'system' and l.state = 'active' and l.bot <> ''
		 order by l.chat_id, l.id`)
}

// SetSharedMissing records since when a system link's maker is not seen
// able to invite; the zero time clears it.
func (s *Store) SetSharedMissing(ctx context.Context, id int64, since time.Time) error {
	_, err := s.pool.Exec(ctx, `update campaign_shared_links set missing_since = $2, updated_at = now() where id = $1`, id, nullTime(since))
	return wrap("shared link maker", err)
}

// DropSharedLinkByID drops one link and queues its system replacement at
// once: its maker can no longer invite, so it stopped working.
func (s *Store) DropSharedLinkByID(ctx context.Context, l SharedLink, now time.Time) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return wrap("drop shared link", err)
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `
		update campaign_shared_links set state = 'dropped', dropped_at = $2, retry_at = $2, updated_at = $2
		 where id = $1 and dropped_at is null`, l.ID, now); err != nil {
		return wrap("drop shared link", err)
	}
	if _, err := tx.Exec(ctx, `
		insert into campaign_shared_links (campaign_id, chat_id, source, name, state, retry_at)
		values ($1, $2, 'system', $3, 'making', $4)
		on conflict (campaign_id) where dropped_at is null do nothing`,
		l.Campaign, l.ChatID, l.Name, now); err != nil {
		return wrap("drop shared link", err)
	}
	return wrap("drop shared link", tx.Commit(ctx))
}

// SharedToRevoke lists dropped system links still to take back in Telegram.
func (s *Store) SharedToRevoke(ctx context.Context, now time.Time, limit int) ([]SharedLink, error) {
	return s.sharedLinks(ctx, "shared links to revoke", `
		select `+sharedLinkColumns+` from campaign_shared_links l
		 where l.dropped_at is not null and l.revoked_at is null and l.source = 'system'
		   and l.url <> '' and l.retry_at <= $1
		 order by l.retry_at, l.id limit $2`, now, limit)
}

// SharedRevoked closes a dropped system link: taken back, or given up on.
func (s *Store) SharedRevoked(ctx context.Context, id int64, now time.Time) error {
	_, err := s.pool.Exec(ctx, `update campaign_shared_links set revoked_at = $2, updated_at = $2 where id = $1`, id, now)
	return wrap("shared link revoked", err)
}

// ── click intents ──────────────────────────────────────────────────────────

// Intent is one recorded click: this user, in this origin bot, asked to
// join this campaign's chat, and until ExpiresAt that click attributes
// their join request to that bot.
type Intent struct {
	ID         int64
	Campaign   int64
	ChatID     int64
	Instance   string
	Kind       string // owned, granted: the seat the click came from
	User       int64
	Nonce      string
	Signature  []byte
	IssuedAt   time.Time
	ExpiresAt  time.Time
	ConsumedAt time.Time
}

const intentColumns = `id, campaign_id, chat_id, instance, kind, user_id, nonce, signature, issued_at, expires_at, consumed_at`

func scanIntent(row pgx.Row) (Intent, error) {
	var (
		i        Intent
		consumed *time.Time
	)
	err := row.Scan(&i.ID, &i.Campaign, &i.ChatID, &i.Instance, &i.Kind, &i.User, &i.Nonce, &i.Signature, &i.IssuedAt, &i.ExpiresAt, &consumed)
	if consumed != nil {
		i.ConsumedAt = *consumed
	}
	return i, err
}

// RecordIntent writes one click. The same nonce from the same instance
// again is the same click replayed: the stored row comes back and created
// is false, so the caller can refuse it if the facts disagree.
func (s *Store) RecordIntent(ctx context.Context, in Intent) (stored Intent, created bool, err error) {
	row := s.pool.QueryRow(ctx, `
		with ins as (
		    insert into join_intents (campaign_id, chat_id, instance, kind, user_id, nonce, signature, issued_at, expires_at)
		    values ($1, $2, $3, $4, $5, $6, $7, $8, $9)
		    on conflict (instance, nonce) where nonce <> '' do nothing
		    returning `+intentColumns+`
		)
		select * from ins
		union all
		select `+intentColumns+` from join_intents where instance = $3 and nonce = $6 and not exists (select 1 from ins)
		limit 1`,
		in.Campaign, in.ChatID, in.Instance, in.Kind, in.User, in.Nonce, in.Signature, in.IssuedAt, in.ExpiresAt)
	stored, err = scanIntent(row)
	if err != nil {
		return Intent{}, false, wrap("record intent", err)
	}
	// A replay returns the first row, whose signature is the first click's;
	// the caller compares the facts and the signature it computed.
	created = string(stored.Signature) == string(in.Signature) && stored.Campaign == in.Campaign && stored.User == in.User
	return stored, created, nil
}

// VoidIntent marks an intent as never counting (a forged signature, say).
func (s *Store) VoidIntent(ctx context.Context, id int64, now time.Time) error {
	_, err := s.pool.Exec(ctx, `update join_intents set voided_at = $2 where id = $1 and consumed_at is null and voided_at is null`, id, now)
	return wrap("void intent", err)
}

// ConsumeIntent takes the latest valid intent for a join request — issued
// before the request, not yet expired at it — marks it consumed and voids
// the person's other open intents for the campaign, so exactly one bot can
// ever be paid for this join. ok is false when no intent is valid: the
// request is then pending and pays nobody.
func (s *Store) ConsumeIntent(ctx context.Context, campaign, chat, user int64, at time.Time) (Intent, bool, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Intent{}, false, wrap("consume intent", err)
	}
	defer tx.Rollback(ctx)
	out, err := scanIntent(tx.QueryRow(ctx, `
		update join_intents set consumed_at = $4
		 where id = (select id from join_intents
		              where campaign_id = $1 and chat_id = $2 and user_id = $3
		                and consumed_at is null and voided_at is null
		                and issued_at <= $4 and expires_at >= $4
		              order by issued_at desc, id desc limit 1 for update)
		returning `+intentColumns, campaign, chat, user, at))
	if errors.Is(err, pgx.ErrNoRows) {
		return Intent{}, false, wrap("consume intent", tx.Commit(ctx))
	}
	if err != nil {
		return Intent{}, false, wrap("consume intent", err)
	}
	if _, err := tx.Exec(ctx, `
		update join_intents set voided_at = $4
		 where campaign_id = $1 and chat_id = $2 and user_id = $3
		   and consumed_at is null and voided_at is null`, campaign, chat, user, at); err != nil {
		return Intent{}, false, wrap("consume intent", err)
	}
	return out, true, wrap("consume intent", tx.Commit(ctx))
}

// ConsumedIntent is the intent a join request already consumed for this
// person and campaign, which the join that follows is attributed by. ok is
// false when no request was ever attributed: an organic or leaked-link
// join, which pays nobody.
func (s *Store) ConsumedIntent(ctx context.Context, campaign, chat, user int64) (Intent, bool, error) {
	out, err := scanIntent(s.pool.QueryRow(ctx, `
		select `+intentColumns+` from join_intents
		 where campaign_id = $1 and chat_id = $2 and user_id = $3 and consumed_at is not null
		 order by consumed_at desc, id desc limit 1`, campaign, chat, user))
	if errors.Is(err, pgx.ErrNoRows) {
		return Intent{}, false, nil
	}
	return out, err == nil, wrap("consumed intent", err)
}

// CountedInside reports whether the person is already counted as a member
// of the chat (a paying row, still inside): a duplicate membership.
func (s *Store) CountedInside(ctx context.Context, chat, user int64) (bool, error) {
	var inside bool
	err := s.pool.QueryRow(ctx, `
		select exists (select 1 from memberships
		                where chat_id = $1 and user_id = $2 and joined_at is not null
		                  and left_at is null and void_reason = '')`, chat, user).Scan(&inside)
	return inside, wrap("counted inside", err)
}

// JoinRequestRow is one decided join request, kept so a retry replays the
// decision and the panel can show why a request waits.
type JoinRequestRow struct {
	Campaign int64 // 0: no campaign's link
	ChatID   int64
	User     int64
	LinkURL  string
	LinkName string
	IntentID int64 // 0: none consumed
	Decision string
	Reason   string
	At       time.Time
}

// RecordJoinRequest writes a decision once per (chat, user, link, time).
// created is false when the same request was already decided; the stored
// row is then returned, so the caller replays it instead of deciding again.
func (s *Store) RecordJoinRequest(ctx context.Context, r JoinRequestRow) (stored JoinRequestRow, created bool, err error) {
	var campaign, intent *int64
	if r.Campaign > 0 {
		campaign = &r.Campaign
	}
	if r.IntentID > 0 {
		intent = &r.IntentID
	}
	err = s.pool.QueryRow(ctx, `
		with ins as (
		    insert into join_requests (campaign_id, chat_id, user_id, link_url, link_name, intent_id, decision, reason, at)
		    values ($1, $2, $3, $4, $5, $6, $7, $8, $9)
		    on conflict (chat_id, user_id, link_url, at) do nothing
		    returning campaign_id, intent_id, decision, reason
		)
		select coalesce((select campaign_id from ins), (select campaign_id from join_requests where chat_id = $2 and user_id = $3 and link_url = $4 and at = $9)),
		       coalesce((select intent_id from ins), (select intent_id from join_requests where chat_id = $2 and user_id = $3 and link_url = $4 and at = $9)),
		       coalesce((select decision from ins), (select decision from join_requests where chat_id = $2 and user_id = $3 and link_url = $4 and at = $9)),
		       coalesce((select reason from ins), (select reason from join_requests where chat_id = $2 and user_id = $3 and link_url = $4 and at = $9)),
		       exists (select 1 from ins)`,
		campaign, r.ChatID, r.User, r.LinkURL, r.LinkName, intent, r.Decision, r.Reason, r.At).
		Scan(&campaign, &intent, &stored.Decision, &stored.Reason, &created)
	if err != nil {
		return JoinRequestRow{}, false, wrap("record join request", err)
	}
	stored.Campaign, stored.ChatID, stored.User = r.Campaign, r.ChatID, r.User
	stored.LinkURL, stored.LinkName, stored.At = r.LinkURL, r.LinkName, r.At
	if campaign != nil {
		stored.Campaign = *campaign
	}
	if intent != nil {
		stored.IntentID = *intent
	}
	return stored, created, nil
}

// JoinRequestDecision is the recorded decision of a request, if any.
func (s *Store) JoinRequestDecision(ctx context.Context, chat, user int64, linkURL string, at time.Time) (JoinRequestRow, bool, error) {
	var (
		r        JoinRequestRow
		campaign *int64
		intent   *int64
	)
	err := s.pool.QueryRow(ctx, `
		select campaign_id, intent_id, decision, reason from join_requests
		 where chat_id = $1 and user_id = $2 and link_url = $3 and at = $4`, chat, user, linkURL, at).
		Scan(&campaign, &intent, &r.Decision, &r.Reason)
	if errors.Is(err, pgx.ErrNoRows) {
		return JoinRequestRow{}, false, nil
	}
	if err != nil {
		return JoinRequestRow{}, false, wrap("join request decision", err)
	}
	r.ChatID, r.User, r.LinkURL, r.At = chat, user, linkURL, at
	if campaign != nil {
		r.Campaign = *campaign
	}
	if intent != nil {
		r.IntentID = *intent
	}
	return r, true, nil
}
