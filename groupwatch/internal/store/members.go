package store

import (
	"context"
	"time"
)

// Member is one account the watcher saw in a chat. Only what Telegram showed
// about the account, never what it wrote.
type Member struct {
	ChatID   int64
	UserID   int64
	IsBot    bool
	Deleted  bool
	NewID    bool
	JoinedAt *time.Time // nil when the account was only seen speaking
}

// RecordMember notes an account. The first join time is kept; seeing the
// account again clears a previous leave only when it joined again.
func (s *Store) RecordMember(ctx context.Context, m Member) error {
	_, err := s.pool.Exec(ctx, `
insert into members_seen (chat_id, user_id, is_bot, deleted, new_id, joined_at)
values ($1,$2,$3,$4,$5,$6)
on conflict (chat_id, user_id) do update set
  is_bot = excluded.is_bot, deleted = excluded.deleted,
  joined_at = case when members_seen.left_at is not null and excluded.joined_at is not null then excluded.joined_at
                   else coalesce(members_seen.joined_at, excluded.joined_at) end,
  left_at = case when members_seen.left_at is not null and excluded.joined_at is not null then null else members_seen.left_at end`,
		m.ChatID, m.UserID, m.IsBot, m.Deleted, m.NewID, m.JoinedAt)
	return wrap("record member", err)
}

// MarkLeft notes that an account left.
func (s *Store) MarkLeft(ctx context.Context, chatID, userID int64, at time.Time) error {
	_, err := s.pool.Exec(ctx, `update members_seen set left_at=$3 where chat_id=$1 and user_id=$2`, chatID, userID, at)
	return wrap("mark left", err)
}

// Facts are the membership numbers of a report window.
type Facts struct {
	Senders7d  int
	Bots       int
	Deleted    int
	Joiners    int
	NewIDs     int
	JoinWaves  int
	NeverSpoke int
	CrossGroup int
}

// WaveBucket is the window in which waveSizeSQL joins make a join wave.
const WaveBucket = "5 minutes"

// Facts computes the membership facts for the window from..to (days,
// inclusive), where joins are those between fromTime and toTime.
func (s *Store) Facts(ctx context.Context, chatID int64, from, to string, fromTime, toTime time.Time) (Facts, error) {
	var f Facts
	err := s.pool.QueryRow(ctx, `
select
 (select count(distinct user_id) from day_senders where chat_id=$1 and day between $2 and $3),
 (select count(*) from members_seen where chat_id=$1 and is_bot and left_at is null),
 (select count(*) from members_seen where chat_id=$1 and deleted and left_at is null),
 (select count(*) from members_seen where chat_id=$1 and joined_at >= $4 and joined_at < $5),
 (select count(*) from members_seen where chat_id=$1 and joined_at >= $4 and joined_at < $5 and new_id),
 (select count(*) from (select 1 from members_seen where chat_id=$1 and joined_at >= $4 and joined_at < $5
     group by date_bin('`+WaveBucket+`', joined_at, timestamptz '2000-01-01') having count(*) >= `+waveSizeSQL+`) w),
 (select count(*) from members_seen m where m.chat_id=$1 and m.joined_at >= $4 and m.joined_at < $5 and not m.is_bot
     and not exists (select 1 from day_senders d where d.chat_id=m.chat_id and d.user_id=m.user_id and d.day >= $2::date)),
 (select count(*) from (select user_id from day_senders where day between $2 and $3
     and user_id in (select user_id from day_senders where chat_id=$1 and day between $2 and $3)
     group by user_id having count(distinct chat_id) >= `+crossMinSQL+`) x)`,
		chatID, from, to, fromTime, toTime).
		Scan(&f.Senders7d, &f.Bots, &f.Deleted, &f.Joiners, &f.NewIDs, &f.JoinWaves, &f.NeverSpoke, &f.CrossGroup)
	return f, wrap("facts", err)
}

const (
	waveSizeSQL = "10" // joins inside WaveBucket that make a wave
	crossMinSQL = "3"  // groups of ours a user must speak in to count as shared
)
