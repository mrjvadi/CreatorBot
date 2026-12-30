package store

import (
	"context"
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

func (s *Store) AdminUsers(ctx context.Context, query string, limit, offset int) (creatorv1.AdminUserList, error) {
	out := creatorv1.AdminUserList{Items: []creatorv1.AdminUserSummary{}}
	// Count and page share a snapshot, including when the page is empty.
	rows, err := s.pool.Query(ctx, `
		with users as (
			select user_id, min(at) as first_at, max(at) as last_at
			from (`+userActivity+`) activity where `+telegramUser+` and user_id ilike $1
			group by user_id
		), page as (
			select * from users order by last_at desc, user_id limit $2 offset $3
		)
		select coalesce(user_id, ''), first_at, last_at, total
		from (select count(*) as total from users) counts left join page on true
		order by last_at desc, user_id`, likePattern(query), limit, offset)
	if err != nil {
		return out, wrap("list users", err)
	}
	defer rows.Close()
	for rows.Next() {
		var u creatorv1.AdminUserSummary
		var first, last *time.Time
		if err := rows.Scan(&u.User, &first, &last, &out.Total); err != nil {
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
		select min(at), max(at) from (`+userActivity+`) activity
		where user_id = $1 having count(*) > 0`, user).Scan(&u.FirstActivity, &u.LastActivity)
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

func (s *Store) RecordBotStart(ctx context.Context, user string, now time.Time) error {
	_, err := s.pool.Exec(ctx, `
		insert into creatorbot_users (user_id, first_seen_at, last_seen_at)
		values ($1, $2, $2)
		on conflict (user_id) do update
			set first_seen_at = least(creatorbot_users.first_seen_at, excluded.first_seen_at),
			    last_seen_at = greatest(creatorbot_users.last_seen_at, excluded.last_seen_at)`, user, now)
	return wrap("record creator bot start", err)
}
