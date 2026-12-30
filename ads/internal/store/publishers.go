package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	linkv1 "github.com/mrjvadi/platform-contracts/link/v1"

	"github.com/mrjvadi/ads/internal/trust"
)

// Publisher chats: channels and groups whose owners earn from join campaigns.

// PubChat is one publisher chat.
type PubChat struct {
	ID       int64
	Kind     string // channel, group
	Title    string
	Username string
	Owner    int64
	Members  int
	State    string

	RateMinor int64
	RateAsset string
	Tier      string
	Score     int
	Q         float64

	Approval string
	Windows  []linkv1.Window
	DailyCap int
	Bot      string // "<kind>/<id>"

	CanPost, CanDelete bool
	MeasuringSince     time.Time
	ScoredAt           time.Time
	CreatedAt          time.Time
}

// Chat states (publisherv1's, repeated so the store has no contract import for them).
const (
	ChatMeasuring  = "measuring"
	ChatReview     = "review"
	ChatActive     = "active"
	ChatDisabled   = "disabled"
	ChatBanned     = "banned"
	ChatSuspicious = "suspicious"
)

// Source is the key the chat's memberships are stored under.
func (c PubChat) Source() string { return SourceOf(c.Kind, c.ID) }

// SourceOf builds a publisher source key.
func SourceOf(kind string, chat int64) string {
	if kind == "group" {
		return "grp:" + strconv.FormatInt(chat, 10)
	}
	return "chan:" + strconv.FormatInt(chat, 10)
}

// ParseSource splits "chan:<id>" / "grp:<id>".
func ParseSource(source string) (kind string, chat int64, ok bool) {
	for prefix, k := range map[string]string{"chan:": "channel", "grp:": "group"} {
		if rest, found := strings.CutPrefix(source, prefix); found {
			id, err := strconv.ParseInt(rest, 10, 64)
			return k, id, err == nil && id != 0
		}
	}
	return "", 0, false
}

const chatColumns = `chat_id, kind, title, username, owner, members, state, rate_minor, rate_asset, tier, score, q,
	approval, windows, daily_cap, bot, can_post, can_delete, measuring_since, scored_at, created_at`

func scanChat(row pgx.Row) (PubChat, error) {
	var (
		c         PubChat
		raw       []byte
		measuring *time.Time
		scoredAt  *time.Time
	)
	err := row.Scan(&c.ID, &c.Kind, &c.Title, &c.Username, &c.Owner, &c.Members, &c.State, &c.RateMinor, &c.RateAsset, &c.Tier, &c.Score, &c.Q,
		&c.Approval, &raw, &c.DailyCap, &c.Bot, &c.CanPost, &c.CanDelete, &measuring, &scoredAt, &c.CreatedAt)
	if err != nil {
		return c, err
	}
	if measuring != nil {
		c.MeasuringSince = *measuring
	}
	if scoredAt != nil {
		c.ScoredAt = *scoredAt
	}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &c.Windows); err != nil {
			return c, fmt.Errorf("store: chat %d windows: %w", c.ID, err)
		}
	}
	return c, nil
}

// PublisherChat reads one chat.
func (s *Store) PublisherChat(ctx context.Context, id int64) (PubChat, error) {
	c, err := scanChat(s.pool.QueryRow(ctx, `select `+chatColumns+` from publisher_chats where chat_id = $1`, id))
	return c, wrap("read publisher chat", err)
}

// ChatFilter narrows a listing.
type ChatFilter struct {
	Kind, State, Query string
	Owner              int64 // 0 = any
	After              int64 // cursor: chats with a larger id
	Limit              int
}

// PublisherChats lists chats ordered by id, with the total that matches.
func (s *Store) PublisherChats(ctx context.Context, f ChatFilter) ([]PubChat, int, error) {
	if f.Limit <= 0 || f.Limit > 200 {
		f.Limit = 50
	}
	owner := int64(0)
	if n, err := strconv.ParseInt(strings.TrimSpace(f.Query), 10, 64); err == nil {
		owner = n
	}
	where := `($1 = '' or kind = $1) and ($2 = '' or state = $2) and ($3::bigint = 0 or owner = $3)
		and ($4 = '' or title ilike '%' || $4 || '%' or username ilike '%' || $4 || '%' or ($5::bigint <> 0 and owner = $5))`
	var total int
	if err := s.pool.QueryRow(ctx, `select count(*) from publisher_chats where `+where, f.Kind, f.State, f.Owner, strings.TrimSpace(f.Query), owner).Scan(&total); err != nil {
		return nil, 0, wrap("count publisher chats", err)
	}
	rows, err := s.pool.Query(ctx, `select `+chatColumns+` from publisher_chats where `+where+` and chat_id > $6 order by chat_id limit $7`,
		f.Kind, f.State, f.Owner, strings.TrimSpace(f.Query), owner, f.After, f.Limit)
	if err != nil {
		return nil, 0, wrap("list publisher chats", err)
	}
	defer rows.Close()
	var out []PubChat
	for rows.Next() {
		c, err := scanChat(rows)
		if err != nil {
			return nil, 0, wrap("list publisher chats", err)
		}
		out = append(out, c)
	}
	return out, total, wrap("list publisher chats", rows.Err())
}

// ChatsInStates lists every chat in any of the states.
func (s *Store) ChatsInStates(ctx context.Context, states ...string) ([]PubChat, error) {
	rows, err := s.pool.Query(ctx, `select `+chatColumns+` from publisher_chats where state = any($1) order by chat_id`, states)
	if err != nil {
		return nil, wrap("chats in states", err)
	}
	defer rows.Close()
	var out []PubChat
	for rows.Next() {
		c, err := scanChat(rows)
		if err != nil {
			return nil, wrap("chats in states", err)
		}
		out = append(out, c)
	}
	return out, wrap("chats in states", rows.Err())
}

// SeenChat is what a bot reported about a chat.
type SeenChat struct {
	ID        int64
	Kind      string
	Title     string
	Username  string
	Owner     int64
	Members   int
	Bot       string
	CanPost   bool
	CanDelete bool
	At        time.Time

	// For a new chat only.
	State    string
	Q        float64
	DailyCap int
}

// SaveSeen records a chat the first time and refreshes what the bot sees
// afterwards. State, owner and the operator's fields of an existing chat are
// never touched here. created is true for a new chat.
func (s *Store) SaveSeen(ctx context.Context, in SeenChat) (c PubChat, created bool, err error) {
	var since *time.Time
	if in.State == ChatMeasuring {
		since = &in.At
	}
	err = s.pool.QueryRow(ctx, `
		insert into publisher_chats (chat_id, kind, title, username, owner, members, state, q, daily_cap, bot, can_post, can_delete, measuring_since, last_seen)
		values ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14)
		on conflict (chat_id) do update set title = excluded.title, username = excluded.username, members = excluded.members,
		    bot = excluded.bot, can_post = excluded.can_post, can_delete = excluded.can_delete, last_seen = excluded.last_seen
		returning xmax = 0`,
		in.ID, in.Kind, in.Title, in.Username, in.Owner, in.Members, in.State, in.Q, in.DailyCap, in.Bot, in.CanPost, in.CanDelete, since, in.At).Scan(&created)
	if err != nil {
		return PubChat{}, false, wrap("save seen chat", err)
	}
	c, err = s.PublisherChat(ctx, in.ID)
	return c, created, err
}

// ChatPatch changes some fields of a chat; a nil field is unchanged.
type ChatPatch struct {
	State          *string
	RateMinor      *int64
	RateAsset      *string
	Tier           *string
	Score          *int
	Q              *float64
	Approval       *string
	Windows        *[]linkv1.Window
	DailyCap       *int
	Members        *int
	CanPost        *bool
	CanDelete      *bool
	MeasuringSince *time.Time
	ScoredAt       *time.Time
}

// PatchChat applies a patch and returns the chat.
func (s *Store) PatchChat(ctx context.Context, id int64, p ChatPatch) (PubChat, error) {
	var windows []byte
	if p.Windows != nil {
		ws := *p.Windows
		if ws == nil {
			ws = []linkv1.Window{}
		}
		raw, err := json.Marshal(ws)
		if err != nil {
			return PubChat{}, err
		}
		windows = raw
	}
	c, err := scanChat(s.pool.QueryRow(ctx, `
		update publisher_chats set
		    state = coalesce($2, state), rate_minor = coalesce($3, rate_minor), rate_asset = coalesce($4, rate_asset),
		    tier = coalesce($5, tier), score = coalesce($6, score), q = coalesce($7, q), approval = coalesce($8, approval),
		    windows = coalesce($9::jsonb, windows), daily_cap = coalesce($10, daily_cap), members = coalesce($11, members),
		    can_post = coalesce($12, can_post), can_delete = coalesce($13, can_delete),
		    measuring_since = coalesce($14, measuring_since), scored_at = coalesce($15, scored_at)
		 where chat_id = $1
		returning `+chatColumns,
		id, p.State, p.RateMinor, p.RateAsset, p.Tier, p.Score, p.Q, p.Approval, windows, p.DailyCap, p.Members, p.CanPost, p.CanDelete, p.MeasuringSince, p.ScoredAt))
	return c, wrap("patch publisher chat", err)
}

// ResetMeasuring puts a group back to measuring from the given time.
func (s *Store) ResetMeasuring(ctx context.Context, id int64, at time.Time) error {
	_, err := s.pool.Exec(ctx, `update publisher_chats set state = 'measuring', measuring_since = $2 where chat_id = $1`, id, at)
	return wrap("reset measuring", err)
}

// ── samples and reports ────────────────────────────────────────────────────

// AddSample records a member-count reading (the same instant twice is one).
func (s *Store) AddSample(ctx context.Context, chat int64, at time.Time, members int) error {
	_, err := s.pool.Exec(ctx, `insert into publisher_samples (chat_id, at, members) values ($1, $2, $3) on conflict do nothing`, chat, at, members)
	return wrap("add sample", err)
}

// Samples reads a chat's member counts since a time, oldest first.
func (s *Store) Samples(ctx context.Context, chat int64, since time.Time) ([]trust.Sample, error) {
	rows, err := s.pool.Query(ctx, `select at, members from publisher_samples where chat_id = $1 and at >= $2 order by at`, chat, since)
	if err != nil {
		return nil, wrap("samples", err)
	}
	defer rows.Close()
	var out []trust.Sample
	for rows.Next() {
		var x trust.Sample
		if err := rows.Scan(&x.At, &x.Members); err != nil {
			return nil, wrap("samples", err)
		}
		out = append(out, x)
	}
	return out, wrap("samples", rows.Err())
}

// SaveReport keeps a group's latest activity report.
func (s *Store) SaveReport(ctx context.Context, chat int64, day string, score int, report []byte) error {
	_, err := s.pool.Exec(ctx, `
		insert into group_reports (chat_id, day, score, report) values ($1, $2::date, $3, $4)
		on conflict (chat_id) do update set day = excluded.day, score = excluded.score, report = excluded.report, at = now()
		 where group_reports.day <= excluded.day`, chat, day, score, report)
	return wrap("save report", err)
}

// Report is a group's latest report.
type Report struct {
	Day   string
	Score int
	Raw   []byte
}

// LatestReport reads it; ErrNotFound when none came.
func (s *Store) LatestReport(ctx context.Context, chat int64) (Report, error) {
	var r Report
	err := s.pool.QueryRow(ctx, `select to_char(day, 'YYYY-MM-DD'), score, report from group_reports where chat_id = $1`, chat).Scan(&r.Day, &r.Score, &r.Raw)
	return r, wrap("latest report", err)
}

// ── group tiers ────────────────────────────────────────────────────────────

// GroupTier is a score band and its rate.
type GroupTier struct {
	Key, Title string
	MinScore   int
	RateMinor  int64
	RateAsset  string
}

// GroupTiers lists the table by score.
func (s *Store) GroupTiers(ctx context.Context) ([]GroupTier, error) {
	rows, err := s.pool.Query(ctx, `select key, title, min_score, rate_minor, rate_asset from group_tiers order by min_score`)
	if err != nil {
		return nil, wrap("group tiers", err)
	}
	defer rows.Close()
	var out []GroupTier
	for rows.Next() {
		var t GroupTier
		if err := rows.Scan(&t.Key, &t.Title, &t.MinScore, &t.RateMinor, &t.RateAsset); err != nil {
			return nil, wrap("group tiers", err)
		}
		out = append(out, t)
	}
	return out, wrap("group tiers", rows.Err())
}

// SaveGroupTiers replaces the table. A group on a tier that no longer exists
// is moved to the best tier its score still reaches by the caller.
func (s *Store) SaveGroupTiers(ctx context.Context, ts []GroupTier) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return wrap("save group tiers", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `delete from group_tiers`); err != nil {
		return wrap("save group tiers", err)
	}
	for _, t := range ts {
		if _, err := tx.Exec(ctx, `insert into group_tiers (key, title, min_score, rate_minor, rate_asset) values ($1, $2, $3, $4, $5)`,
			t.Key, t.Title, t.MinScore, t.RateMinor, t.RateAsset); err != nil {
			return wrap("save group tiers", err)
		}
	}
	return wrap("save group tiers", tx.Commit(ctx))
}

// ── links and posts ────────────────────────────────────────────────────────

// PubPost is one ad in one chat.
type PubPost struct {
	ID          int64
	Campaign    int64
	ChatID      int64
	State       string // pending, asking, posted, removed, skipped
	MessageID   int
	AskID       string
	AskExpires  time.Time
	PostedAt    time.Time
	ExpiresAt   time.Time
	RemovedAt   time.Time
	Reason      string
	CreatedAt   time.Time
	LinkName    string
	LinkURL     string
	LinkRevoked bool
}

// Post states.
const (
	PostPending = "pending"
	PostAsking  = "asking"
	PostPosted  = "posted"
	PostRemoved = "removed"
	PostSkipped = "skipped"
)

const postColumns = `p.id, p.campaign_id, p.chat_id, p.state, p.message_id, p.ask_id, p.ask_expires_at, p.posted_at, p.expires_at, p.removed_at, p.reason, p.created_at,
	coalesce(l.name, ''), coalesce(l.url, ''), l.revoked_at is not null`

const postFrom = ` from publisher_posts p left join publisher_links l on l.campaign_id = p.campaign_id and l.chat_id = p.chat_id`

func scanPost(row pgx.Row) (PubPost, error) {
	var (
		p                       PubPost
		askExp, posted, removed *time.Time
	)
	err := row.Scan(&p.ID, &p.Campaign, &p.ChatID, &p.State, &p.MessageID, &p.AskID, &askExp, &posted, &p.ExpiresAt, &removed, &p.Reason, &p.CreatedAt,
		&p.LinkName, &p.LinkURL, &p.LinkRevoked)
	if askExp != nil {
		p.AskExpires = *askExp
	}
	if posted != nil {
		p.PostedAt = *posted
	}
	if removed != nil {
		p.RemovedAt = *removed
	}
	return p, err
}

// CreatePost starts the one post of a campaign in a chat. created is false
// when it already exists (a restart, a retry): the existing row is returned.
func (s *Store) CreatePost(ctx context.Context, campaign, chat int64, at, expires time.Time) (PubPost, bool, error) {
	tag, err := s.pool.Exec(ctx, `insert into publisher_posts (campaign_id, chat_id, created_at, expires_at) values ($1, $2, $3, $4) on conflict do nothing`, campaign, chat, at, expires)
	if err != nil {
		return PubPost{}, false, wrap("create post", err)
	}
	p, err := s.Post(ctx, campaign, chat)
	return p, tag.RowsAffected() == 1, err
}

// Post reads the post of a campaign in a chat.
func (s *Store) Post(ctx context.Context, campaign, chat int64) (PubPost, error) {
	p, err := scanPost(s.pool.QueryRow(ctx, `select `+postColumns+postFrom+` where p.campaign_id = $1 and p.chat_id = $2`, campaign, chat))
	return p, wrap("read post", err)
}

// PostByAsk finds the post an approval question belongs to.
func (s *Store) PostByAsk(ctx context.Context, askID string) (PubPost, error) {
	p, err := scanPost(s.pool.QueryRow(ctx, `select `+postColumns+postFrom+` where p.ask_id = $1`, askID))
	return p, wrap("read post by ask", err)
}

// PostsIn lists posts in any of the states, oldest first.
func (s *Store) PostsIn(ctx context.Context, states ...string) ([]PubPost, error) {
	rows, err := s.pool.Query(ctx, `select `+postColumns+postFrom+` where p.state = any($1) order by p.id`, states)
	if err != nil {
		return nil, wrap("posts in states", err)
	}
	defer rows.Close()
	var out []PubPost
	for rows.Next() {
		p, err := scanPost(rows)
		if err != nil {
			return nil, wrap("posts in states", err)
		}
		out = append(out, p)
	}
	return out, wrap("posts in states", rows.Err())
}

// PostsSince counts the posts started in a chat since a time (skipped ones
// do not count against the cap).
func (s *Store) PostsSince(ctx context.Context, chat int64, since time.Time) (int, error) {
	var n int
	err := s.pool.QueryRow(ctx, `select count(*) from publisher_posts where chat_id = $1 and created_at >= $2 and state <> 'skipped'`, chat, since).Scan(&n)
	return n, wrap("posts since", err)
}

// SaveLink stores the invite link of a post once.
func (s *Store) SaveLink(ctx context.Context, campaign, chat int64, name, url string, expires time.Time) error {
	_, err := s.pool.Exec(ctx, `
		insert into publisher_links (campaign_id, chat_id, name, url, expires_at) values ($1, $2, $3, $4, $5) on conflict do nothing`,
		campaign, chat, name, url, nullTime(expires))
	return wrap("save link", err)
}

// RevokeLink marks a link revoked.
func (s *Store) RevokeLink(ctx context.Context, campaign, chat int64, at time.Time) error {
	_, err := s.pool.Exec(ctx, `update publisher_links set revoked_at = coalesce(revoked_at, $3) where campaign_id = $1 and chat_id = $2`, campaign, chat, at)
	return wrap("revoke link", err)
}

// PostUpdate changes a post; a zero field is unchanged.
type PostUpdate struct {
	State      string
	MessageID  int
	AskID      string
	AskExpires time.Time
	PostedAt   time.Time
	RemovedAt  time.Time
	Reason     string
}

// UpdatePost applies an update and returns the post.
func (s *Store) UpdatePost(ctx context.Context, id int64, u PostUpdate) (PubPost, error) {
	_, err := s.pool.Exec(ctx, `
		update publisher_posts set state = coalesce(nullif($2, ''), state), message_id = coalesce(nullif($3, 0), message_id),
		    ask_id = coalesce(nullif($4, ''), ask_id), ask_expires_at = coalesce($5, ask_expires_at),
		    posted_at = coalesce($6, posted_at), removed_at = coalesce($7, removed_at), reason = coalesce(nullif($8, ''), reason)
		 where id = $1`, id, u.State, u.MessageID, u.AskID, nullTime(u.AskExpires), nullTime(u.PostedAt), nullTime(u.RemovedAt), u.Reason)
	if err != nil {
		return PubPost{}, wrap("update post", err)
	}
	p, err := scanPost(s.pool.QueryRow(ctx, `select `+postColumns+postFrom+` where p.id = $1`, id))
	return p, wrap("update post", err)
}

// PublisherCandidates lists the running join campaigns that want publishers,
// that have no post in the chat yet, fewest posts first. The caller checks
// budget, readiness and bans.
func (s *Store) PublisherCandidates(ctx context.Context, chat int64) ([]Campaign, error) {
	rows, err := s.pool.Query(ctx, `
		select `+campaignColumns+` from campaigns c
		 where c.publishers and c.kind = 'join' and c.state = 'active' and c.readiness = 'covered' and c.ended_at is null and coalesce(c.start_at <= now(), true) and coalesce(c.end_at > now(), true)
		   and c.chat_id <> $1
		   and not exists (select 1 from publisher_posts p where p.campaign_id = c.id and p.chat_id = $1)
		 order by (select count(*) from publisher_posts p where p.campaign_id = c.id), c.id`, chat)
	if err != nil {
		return nil, wrap("publisher candidates", err)
	}
	return collectCampaigns(rows)
}

// ── scores ─────────────────────────────────────────────────────────────────

// ScoreRow is one source's score for one day.
type ScoreRow struct {
	Source  string
	Day     string
	Score   int
	Label   string
	Q       float64
	Reasons []trust.Reason
}

type reasonJSON struct {
	Key    string  `json:"key"`
	Value  float64 `json:"value"`
	Points int     `json:"points"`
}

// SaveScoreDay records a source's day once; false means the day was already there.
func (s *Store) SaveScoreDay(ctx context.Context, r ScoreRow) (bool, error) {
	js := make([]reasonJSON, 0, len(r.Reasons))
	for _, x := range r.Reasons {
		js = append(js, reasonJSON(x))
	}
	raw, err := json.Marshal(js)
	if err != nil {
		return false, err
	}
	tag, err := s.pool.Exec(ctx, `
		insert into source_scores (source, day, score, label, q, reasons) values ($1, $2::date, $3, $4, $5, $6)
		on conflict do nothing`, r.Source, r.Day, r.Score, r.Label, r.Q, raw)
	return tag.RowsAffected() == 1, wrap("save score day", err)
}

// ScoreHistory reads a source's last days, oldest first.
func (s *Store) ScoreHistory(ctx context.Context, source string, days int) ([]ScoreRow, error) {
	rows, err := s.pool.Query(ctx, `
		select source, to_char(day, 'YYYY-MM-DD'), score, label, q, reasons from (
		  select * from source_scores where source = $1 order by day desc limit $2) t order by day`, source, days)
	if err != nil {
		return nil, wrap("score history", err)
	}
	defer rows.Close()
	var out []ScoreRow
	for rows.Next() {
		var (
			r   ScoreRow
			raw []byte
		)
		if err := rows.Scan(&r.Source, &r.Day, &r.Score, &r.Label, &r.Q, &raw); err != nil {
			return nil, wrap("score history", err)
		}
		var js []reasonJSON
		if err := json.Unmarshal(raw, &js); err != nil {
			return nil, fmt.Errorf("store: score reasons: %w", err)
		}
		for _, x := range js {
			r.Reasons = append(r.Reasons, trust.Reason(x))
		}
		out = append(out, r)
	}
	return out, wrap("score history", rows.Err())
}

// ── bans ───────────────────────────────────────────────────────────────────

// Ban is a ban record.
type Ban struct {
	ID       int64
	Target   string
	TargetID int64
	By       string
	Reason   string
	At       time.Time
	Active   bool
	LiftedBy string
	LiftedAt time.Time
	Voided   int
}

const banColumns = `id, target, target_id, by, reason, at, active, lifted_by, lifted_at, voided`

func scanBan(row pgx.Row) (Ban, error) {
	var (
		b      Ban
		lifted *time.Time
	)
	err := row.Scan(&b.ID, &b.Target, &b.TargetID, &b.By, &b.Reason, &b.At, &b.Active, &b.LiftedBy, &lifted, &b.Voided)
	if lifted != nil {
		b.LiftedAt = *lifted
	}
	return b, err
}

// AddBan records a ban; one active ban per target, so a second returns the first.
func (s *Store) AddBan(ctx context.Context, b Ban) (Ban, bool, error) {
	out, err := scanBan(s.pool.QueryRow(ctx, `
		insert into bans (target, target_id, by, reason, at, voided) values ($1, $2, $3, $4, $5, $6)
		on conflict (target, target_id) where active do nothing returning `+banColumns, b.Target, b.TargetID, b.By, b.Reason, b.At, b.Voided))
	if errors.Is(err, pgx.ErrNoRows) {
		cur, err := scanBan(s.pool.QueryRow(ctx, `select `+banColumns+` from bans where target = $1 and target_id = $2 and active`, b.Target, b.TargetID))
		return cur, false, wrap("read ban", err)
	}
	return out, true, wrap("add ban", err)
}

// SetBanVoided records how many rows a ban voided.
func (s *Store) SetBanVoided(ctx context.Context, id int64, n int) error {
	_, err := s.pool.Exec(ctx, `update bans set voided = $2 where id = $1`, id, n)
	return wrap("set ban voided", err)
}

// LiftBan ends the active ban of a target; ErrNotFound when there is none.
func (s *Store) LiftBan(ctx context.Context, target string, id int64, by string, at time.Time) (Ban, error) {
	b, err := scanBan(s.pool.QueryRow(ctx, `
		update bans set active = false, lifted_by = $3, lifted_at = $4 where target = $1 and target_id = $2 and active returning `+banColumns, target, id, by, at))
	return b, wrap("lift ban", err)
}

// Banned reports whether the target has an active ban.
func (s *Store) Banned(ctx context.Context, target string, id int64) (bool, error) {
	var ok bool
	err := s.pool.QueryRow(ctx, `select exists (select 1 from bans where target = $1 and target_id = $2 and active)`, target, id).Scan(&ok)
	return ok, wrap("banned", err)
}

// Bans lists bans newest first. Before is a cursor (ids below it).
func (s *Store) Bans(ctx context.Context, target string, activeOnly bool, before int64, limit int) ([]Ban, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	if before <= 0 {
		before = 1<<62 - 1
	}
	rows, err := s.pool.Query(ctx, `
		select `+banColumns+` from bans where ($1 = '' or target = $1) and (not $2 or active) and id < $3 order by id desc limit $4`, target, activeOnly, before, limit)
	if err != nil {
		return nil, wrap("bans", err)
	}
	defer rows.Close()
	var out []Ban
	for rows.Next() {
		b, err := scanBan(rows)
		if err != nil {
			return nil, wrap("bans", err)
		}
		out = append(out, b)
	}
	return out, wrap("bans", rows.Err())
}

// ── audit ──────────────────────────────────────────────────────────────────

// AuditRow is one line of the append-only log.
type AuditRow struct {
	ID        int64
	At        time.Time
	Kind      string
	Actor     string
	Campaign  int64
	Chat      int64
	User      int64
	Source    string
	Minor     *int64
	Asset     string
	WalletKey string
	Detail    string
}

// AddAudit appends a line.
func (s *Store) AddAudit(ctx context.Context, a AuditRow) error {
	_, err := s.pool.Exec(ctx, `
		insert into audit_events (at, kind, actor, campaign, chat, user_id, source, amount, asset, wallet_key, detail)
		values ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)`,
		a.At, a.Kind, a.Actor, a.Campaign, a.Chat, a.User, a.Source, a.Minor, a.Asset, a.WalletKey, a.Detail)
	return wrap("add audit", err)
}

// AuditFilter picks lines: By is campaign, chat or user.
type AuditFilter struct {
	By       string
	ID       int64
	Kinds    []string
	From, To time.Time
	Before   int64
	Limit    int
}

// Audit reads lines newest first.
func (s *Store) Audit(ctx context.Context, f AuditFilter) ([]AuditRow, error) {
	col := map[string]string{"campaign": "campaign", "chat": "chat", "user": "user_id"}[f.By]
	if col == "" {
		return nil, fmt.Errorf("%w: audit scope %q", ErrInvalid, f.By)
	}
	if f.Limit <= 0 || f.Limit > 200 {
		f.Limit = 50
	}
	if f.Before <= 0 {
		f.Before = 1<<62 - 1
	}
	kinds := f.Kinds
	if kinds == nil {
		kinds = []string{}
	}
	rows, err := s.pool.Query(ctx, `
		select id, at, kind, actor, campaign, chat, user_id, source, amount, asset, wallet_key, detail
		  from audit_events
		 where `+col+` = $1 and id < $2 and (cardinality($3::text[]) = 0 or kind = any($3))
		   and ($4::timestamptz is null or at >= $4) and ($5::timestamptz is null or at <= $5)
		 order by id desc limit $6`, f.ID, f.Before, kinds, nullTime(f.From), nullTime(f.To), f.Limit)
	if err != nil {
		return nil, wrap("audit", err)
	}
	defer rows.Close()
	var out []AuditRow
	for rows.Next() {
		var a AuditRow
		if err := rows.Scan(&a.ID, &a.At, &a.Kind, &a.Actor, &a.Campaign, &a.Chat, &a.User, &a.Source, &a.Minor, &a.Asset, &a.WalletKey, &a.Detail); err != nil {
			return nil, wrap("audit", err)
		}
		out = append(out, a)
	}
	return out, wrap("audit", rows.Err())
}

// ── publisher memberships ──────────────────────────────────────────────────

// PubJoin is one join through a publisher's link.
type PubJoin struct {
	Source     string // chan:<id> or grp:<id>
	Chat       int64  // the advertiser's channel
	User       int64
	At         time.Time
	PostedAt   time.Time
	Link       string
	Via        string // chan, grp, bot
	Kind       string // owned, granted; "" is granted
	Thin       bool
	VoidReason string
}

// RecordPubJoin writes a join reported through a link: a publisher's (Via
// chan or grp) or a bot's (Via bot). The first join keeps its timing; a rejoin
// clears left_at (the stay resumes) and is never rewarded twice; an event older
// than the leave already known does not bring the person back. created is true
// when this join is the one that counts, and counted false when the person is
// already counted for another source.
func (s *Store) RecordPubJoin(ctx context.Context, j PubJoin) (created, counted bool, err error) {
	kind := j.Kind
	if kind == "" {
		kind = "granted"
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return false, false, wrap("record join", err)
	}
	defer tx.Rollback(ctx)
	elsewhere, err := countedElsewhere(ctx, tx, j.Source, j.Chat, j.User)
	if err != nil {
		return false, false, wrap("record join", err)
	}
	if elsewhere {
		// Someone counted for another source who left and is back: not a second
		// join, but their time inside goes on where it was counted.
		if _, err := tx.Exec(ctx, `
			update memberships set left_at = null, left_exact = false, join_exact = true, last_seen = $4
			 where chat_id = $1 and user_id = $2 and instance <> $3 and joined_at is not null and void_reason = '' and left_at < $4`,
			j.Chat, j.User, j.Source, j.At); err != nil {
			return false, false, wrap("record join", err)
		}
		return false, false, wrap("record join", tx.Commit(ctx))
	}
	err = tx.QueryRow(ctx, `
		with before as (select joined_at from memberships where instance = $1 and chat_id = $2 and user_id = $3)
		insert into memberships (instance, chat_id, user_id, kind, joined_at, last_seen, first_seen, posted_at, clicked_at, link, via, thin, void_reason, join_exact)
		values ($1, $2, $3, $4, $5, $5, $5, $6, $5, $7, $8, $9, $10, true)
		on conflict (instance, chat_id, user_id) do update set
		    -- a join voided by an outage or a cap never counted: one seen since starts afresh
		    left_at = case when memberships.void_reason in ('outage', 'after_end', 'before_start') and excluded.joined_at > memberships.joined_at then null
		                   when memberships.left_at > excluded.joined_at then memberships.left_at end,
		    -- a rejoin through a link is this link's and this moment's
		    link       = case when memberships.joined_at is null or excluded.joined_at >= memberships.left_at
		                        or (memberships.void_reason in ('outage', 'after_end', 'before_start') and excluded.joined_at > memberships.joined_at) then excluded.link else memberships.link end,
		    join_exact = case when memberships.joined_at is null or excluded.joined_at >= memberships.left_at
		                        or (memberships.void_reason in ('outage', 'after_end', 'before_start') and excluded.joined_at > memberships.joined_at) then true else memberships.join_exact end,
		    last_seen = excluded.last_seen,
		    joined_at = case when memberships.void_reason in ('outage', 'after_end', 'before_start') and excluded.joined_at > memberships.joined_at then excluded.joined_at
		                     else coalesce(memberships.joined_at, excluded.joined_at) end,
		    clicked_at = coalesce(memberships.clicked_at, excluded.clicked_at),
		    void_reason = case when memberships.joined_at is null or (memberships.void_reason in ('outage', 'after_end', 'before_start') and excluded.joined_at > memberships.joined_at)
		                       then excluded.void_reason else memberships.void_reason end
		returning (select joined_at from before) is null`,
		j.Source, j.Chat, j.User, kind, j.At, nullTime(j.PostedAt), j.Link, j.Via, j.Thin, j.VoidReason).Scan(&created)
	if err != nil {
		return false, false, wrap("record join", err)
	}
	return created, true, wrap("record join", tx.Commit(ctx))
}

// RecordLeave ends a person's stay in a chat, whichever source counted it;
// false when none was open. With tombstone set and no row at all, the leave is
// remembered under that source, so a join report arriving after it does not
// open a stay that already ended.
func (s *Store) RecordLeave(ctx context.Context, chat, user int64, at time.Time, tombstone string) (bool, error) {
	tag, err := s.pool.Exec(ctx, `
		update memberships m set left_at = $3, left_exact = true where chat_id = $1 and user_id = $2 and joined_at is not null and joined_at <= $3 and left_at is null
		   -- a repeated report of an older leave must not end a later rejoin
		   and not exists (select 1 from membership_stays s where s.chat_id = m.chat_id and s.user_id = m.user_id
		                    and s.instance = m.instance and s.left_at is null and s.joined_at > $3)`, chat, user, at)
	if err != nil || tag.RowsAffected() > 0 || tombstone == "" {
		return err == nil && tag.RowsAffected() > 0, wrap("record leave", err)
	}
	_, err = s.pool.Exec(ctx, `
		insert into memberships (instance, chat_id, user_id, kind, left_at, left_exact, first_seen)
		select $1, $2, $3, 'granted', $4, true, $4
		 where not exists (select 1 from memberships where chat_id = $2 and user_id = $3)
		on conflict do nothing`, tombstone, chat, user, at)
	return false, wrap("record leave", err)
}

// VoidUser voids every row of a user that has not been paid anything: the
// person's joins pay nobody. It returns the rows voided.
func (s *Store) VoidUser(ctx context.Context, user int64, reason string) (int, error) {
	tag, err := s.pool.Exec(ctx, `update memberships set void_reason = $2 where user_id = $1 and paid_minor = 0 and void_reason = ''`, user, reason)
	return int(tag.RowsAffected()), wrap("void user", err)
}

// VoidSource voids a source's unpaid rows.
func (s *Store) VoidSource(ctx context.Context, source, reason string) (int, error) {
	tag, err := s.pool.Exec(ctx, `update memberships set void_reason = $2 where instance = $1 and paid_minor = 0 and void_reason = ''`, source, reason)
	return int(tag.RowsAffected()), wrap("void source", err)
}

// VoidRow voids one row.
func (s *Store) VoidRow(ctx context.Context, source string, chat, user int64, reason string) error {
	_, err := s.pool.Exec(ctx, `update memberships set void_reason = $4 where instance = $1 and chat_id = $2 and user_id = $3 and paid_minor = 0 and void_reason = ''`, source, chat, user, reason)
	return wrap("void row", err)
}

// SourceObs lists a source's joins since a time, for the timing signals.
func (s *Store) SourceObs(ctx context.Context, source string, since time.Time) ([]trust.Obs, error) {
	return s.obs(ctx, `
		select user_id, posted_at, clicked_at, thin from memberships where instance = $1 and joined_at >= $2
		union all
		select user_id, null::timestamptz, at, false from views where instance = $1 and at >= $2`, source, since)
}

// UserObs lists, per user, their joins anywhere since a time.
func (s *Store) UserObs(ctx context.Context, users []int64, since time.Time) (map[int64][]trust.Obs, error) {
	out := map[int64][]trust.Obs{}
	if len(users) == 0 {
		return out, nil
	}
	list, err := s.obs(ctx, `
		select user_id, posted_at, clicked_at, thin from memberships where user_id = any($1) and joined_at >= $2
		union all
		select user_id, null::timestamptz, at, false from views where user_id = any($1) and at >= $2`, users, since)
	if err != nil {
		return nil, err
	}
	for _, o := range list {
		out[o.User] = append(out[o.User], o)
	}
	return out, nil
}

func (s *Store) obs(ctx context.Context, query string, args ...any) ([]trust.Obs, error) {
	rows, err := s.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, wrap("observations", err)
	}
	defer rows.Close()
	var out []trust.Obs
	for rows.Next() {
		var (
			o               trust.Obs
			posted, clicked *time.Time
		)
		if err := rows.Scan(&o.User, &posted, &clicked, &o.Thin); err != nil {
			return nil, wrap("observations", err)
		}
		if posted != nil {
			o.PostedAt = *posted
		}
		if clicked != nil {
			o.ClickedAt = *clicked
		}
		out = append(out, o)
	}
	return out, wrap("observations", rows.Err())
}

// UserShortStays counts the times a user left a chat within the short-stay
// window, anywhere on the platform.
func (s *Store) UserShortStays(ctx context.Context, user int64) (int, error) {
	var n int
	err := s.pool.QueryRow(ctx, `
		select count(*) from memberships where user_id = $1 and left_at is not null and joined_at is not null
		   and extract(epoch from (left_at - joined_at)) < $2`, user, trust.ShortStaySeconds).Scan(&n)
	return n, wrap("user short stays", err)
}

// JoinRow is a recent join for the operator's view.
type JoinRow struct {
	User       int64
	Source     string
	Campaign   int64
	PostedAt   time.Time
	ClickedAt  time.Time
	JoinedAt   time.Time
	Left       bool
	VoidReason string
}

// RecentJoins lists the latest joins of a source or of a user (the other
// argument zero/empty), newest first.
func (s *Store) RecentJoins(ctx context.Context, source string, user int64, limit int) ([]JoinRow, error) {
	if limit <= 0 || limit > 200 {
		limit = 20
	}
	rows, err := s.pool.Query(ctx, `
		select m.user_id, m.instance, coalesce(c.id, 0), m.posted_at, m.clicked_at, m.joined_at, m.left_at is not null, m.void_reason
		  from memberships m left join campaigns c on c.chat_id = m.chat_id and c.kind = 'join'
		 where m.joined_at is not null and ($1 = '' or m.instance = $1) and ($2::bigint = 0 or m.user_id = $2)
		 order by m.joined_at desc limit $3`, source, user, limit)
	if err != nil {
		return nil, wrap("recent joins", err)
	}
	defer rows.Close()
	var out []JoinRow
	for rows.Next() {
		var (
			j               JoinRow
			posted, clicked *time.Time
		)
		if err := rows.Scan(&j.User, &j.Source, &j.Campaign, &posted, &clicked, &j.JoinedAt, &j.Left, &j.VoidReason); err != nil {
			return nil, wrap("recent joins", err)
		}
		if posted != nil {
			j.PostedAt = *posted
		}
		if clicked != nil {
			j.ClickedAt = *clicked
		}
		out = append(out, j)
	}
	return out, wrap("recent joins", rows.Err())
}

// SourceTotals counts what a source brought and what it was paid.
type SourceTotals struct {
	Joins, Voided, Posts int
	EarnedMinor          int64 // net of paid settlements
	HeldMinor            int64 // net of pending and held settlements
}

// Totals counts for one source (chan:/grp:) or a bot.
func (s *Store) Totals(ctx context.Context, source string, chat int64) (SourceTotals, error) {
	var t SourceTotals
	err := s.pool.QueryRow(ctx, `
		select (select count(*) from memberships where instance = $1 and joined_at is not null),
		       (select count(*) from memberships where instance = $1 and void_reason <> ''),
		       (select count(*) from publisher_posts where chat_id = $2 and state in ('posted', 'removed')),
		       (select coalesce(sum(gross_minor - fee_minor), 0) from settlements where instance = $1 and state = 'paid'),
		       (select coalesce(sum(gross_minor - fee_minor), 0) from settlements where instance = $1 and state in ('pending', 'held'))`,
		source, chat).Scan(&t.Joins, &t.Voided, &t.Posts, &t.EarnedMinor, &t.HeldMinor)
	return t, wrap("source totals", err)
}

// PubDue is one publisher member with something possibly owed.
type PubDue struct {
	Membership
	Price100  int64
	Owner     int64
	Kind      string
	RateMinor int64 // per 1000 joins: the channel's, or its tier's for a group
	Q         float64
	ChatState string
	Stayed    time.Duration // the time paid for: inside and seen, over all stays
	Campaign  Campaign
}

// PublisherDues lists every joined, unvoided publisher member with the
// campaign's price and the chat's rate. A banned chat's rows are not listed:
// they stay unpaid for the operator to decide.
func (s *Store) PublisherDues(ctx context.Context, now time.Time) ([]PubDue, error) {
	rows, err := s.pool.Query(ctx, `
		select m.instance, m.chat_id, m.user_id, m.joined_at, coalesce(m.left_at, 'epoch'::timestamptz), m.paid_minor,
		       c.price_per_100, p.owner, p.kind,
		       case when p.kind = 'channel' then p.rate_minor else coalesce(gt.rate_minor, 0) end, p.q, p.state,
		       c.id, c.advertiser, c.state, c.budget_minor, c.spent_minor, c.refunded_minor, coalesce(t.seconds, 0)
		  from memberships m
		  join campaigns c on c.chat_id = m.chat_id and c.kind = 'join'
		  join publisher_chats p on m.instance = case when p.kind = 'channel' then 'chan:' else 'grp:' end || p.chat_id::text
		  left join group_tiers gt on gt.key = p.tier
		  `+stayed+`
		 where m.via <> 'bot' and m.joined_at is not null and m.void_reason = ''
		   and c.state in ('active', 'exhausted', 'paused') and (c.readiness = 'covered' or `+openGap+`) and p.state <> 'banned'
		 order by m.instance, m.chat_id, m.user_id`, now)
	if err != nil {
		return nil, wrap("publisher dues", err)
	}
	defer rows.Close()
	var out []PubDue
	for rows.Next() {
		var (
			d    PubDue
			paid int64
		)
		if err := rows.Scan(&d.Instance, &d.ChatID, &d.UserID, &d.JoinedAt, &d.LeftAt, &d.PaidMinor, &d.Price100, &d.Owner, &d.Kind, &d.RateMinor, &d.Q, &d.ChatState,
			&d.Campaign.ID, &d.Campaign.Advertiser, &d.Campaign.State, &d.Campaign.BudgetMinor, &d.Campaign.SpentMinor, &d.Campaign.RefundedMinor, &paid); err != nil {
			return nil, wrap("publisher dues", err)
		}
		d.Stayed = time.Duration(paid) * time.Second
		if d.LeftAt.Unix() == 0 {
			d.LeftAt = time.Time{}
		}
		out = append(out, d)
	}
	return out, wrap("publisher dues", rows.Err())
}

// ── small questions ────────────────────────────────────────────────────────

// CampaignTargetsChat reports whether any campaign, in any state, is about
// this chat: such a channel belongs to an advertiser and cannot also publish.
func (s *Store) CampaignTargetsChat(ctx context.Context, chat int64) (bool, error) {
	var ok bool
	err := s.pool.QueryRow(ctx, `select exists (select 1 from campaigns where chat_id = $1)`, chat).Scan(&ok)
	return ok, wrap("campaign targets chat", err)
}

// InstanceIDs lists every bot the service knows.
func (s *Store) InstanceIDs(ctx context.Context) ([]string, error) {
	rows, err := s.pool.Query(ctx, `select instance from instances order by instance`)
	if err != nil {
		return nil, wrap("instance ids", err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, wrap("instance ids", err)
		}
		out = append(out, id)
	}
	return out, wrap("instance ids", rows.Err())
}

// HasScoreDay reports whether a source already has its score for a day.
func (s *Store) HasScoreDay(ctx context.Context, source, day string) (bool, error) {
	var ok bool
	err := s.pool.QueryRow(ctx, `select exists (select 1 from source_scores where source = $1 and day = $2::date)`, source, day).Scan(&ok)
	return ok, wrap("has score day", err)
}

// OpenPosts counts a chat's posts still being decided (pending or asking).
func (s *Store) OpenPosts(ctx context.Context, chat int64) (int, error) {
	var n int
	err := s.pool.QueryRow(ctx, `select count(*) from publisher_posts where chat_id = $1 and state in ('pending', 'asking')`, chat).Scan(&n)
	return n, wrap("open posts", err)
}

// UserTotals counts a user's joins and voided rows.
func (s *Store) UserTotals(ctx context.Context, user int64) (joins, voided int, err error) {
	err = s.pool.QueryRow(ctx, `
		select count(*) filter (where joined_at is not null), count(*) filter (where void_reason <> '') from memberships where user_id = $1`, user).Scan(&joins, &voided)
	return joins, voided, wrap("user totals", err)
}

// BotQuality reads a bot's quality multiplier and whether the daily
// verification blocked it. A bot never scored is q 1, not blocked.
func (s *Store) BotQuality(ctx context.Context, instance string) (q float64, blocked bool, err error) {
	err = s.pool.QueryRow(ctx, `select q, blocked from instances where instance = $1`, instance).Scan(&q, &blocked)
	if errors.Is(err, pgx.ErrNoRows) {
		return 1, false, nil
	}
	return q, blocked, wrap("bot quality", err)
}

// SetBotQuality records the daily verification's result for a bot.
func (s *Store) SetBotQuality(ctx context.Context, instance string, q float64, blocked bool) error {
	_, err := s.pool.Exec(ctx, `update instances set q = $2, blocked = $3 where instance = $1`, instance, q, blocked)
	return wrap("set bot quality", err)
}
