package store

import (
	"context"
	"crypto/rand"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// Reports by id. The figures are read from the rows money is paid from
// (memberships, counted_stays, views); nothing is counted a second time.

// A campaign ended by a cap can be started again; each such run has its own
// ids and figures. Payment does not know about runs.

// ReportRun is the id of one run of a campaign, or of that run on one bot or
// chat.
type ReportRun struct {
	ID       string
	Campaign int64
	Instance string // "" is the whole campaign
	RunNo    int
	Shared   bool
}

// RunRow is one line of a list.
type RunRow struct {
	ReportRun
	Title     string
	Kind      string
	State     string // the campaign's
	EndedAt   *time.Time
	EndReason string
	StartAt   *time.Time
	CreatedAt time.Time
}

// ids leave out the characters people confuse.
const runAlphabet = "23456789ABCDEFGHJKMNPQRSTVWXYZ"

func newRunID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b) // never fails
	for i := range b {
		b[i] = runAlphabet[int(b[i])%len(runAlphabet)]
	}
	return string(b)
}

// pairs lists every campaign and every bot or chat its current run was on.
const pairs = `
	select id as campaign_id, '' as instance from campaigns
	union select c.id, m.instance from campaigns c join memberships m on m.chat_id = c.chat_id
	        and (c.run_from is null or coalesce(m.joined_at, m.first_seen) >= c.run_from)
	union select c.id, s.instance from campaigns c join run_sightings s on s.campaign_id = c.id and s.run_no = c.run_no
	union select c.id, v.instance from campaigns c join views v on v.campaign_id = c.id and (c.run_from is null or v.at >= c.run_from)
	union select c.id, case when p.kind = 'channel' then 'chan:' else 'grp:' end || p.chat_id::text
	        from publisher_posts o join publisher_chats p on p.chat_id = o.chat_id join campaigns c on c.id = o.campaign_id
	       where c.run_from is null or o.removed_at is null or o.removed_at >= c.run_from`

// hasRun says whether x (campaign_id, instance) has an id for the current run.
const hasRun = `exists (select 1 from report_runs r join campaigns k on k.id = r.campaign_id and k.run_no = r.run_no
	where r.campaign_id = x.campaign_id and r.instance = x.instance)`

// EnsureRuns gives an id to whatever of these has none yet. campaign 0 means
// every campaign, without the parts.
func (s *Store) EnsureRuns(ctx context.Context, campaign int64) error {
	q := `select x.campaign_id, x.instance from (select id as campaign_id, '' as instance from campaigns) x
	       where $1 = 0 and not ` + hasRun
	if campaign != 0 {
		q = `select x.campaign_id, x.instance from (` + pairs + `) x where x.campaign_id = $1 and not ` + hasRun
	}
	return s.ensure(ctx, q, campaign)
}

// EnsureInstanceRuns does the same for everything that was on one bot.
func (s *Store) EnsureInstanceRuns(ctx context.Context, instance string) error {
	return s.ensure(ctx, `select x.campaign_id, x.instance from (`+pairs+`) x where x.instance = $1 and not `+hasRun, instance)
}

func (s *Store) ensure(ctx context.Context, query string, arg any) error {
	rows, err := s.pool.Query(ctx, query, arg)
	if err != nil {
		return wrap("report ids", err)
	}
	var runs []ReportRun
	for rows.Next() {
		var r ReportRun
		if err := rows.Scan(&r.Campaign, &r.Instance); err != nil {
			rows.Close()
			return wrap("report ids", err)
		}
		runs = append(runs, r)
	}
	rows.Close()
	if len(runs) == 0 {
		return wrap("report ids", rows.Err())
	}
	// One round trip and one commit, however many are new. An id already taken
	// or a run another reader named first is skipped; the next look fills it.
	batch := &pgx.Batch{}
	for _, r := range runs {
		batch.Queue(`insert into report_runs (id, campaign_id, instance, run_no)
			select $1, id, $3, run_no from campaigns where id = $2 on conflict do nothing`, newRunID(), r.Campaign, r.Instance)
	}
	return wrap("report ids", s.pool.SendBatch(ctx, batch).Close())
}

// RunFilter picks rows of a list. Zero fields match everything.
type RunFilter struct {
	Advertiser string
	Instance   string // the runs on this bot; "" lists whole campaigns
	Campaign   int64  // the parts of this campaign
	Query      string
	Only       int64 // only this campaign
	Run        int   // only this run; 0 is every run
	Offset     int
	Limit      int
}

// Runs lists reports, newest campaign and run first.
func (s *Store) Runs(ctx context.Context, f RunFilter) ([]RunRow, int, error) {
	like := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(f.Query)
	where := ` from report_runs r join campaigns c on c.id = r.campaign_id
		left join campaign_periods p on p.campaign_id = r.campaign_id and p.no = r.run_no
		where ($1 = '' or c.advertiser = $1)
		  and case when $3::bigint <> 0 then r.campaign_id = $3 and r.instance <> '' else r.instance = $2 end
		  and ($6::bigint = 0 or r.campaign_id = $6)
		  and ($7::int = 0 or r.run_no = $7)
		  and ($4 = '' or c.title ilike '%' || $4 || '%' or r.id = upper($5))`
	args := []any{f.Advertiser, f.Instance, f.Campaign, like, f.Query, f.Only, f.Run}
	var total int
	if err := s.pool.QueryRow(ctx, `select count(*)`+where, args...).Scan(&total); err != nil {
		return nil, 0, wrap("reports", err)
	}
	rows, err := s.pool.Query(ctx, `select r.id, r.campaign_id, r.instance, r.run_no, r.shared, c.title, c.kind, c.state::text,
		case when p.no is null then c.ended_at else p.ended_at end,
		case when p.no is null then c.ended_reason else p.ended_reason end,
		case when p.no is null then c.start_at else p.start_at end,
		coalesce(case when p.no is null then c.run_from else p.started_at end, c.created_at)`+
		where+` order by c.id desc, r.run_no desc, r.instance limit $8 offset $9`, append(args, f.Limit, f.Offset)...)
	if err != nil {
		return nil, 0, wrap("reports", err)
	}
	defer rows.Close()
	out := []RunRow{}
	for rows.Next() {
		var r RunRow
		if err := rows.Scan(&r.ID, &r.Campaign, &r.Instance, &r.RunNo, &r.Shared, &r.Title, &r.Kind, &r.State, &r.EndedAt, &r.EndReason, &r.StartAt, &r.CreatedAt); err != nil {
			return nil, 0, wrap("reports", err)
		}
		out = append(out, r)
	}
	return out, total, wrap("reports", rows.Err())
}

// Run reads one report id.
func (s *Store) Run(ctx context.Context, id string) (ReportRun, error) {
	var r ReportRun
	err := s.pool.QueryRow(ctx, `select id, campaign_id, instance, run_no, shared from report_runs where id = $1`, strings.ToUpper(id)).
		Scan(&r.ID, &r.Campaign, &r.Instance, &r.RunNo, &r.Shared)
	return r, wrap("report", err)
}

// ShareRun turns the read-only copy on or off.
func (s *Store) ShareRun(ctx context.Context, id string, on bool) error {
	_, err := s.pool.Exec(ctx, `update report_runs set shared = $2 where id = $1`, id, on)
	return wrap("share report", err)
}

// RunFigures are one run's numbers.
type RunFigures struct {
	Viewers, Joined, StillIn int
}

// memberRows are the memberships of a chat ($1), through one bot or chat when
// $2 is set. A publisher's join reported by the bot itself counts nothing for
// it (PublisherDues), so it is not its.
const memberRows = ` from memberships m where m.chat_id = $1 and ($2 = '' or m.instance = $2)
	and ($2 not like 'chan:%' and $2 not like 'grp:%' or m.via <> 'bot')`

// JoinFigures counts people, not rows: someone counted through two bots is one.
// A run's members are those first counted within it; in a closed run, "still
// in" is as of the moment it closed.
func (s *Store) JoinFigures(ctx context.Context, campaign, chat int64, instance string, w Caps) (RunFigures, error) {
	var f RunFigures
	err := s.pool.QueryRow(ctx, `
		with mine as (select m.user_id,
			case when $4::timestamptz is null then m.left_at is null
			     else exists (select 1 from membership_stays s where s.chat_id = m.chat_id and s.user_id = m.user_id and s.instance = m.instance
			                   and s.joined_at < $4 and (s.left_at is null or s.left_at >= $4)) end as inside`+memberRows+`
			   and m.joined_at is not null and m.void_reason = ''
			   and ($3::timestamptz is null or m.joined_at >= $3) and ($4::timestamptz is null or m.joined_at < $4))
		select count(distinct user_id), count(distinct user_id) filter (where inside) from mine`,
		chat, instance, w.From, w.To).Scan(&f.Joined, &f.StillIn)
	if err != nil {
		return f, wrap("report figures", err)
	}
	// Who was shown the button: the first run's memberships, a later run's
	// sightings. Publisher chats do not say who saw.
	if w.Run <= 1 {
		err = s.pool.QueryRow(ctx, `select count(distinct m.user_id)`+memberRows+`
			and m.instance not like 'chan:%' and m.instance not like 'grp:%' and ($3::timestamptz is null or m.first_seen < $3)`,
			chat, instance, w.To).Scan(&f.Viewers)
	} else {
		err = s.pool.QueryRow(ctx, `select count(distinct user_id) from run_sightings
			where campaign_id = $1 and run_no = $2 and ($3 = '' or instance = $3) and instance not like 'chan:%' and instance not like 'grp:%'`,
			campaign, w.Run, instance).Scan(&f.Viewers)
	}
	return f, wrap("report figures", err)
}

// ViewFigures counts the people a view campaign reached in a run.
func (s *Store) ViewFigures(ctx context.Context, campaign int64, instance string, w Caps) (int, error) {
	var n int
	err := s.pool.QueryRow(ctx, `select count(*) from views where campaign_id = $1 and ($2 = '' or instance = $2) and not flagged
		and ($3::timestamptz is null or at >= $3) and ($4::timestamptz is null or at < $4)`,
		campaign, instance, w.From, w.To).Scan(&n)
	return n, wrap("report views", err)
}

// ChartDay is one Tehran day.
type ChartDay struct {
	Day                 string
	Views, Joined, Left int
}

// Chart is the last 90 days of a run that have anything, oldest first. A person
// is joined on the day of their first counted stay, and left on the day of
// their last one if they are not in by then.
func (s *Store) Chart(ctx context.Context, now time.Time, campaign, chat int64, instance string, w Caps) ([]ChartDay, error) {
	asOf := now
	if w.To != nil {
		asOf = *w.To
	}
	rows, err := s.pool.Query(ctx, `
		with counted as (select distinct m.user_id`+memberRows+` and m.joined_at is not null and m.void_reason = ''
		                  and ($5::timestamptz is null or m.joined_at >= $5) and ($6::timestamptz is null or m.joined_at < $6)),
		     person as (
			select s.user_id, min(s.joined_at) as first,
			       case when bool_and(coalesce(s.left_at <= $4, false)) then max(s.left_at) end as gone
			  from membership_stays s join counted using (user_id)
			 where s.chat_id = $1 and ($2 = '' or s.instance = $2) and s.void_reason = ''
			   and ($5::timestamptz is null or s.joined_at >= $5) and ($6::timestamptz is null or s.joined_at < $6)
			 group by s.user_id),
		     e as (
			select first as at, 0 as views, 1 as joined, 0 as gone from person
			union all select gone, 0, 0, 1 from person where gone is not null
			union all select min(m.first_seen), 1, 0, 0`+memberRows+` and m.instance not like 'chan:%' and m.instance not like 'grp:%'
			                 and $7::int <= 1 and ($6::timestamptz is null or m.first_seen < $6) group by m.user_id
			union all select min(at), 1, 0, 0 from run_sightings where $7::int > 1 and campaign_id = $3 and run_no = $7
			                 and ($2 = '' or instance = $2) and instance not like 'chan:%' and instance not like 'grp:%' group by user_id
			union all select at, 1, 0, 0 from views where campaign_id = $3 and ($2 = '' or instance = $2) and not flagged
			                 and ($5::timestamptz is null or at >= $5) and ($6::timestamptz is null or at < $6))
		select to_char((at at time zone 'Asia/Tehran')::date, 'YYYY-MM-DD') as day, sum(views)::int, sum(joined)::int, sum(gone)::int
		  from e group by day order by day desc limit 90`, chat, instance, campaign, asOf, w.From, w.To, w.Run)
	if err != nil {
		return nil, wrap("report chart", err)
	}
	defer rows.Close()
	out := []ChartDay{}
	for rows.Next() {
		var d ChartDay
		if err := rows.Scan(&d.Day, &d.Views, &d.Joined, &d.Left); err != nil {
			return nil, wrap("report chart", err)
		}
		out = append([]ChartDay{d}, out...)
	}
	return out, wrap("report chart", rows.Err())
}

// RunGap is one time the chat could not be seen.
type RunGap struct {
	ValidUntil, DetectedAt time.Time
	ByUser                 string
	ReturnedAt, ClosedAt   *time.Time
	Total, Done            int
}

// RunGaps are the gaps of a chat during a run, newest first, with the
// re-check's progress.
func (s *Store) RunGaps(ctx context.Context, chat int64, instance string, w Caps) ([]RunGap, error) {
	rows, err := s.pool.Query(ctx, `
		select g.valid_until, g.detected_at, g.removed_by_name, g.returned_at, g.rechecked_at,
		       count(r.gap_id), count(r.done_at)
		  from coverage_gaps g left join coverage_rechecks r on r.gap_id = g.id and ($2 = '' or r.instance = $2)
		 where g.chat_id = $1 and ($3::timestamptz is null or g.rechecked_at is null or g.rechecked_at >= $3)
		   and ($4::timestamptz is null or g.valid_until < $4)
		 group by g.id order by g.id desc limit 50`, chat, instance, w.From, w.To)
	if err != nil {
		return nil, wrap("report gaps", err)
	}
	defer rows.Close()
	var out []RunGap
	for rows.Next() {
		var g RunGap
		if err := rows.Scan(&g.ValidUntil, &g.DetectedAt, &g.ByUser, &g.ReturnedAt, &g.ClosedAt, &g.Total, &g.Done); err != nil {
			return nil, wrap("report gaps", err)
		}
		out = append(out, g)
	}
	return out, wrap("report gaps", rows.Err())
}

// RunStay is one stay, with the time counted for it.
type RunStay struct {
	UserID     int64
	Instance   string
	Link       string
	JoinedAt   time.Time
	LeftAt     *time.Time
	LeftExact  bool
	Seconds    int64
	VoidReason string
}

// RunStays pages the stays of a run's people, newest first; user 0 is
// everyone. A closed run shows them as they stood when it closed.
func (s *Store) RunStays(ctx context.Context, now time.Time, chat int64, instance string, user int64, w Caps, offset, limit int) ([]RunStay, int, error) {
	if w.To != nil {
		now = *w.To
	}
	const where = ` where x.chat_id = $1 and ($2 = '' or x.instance = $2) and ($3::bigint = 0 or x.user_id = $3)
		and ($4::timestamptz is null or x.joined_at >= $4) and ($5::timestamptz is null or x.joined_at < $5)
		and ($4::timestamptz is null and $5::timestamptz is null or exists (select 1 from memberships m
		      where m.instance = x.instance and m.chat_id = x.chat_id and m.user_id = x.user_id
		        and ($4::timestamptz is null or m.joined_at >= $4) and ($5::timestamptz is null or m.joined_at < $5)))`
	var total int
	if err := s.pool.QueryRow(ctx, `select count(*) from membership_stays x`+where, chat, instance, user, w.From, w.To).Scan(&total); err != nil {
		return nil, 0, wrap("report people", err)
	}
	rows, err := s.pool.Query(ctx, `select x.user_id, x.instance, x.link, x.joined_at,
		case when $5::timestamptz is null or x.left_at < $5 then x.left_at end, x.left_exact, floor(x.seconds)::bigint, x.void_reason
		from counted_stays($6) x`+where+` order by x.joined_at desc, x.id desc offset $7 limit $8`,
		chat, instance, user, w.From, w.To, now, offset, limit)
	if err != nil {
		return nil, 0, wrap("report people", err)
	}
	defer rows.Close()
	out := []RunStay{}
	for rows.Next() {
		var r RunStay
		if err := rows.Scan(&r.UserID, &r.Instance, &r.Link, &r.JoinedAt, &r.LeftAt, &r.LeftExact, &r.Seconds, &r.VoidReason); err != nil {
			return nil, 0, wrap("report people", err)
		}
		out = append(out, r)
	}
	return out, total, wrap("report people", rows.Err())
}

// Caps are a run's limits, its time window and how it ended.
type Caps struct {
	MaxMembers, MaxViewers  int
	StartAt, EndAt, EndedAt *time.Time
	EndReason               string

	Run, Current int
	From, To     *time.Time // nil is open
}

// CampaignCaps reads those of one run; 0 is the current one.
func (s *Store) CampaignCaps(ctx context.Context, campaign int64, run int) (Caps, error) {
	var c Caps
	err := s.pool.QueryRow(ctx, `
		select x.*, c.run_no from campaigns c join lateral (
			select c.max_members, c.max_viewers, c.start_at, c.end_at, c.ended_at, c.ended_reason, c.run_no, c.run_from, null::timestamptz
			 where $2::int in (0, c.run_no)
			union all
			select max_members, max_viewers, start_at, end_at, ended_at, ended_reason, no, started_at, closed_at
			  from campaign_periods where campaign_id = c.id and no = $2 and $2 <> c.run_no) x on true
		 where c.id = $1`, campaign, run).
		Scan(&c.MaxMembers, &c.MaxViewers, &c.StartAt, &c.EndAt, &c.EndedAt, &c.EndReason, &c.Run, &c.From, &c.To, &c.Current)
	return c, wrap("limits", err)
}

// SetCaps saves them on a campaign that has not ended; one that has is
// ErrConflict. A member or view cap already reached ends it here, with the
// save: afterwards the triggers that write joins and views do it.
func (s *Store) SetCaps(ctx context.Context, campaign int64, c Caps, now time.Time) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return wrap("save limits", err)
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, `update campaigns set max_members = $2, max_viewers = $3, start_at = $4, end_at = $5
		where id = $1 and ended_at is null`, campaign, c.MaxMembers, c.MaxViewers, c.StartAt, c.EndAt)
	if err != nil {
		return wrap("save limits", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrConflict
	}
	for _, q := range []string{
		`update campaigns c set ended_at = $1, ended_reason = 'members' where c.id = $2 and c.ended_at is null and c.max_members > 0
		  and run_members(c.chat_id, c.run_from, null) >= c.max_members`,
		`update campaigns c set ended_at = $1, ended_reason = 'viewers' where c.id = $2 and c.ended_at is null and c.max_viewers > 0
		  and case when c.kind = 'view' then run_views(c.id, c.run_from)
		           else run_join_viewers(c.id, c.chat_id, c.run_no) end >= c.max_viewers`,
	} {
		if _, err := tx.Exec(ctx, q, now, campaign); err != nil {
			return wrap("save limits", err)
		}
	}
	return wrap("save limits", tx.Commit(ctx))
}

// StartRun closes an ended campaign's run and opens the next at now, with the
// limits given. One that has not ended, or is deleted or rejected, is
// ErrConflict.
func (s *Store) StartRun(ctx context.Context, campaign int64, c Caps, now time.Time) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return wrap("start run", err)
	}
	defer tx.Rollback(ctx)
	var ended bool
	if err := tx.QueryRow(ctx, `select ended_at is not null and state not in ('deleted', 'rejected') from campaigns where id = $1 for update`,
		campaign).Scan(&ended); err != nil {
		return wrap("start run", err)
	}
	if !ended {
		return ErrConflict
	}
	if _, err := tx.Exec(ctx, `
		insert into campaign_periods (campaign_id, no, started_at, ended_at, ended_reason, max_members, max_viewers, start_at, end_at, closed_at)
		select id, run_no, run_from, ended_at, ended_reason, max_members, max_viewers, start_at, end_at, $2 from campaigns where id = $1`,
		campaign, now); err != nil {
		return wrap("start run", err)
	}
	if _, err := tx.Exec(ctx, `
		update campaigns set run_no = run_no + 1, run_from = $2, ended_at = null, ended_reason = '', ended_told = false, ended_claim_at = null,
		       max_members = $3, max_viewers = $4, start_at = $5, end_at = $6
		 where id = $1`, campaign, now, c.MaxMembers, c.MaxViewers, c.StartAt, c.EndAt); err != nil {
		return wrap("start run", err)
	}
	return wrap("start run", tx.Commit(ctx))
}

// Ended is a campaign whose advertiser is still to be told it ended.
type Ended struct {
	Campaign int64
	ClaimAt  time.Time
}

// endedClaimStale is how long a send may stay unfinished before it is retried.
const endedClaimStale = 15 * time.Minute

// EndDue ends the campaigns whose end time has come (the other caps end a
// campaign as its joins and views are written). It returns the ended campaigns
// nobody was told of yet, claimed for this caller: ToldEnded records the send,
// and an unrecorded one is offered again.
func (s *Store) EndDue(ctx context.Context, now time.Time) ([]Ended, error) {
	if _, err := s.pool.Exec(ctx, `update campaigns set ended_at = end_at, ended_reason = 'time' where ended_at is null and end_at <= $1`, now); err != nil {
		return nil, wrap("end campaigns", err)
	}
	rows, err := s.pool.Query(ctx, `update campaigns set ended_claim_at = $1::timestamptz
		where ended_at is not null and not ended_told and (ended_claim_at is null or ended_claim_at <= $2)
		returning id, ended_claim_at`, now, now.Add(-endedClaimStale))
	if err != nil {
		return nil, wrap("end campaigns", err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowToStructByPos[Ended])
	return ids, wrap("end campaigns", err)
}

// ToldEnded records that the notice claimed at e.ClaimAt was sent. A campaign
// started again in between keeps its own notice.
func (s *Store) ToldEnded(ctx context.Context, e Ended) error {
	_, err := s.pool.Exec(ctx, `update campaigns set ended_told = true where id = $1 and ended_claim_at = $2`, e.Campaign, e.ClaimAt)
	return wrap("told ended", err)
}

// HiddenSections are the report parts hidden from all but operators.
func (s *Store) HiddenSections(ctx context.Context) ([]string, error) {
	out := []string{}
	err := s.pool.QueryRow(ctx, `select report_hidden from settings where id = 1`).Scan(&out)
	if err == pgx.ErrNoRows {
		return []string{}, nil
	}
	return out, wrap("report sections", err)
}

// SetHiddenSections saves them.
func (s *Store) SetHiddenSections(ctx context.Context, hidden []string) error {
	_, err := s.pool.Exec(ctx, `update settings set report_hidden = $1 where id = 1`, append([]string{}, hidden...))
	return wrap("save report sections", err)
}

// RunPost is a campaign's banner in one publisher chat.
type RunPost struct {
	State, Reason, ChatTitle, Username string
	Snapshot                           []byte
	MessageID                          int
	CreatedAt, ExpiresAt               time.Time
	PostedAt, RemovedAt, LostAt        *time.Time
}

// RunPost reads it; ErrNotFound when the campaign has no post in that chat.
func (s *Store) RunPost(ctx context.Context, campaign, chat int64) (RunPost, error) {
	var p RunPost
	err := s.pool.QueryRow(ctx, `
		select o.state, o.reason, p.title, p.username, coalesce(o.snapshot, c.creative), o.message_id,
		       o.created_at, o.expires_at, o.posted_at, o.removed_at, o.lost_at
		  from publisher_posts o join publisher_chats p on p.chat_id = o.chat_id join campaigns c on c.id = o.campaign_id
		 where o.campaign_id = $1 and o.chat_id = $2`, campaign, chat).
		Scan(&p.State, &p.Reason, &p.ChatTitle, &p.Username, &p.Snapshot, &p.MessageID, &p.CreatedAt, &p.ExpiresAt, &p.PostedAt, &p.RemovedAt, &p.LostAt)
	return p, wrap("report post", err)
}

// InstanceOwner and ChatOwner say whose bot or chat it is, "" when unknown.
func (s *Store) InstanceOwner(ctx context.Context, instance string) (string, error) {
	var o string
	err := s.pool.QueryRow(ctx, `select coalesce((select owner from instances where instance = $1),
		(select 'user:' || owner::text from publisher_chats
		  where $1 = case when kind = 'channel' then 'chan:' else 'grp:' end || chat_id::text), '')`, instance).Scan(&o)
	return o, wrap("instance owner", err)
}
