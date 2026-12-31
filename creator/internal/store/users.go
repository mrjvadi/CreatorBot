package store

import (
	"context"
	"strings"
	"time"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
)

// Combine visits to the creator bot with persisted purchase and wallet activity.
const userActivity = `
	select user_id, created_at as at from purchases
	union all select user_id, started_at from subscriptions
	union all select user_id, created_at from topups
 union all select user_id, first_seen_at from creatorbot_users
 union all select user_id, last_seen_at from creatorbot_users`

const telegramUser = `user_id ~ '^user:[1-9][0-9]{0,15}$' and
	(case when user_id ~ '^user:[1-9][0-9]{0,15}$' then substring(user_id from 6)::bigint end) < 4503599627370496`

// AdminUsers lists the platform's users newest activity first. The query
// matches the numeric id, the first or last name, the whole name, or the
// username, with or without its @.
func (s *Store) AdminUsers(ctx context.Context, query string, limit, offset int) (creatorv1.AdminUserList, error) {
	out := creatorv1.AdminUserList{Items: []creatorv1.AdminUserSummary{}}
	// Count and page share a snapshot, including when the page is empty.
	rows, err := s.pool.Query(ctx, `
		with activity_users as (
			select user_id, min(at) as first_at, max(at) as last_at
			from (`+userActivity+`) activity where `+telegramUser+`
			group by user_id
		), users as (
			select a.user_id, a.first_at, a.last_at,
			       coalesce(p.first_name, '') as first_name,
			       coalesce(p.last_name, '') as last_name,
			       coalesce(p.username, '') as username
			from activity_users a
			left join creatorbot_users p on p.user_id = a.user_id
			where a.user_id ilike $1
			       or p.first_name ilike $4 or p.last_name ilike $4 or p.username ilike $4
			       or trim(coalesce(p.first_name, '') || ' ' || coalesce(p.last_name, '')) ilike $4
		), page as (
			select * from users order by last_at desc, user_id limit $2 offset $3
		)
		select coalesce(user_id, ''), coalesce(first_name, ''), coalesce(last_name, ''),
		       coalesce(username, ''), first_at, last_at, total
		from (select count(*) as total from users) counts left join page on true
		order by last_at desc, user_id`,
		likePattern(query), limit, offset, likePattern(strings.TrimPrefix(strings.TrimSpace(query), "@")))
	if err != nil {
		return out, wrap("list users", err)
	}
	defer rows.Close()
	for rows.Next() {
		var u creatorv1.AdminUserSummary
		var first, last *time.Time
		if err := rows.Scan(&u.User, &u.FirstName, &u.LastName, &u.Username, &first, &last, &out.Total); err != nil {
			return out, wrap("scan users", err)
		}
		if u.User != "" {
			u.FirstActivity, u.LastActivity = *first, *last
			out.Items = append(out.Items, u)
		}
	}
	return out, wrap("list users", rows.Err())
}

func (s *Store) AdminUser(ctx context.Context, user string) (creatorv1.AdminUserSummary, error) {
	u := creatorv1.AdminUserSummary{User: user}
	err := s.pool.QueryRow(ctx, `
		select min(at), max(at),
		       coalesce((select first_name from creatorbot_users where user_id = $1), ''),
		       coalesce((select last_name from creatorbot_users where user_id = $1), ''),
		       coalesce((select username from creatorbot_users where user_id = $1), '')
		from (`+userActivity+`) activity
		where user_id = $1 having count(*) > 0`, user).
		Scan(&u.FirstActivity, &u.LastActivity, &u.FirstName, &u.LastName, &u.Username)
	return u, wrap("read user", err)
}

type OperatorCredit struct {
	Key, Operator, User, Reason, Source string
	Minor                               int64
	CreditedAt                          *time.Time
}

func (s *Store) RecordOperatorCredit(ctx context.Context, c OperatorCredit) (OperatorCredit, error) {
	_, err := s.pool.Exec(ctx, `
		insert into operator_user_credits (key, operator_id, user_id, minor, reason, source)
		values ($1, $2, $3, $4, $5, $6) on conflict (key) do nothing`,
		c.Key, c.Operator, c.User, c.Minor, c.Reason, c.Source)
	if err != nil {
		return OperatorCredit{}, wrap("record operator credit", err)
	}
	var saved OperatorCredit
	saved.Key = c.Key
	err = s.pool.QueryRow(ctx, `
		select operator_id, user_id, minor, reason, source, credited_at
		from operator_user_credits where key = $1`, c.Key).
		Scan(&saved.Operator, &saved.User, &saved.Minor, &saved.Reason, &saved.Source, &saved.CreditedAt)
	return saved, wrap("read operator credit", err)
}

func (s *Store) FinishOperatorCredit(ctx context.Context, key string) (time.Time, error) {
	var at time.Time
	err := s.pool.QueryRow(ctx, `
		update operator_user_credits set credited_at = coalesce(credited_at, now())
		where key = $1 returning credited_at`, key).Scan(&at)
	return at, wrap("finish operator credit", err)
}

func (s *Store) GrantOperatorPanel(ctx context.Context, r creatorv1.AdminUserPanelRequest) error {
	_, err := s.pool.Exec(ctx, `
		insert into operator_panel_grants (operator_id, session_digest, user_id, instance_id, reason, expires_at)
		values ($1, $2, $3, $4, $5, now() + interval '10 minutes')`,
		r.Operator, r.Session, r.User, r.Instance, r.Reason)
	return wrap("audit operator panel grant", err)
}

func (s *Store) HasOperatorPanelGrant(ctx context.Context, r creatorv1.AdminUserPanelRequest) (bool, error) {
	var ok bool
	err := s.pool.QueryRow(ctx, `
		select exists (select 1 from operator_panel_grants
		where operator_id = $1 and session_digest = $2 and user_id = $3
		  and instance_id = $4 and expires_at > now())`,
		r.Operator, r.Session, r.User, r.Instance).Scan(&ok)
	return ok, wrap("read operator panel grant", err)
}

// RecordBotStart notes a platform bot start and the name and username
// Telegram showed on it. An empty field leaves the stored one alone: a start
// that carries no name must not erase the name an earlier start recorded.
func (s *Store) RecordBotStart(ctx context.Context, user string, profile creatorv1.TelegramProfile, now time.Time) error {
	_, err := s.pool.Exec(ctx, `
		insert into creatorbot_users (user_id, first_seen_at, last_seen_at, first_name, last_name, username)
		values ($1, $2, $2, nullif($3, ''), nullif($4, ''), nullif($5, ''))
		on conflict (user_id) do update
			set first_seen_at = least(creatorbot_users.first_seen_at, excluded.first_seen_at),
			    last_seen_at = greatest(creatorbot_users.last_seen_at, excluded.last_seen_at),
			    first_name = coalesce(excluded.first_name, creatorbot_users.first_name),
			    last_name = coalesce(excluded.last_name, creatorbot_users.last_name),
			    username = coalesce(excluded.username, creatorbot_users.username)`,
		user, now, profile.FirstName, profile.LastName, profile.Username)
	return wrap("record creator bot start", err)
}
