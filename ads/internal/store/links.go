package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// Link is the invite link one bot shows for one join campaign. URL is "" until
// the member-bot made it.
type Link struct {
	ID           int64
	Campaign     int64
	Instance     string
	ChatID       int64
	Kind         string // owned, granted: the seat it was wanted for
	URL          string
	Bot          string // the pool bot that made it, "" when not said
	Attempts     int
	MissingSince time.Time
	Dropped      bool
}

const linkColumns = `l.id, l.campaign_id, l.instance, l.chat_id, l.kind, l.url, l.bot, l.attempts, l.missing_since, l.dropped_at is not null`

func scanLink(row pgx.Row) (Link, error) {
	var (
		l       Link
		missing *time.Time
	)
	err := row.Scan(&l.ID, &l.Campaign, &l.Instance, &l.ChatID, &l.Kind, &l.URL, &l.Bot, &l.Attempts, &missing, &l.Dropped)
	if missing != nil {
		l.MissingSince = *missing
	}
	return l, err
}

func (s *Store) links(ctx context.Context, op, query string, args ...any) ([]Link, error) {
	rows, err := s.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, wrap(op, err)
	}
	defer rows.Close()
	out := []Link{}
	for rows.Next() {
		l, err := scanLink(rows)
		if err != nil {
			return nil, wrap(op, err)
		}
		out = append(out, l)
	}
	return out, wrap(op, rows.Err())
}

// LinksFor is a bot's live links, by campaign.
func (s *Store) LinksFor(ctx context.Context, instance string) (map[int64]Link, error) {
	list, err := s.links(ctx, "links of a bot", `select `+linkColumns+` from campaign_links l where l.instance = $1 and l.dropped_at is null`, instance)
	if err != nil {
		return nil, err
	}
	out := make(map[int64]Link, len(list))
	for _, l := range list {
		out[l.Campaign] = l
	}
	return out, nil
}

// FirstMade is when a bot first had a link of its own, per campaign, dropped
// links included: from then on it no longer shows the campaign's legacy link.
func (s *Store) FirstMade(ctx context.Context, instance string) (map[int64]time.Time, error) {
	rows, err := s.pool.Query(ctx, `select campaign_id, min(made_at) from campaign_links where instance = $1 and made_at is not null group by campaign_id`, instance)
	if err != nil {
		return nil, wrap("first links", err)
	}
	defer rows.Close()
	out := map[int64]time.Time{}
	for rows.Next() {
		var (
			id int64
			at time.Time
		)
		if err := rows.Scan(&id, &at); err != nil {
			return nil, wrap("first links", err)
		}
		out[id] = at
	}
	return out, wrap("first links", rows.Err())
}

// WantLink says a bot is to show a campaign: its link is queued, or the one it
// has is marked as still in use.
func (s *Store) WantLink(ctx context.Context, instance string, campaign, chat int64, kind string, now time.Time) error {
	_, err := s.pool.Exec(ctx, `
		insert into campaign_links (campaign_id, instance, chat_id, kind, retry_at, used_at)
		values ($1, $2, $3, $4, $5, $5)
		on conflict (campaign_id, instance) where dropped_at is null do update set used_at = excluded.used_at, kind = excluded.kind`,
		campaign, instance, chat, kind, now)
	return wrap("want link", err)
}

// DueLinks claims up to limit links to make, one per chat so that a chat is
// asked about once a pass, until retry. A claim that is never answered becomes
// due again then.
func (s *Store) DueLinks(ctx context.Context, now, retry time.Time, limit int) ([]Link, error) {
	return s.links(ctx, "due links", `
		with due as (
		    select id from (
		        select distinct on (l.chat_id) l.id, l.retry_at
		          from campaign_links l join campaigns c on c.id = l.campaign_id and c.chat_id = l.chat_id
		         where l.dropped_at is null and l.url = '' and l.retry_at <= $1 and c.state = 'active' and c.readiness = 'covered' and c.ended_at is null and coalesce(c.start_at <= now(), true) and coalesce(c.end_at > now(), true)
		         order by l.chat_id, l.retry_at, l.id
		    ) x order by retry_at, id limit $3
		)
		update campaign_links l set retry_at = $2 from due where l.id = due.id and l.retry_at <= $1
		returning `+linkColumns, now, retry, limit)
}

// LinkMade stores the made link. One that was dropped while it was being made
// keeps its URL, so it is revoked.
func (s *Store) LinkMade(ctx context.Context, id int64, url, bot string, now time.Time) error {
	_, err := s.pool.Exec(ctx, `
		update campaign_links set url = $2, bot = $3, made_at = $4, error = '', attempts = 0,
		       revoked_at = null, retry_at = $4
		 where id = $1 and url = ''`, id, url, bot, now)
	return wrap("link made", err)
}

// LinkFailed records a failed attempt and when to try again.
func (s *Store) LinkFailed(ctx context.Context, id int64, reason string, retry time.Time) error {
	_, err := s.pool.Exec(ctx, `update campaign_links set error = $2, attempts = attempts + 1, retry_at = $3 where id = $1`, id, reason, retry)
	return wrap("link failed", err)
}

// DelayChat holds every link still to make in a chat back until then: Telegram
// asked the chat's bot to wait.
func (s *Store) DelayChat(ctx context.Context, chat int64, until time.Time) error {
	_, err := s.pool.Exec(ctx, `
		update campaign_links set retry_at = greatest(retry_at, $2) where chat_id = $1 and dropped_at is null and url = ''`, chat, until)
	return wrap("delay chat", err)
}

// LinkByID reads a link, dropped or not: a late report must still find its
// bot. ok is false when there is none.
func (s *Store) LinkByID(ctx context.Context, id int64) (Link, bool, error) {
	l, err := scanLink(s.pool.QueryRow(ctx, `select `+linkColumns+` from campaign_links l where l.id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return Link{}, false, nil
	}
	return l, err == nil, wrap("read link", err)
}

// DropUnwanted drops the links of campaigns that ended or moved to another
// chat, and of bots that have not shown theirs since idle.
func (s *Store) DropUnwanted(ctx context.Context, idle, now time.Time) error {
	_, err := s.pool.Exec(ctx, `
		update campaign_links l set dropped_at = $2, retry_at = $2, attempts = 0
		  from campaigns c
		 where c.id = l.campaign_id and l.dropped_at is null
		   and (c.state in ('rejected', 'deleted', 'exhausted') or c.chat_id is distinct from l.chat_id or l.used_at < $1)`, idle, now)
	return wrap("drop links", err)
}

// ToRevoke lists dropped links still to take back in Telegram. A dropped one
// that was never made has nothing to take back and is closed here.
func (s *Store) ToRevoke(ctx context.Context, now time.Time, limit int) ([]Link, error) {
	if _, err := s.pool.Exec(ctx, `update campaign_links set revoked_at = $1 where dropped_at is not null and revoked_at is null and url = ''`, now); err != nil {
		return nil, wrap("close links", err)
	}
	return s.links(ctx, "links to revoke", `
		select `+linkColumns+` from campaign_links l
		 where l.dropped_at is not null and l.revoked_at is null and l.retry_at <= $1
		 order by l.retry_at, l.id limit $2`, now, limit)
}

// Revoked closes a dropped link: taken back, or given up on.
func (s *Store) Revoked(ctx context.Context, id int64, now time.Time) error {
	_, err := s.pool.Exec(ctx, `update campaign_links set revoked_at = $2 where id = $1`, id, now)
	return wrap("revoked link", err)
}

// MadeLinks lists the live, made links whose maker is known; chat 0 means all.
func (s *Store) MadeLinks(ctx context.Context, chat int64) ([]Link, error) {
	return s.links(ctx, "made links", `
		select `+linkColumns+` from campaign_links l
		 where l.dropped_at is null and l.url <> '' and l.bot <> '' and ($1::bigint = 0 or l.chat_id = $1)
		 order by l.chat_id, l.id`, chat)
}

// SetMissing records since when a link's maker is not seen able to invite;
// the zero time clears it.
func (s *Store) SetMissing(ctx context.Context, id int64, since time.Time) error {
	_, err := s.pool.Exec(ctx, `update campaign_links set missing_since = $2 where id = $1`, id, nullTime(since))
	return wrap("link maker", err)
}

// DropLink drops one link: it no longer works and another is to be made.
func (s *Store) DropLink(ctx context.Context, id int64, now time.Time) error {
	_, err := s.pool.Exec(ctx, `update campaign_links set dropped_at = $2, retry_at = $2, attempts = 0 where id = $1 and dropped_at is null`, id, now)
	return wrap("drop link", err)
}

// EvictIdle drops the made links of a chat that were shown longest ago and not
// since idle, and returns how many: room for a new one where Telegram caps them.
func (s *Store) EvictIdle(ctx context.Context, chat int64, idle, now time.Time, limit int) (int, error) {
	tag, err := s.pool.Exec(ctx, `
		update campaign_links set dropped_at = $3, retry_at = $3, attempts = 0
		 where id in (select id from campaign_links
		               where chat_id = $1 and dropped_at is null and url <> '' and used_at < $2
		               order by used_at, id limit $4)`, chat, idle, now, limit)
	return int(tag.RowsAffected()), wrap("evict links", err)
}

// BotCounts is how many free and paid bots the ads service places seats on.
func (s *Store) BotCounts(ctx context.Context) (free, paid int, err error) {
	err = s.pool.QueryRow(ctx, `select count(*) filter (where free), count(*) filter (where not free) from instances`).Scan(&free, &paid)
	return free, paid, wrap("count bots", err)
}
