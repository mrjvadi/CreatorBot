package store

import (
	"context"
	"time"
)

// Chat is a group the bot is admin in.
type Chat struct {
	ID        int64
	Title     string
	Username  string
	Owner     int64
	Members   int
	CanPost   bool
	CanDelete bool
	Active    bool
	AddedAt   time.Time
}

const chatCols = `chat_id, title, username, owner, members, can_post, can_delete, active, added_at`

// UpsertChat records the bot's standing in a chat. The owner is whoever added
// the bot: a later rights change by another admin does not take it over, but
// a re-add after removal does.
func (s *Store) UpsertChat(ctx context.Context, c Chat) error {
	_, err := s.pool.Exec(ctx, `
insert into chats (chat_id, title, username, owner, members, can_post, can_delete, active)
values ($1,$2,$3,$4,$5,$6,$7,true)
on conflict (chat_id) do update set
  title = excluded.title, username = excluded.username,
  owner = case when chats.active and chats.owner <> 0 then chats.owner else excluded.owner end,
  members = case when excluded.members > 0 then excluded.members else chats.members end,
  can_post = excluded.can_post, can_delete = excluded.can_delete,
  added_at = case when chats.active then chats.added_at else now() end,
  active = true, updated_at = now()`,
		c.ID, c.Title, c.Username, c.Owner, c.Members, c.CanPost, c.CanDelete)
	return wrap("upsert chat", err)
}

// Chat returns one chat, active or not.
func (s *Store) Chat(ctx context.Context, id int64) (Chat, error) {
	var c Chat
	err := s.pool.QueryRow(ctx, `select `+chatCols+` from chats where chat_id=$1`, id).
		Scan(&c.ID, &c.Title, &c.Username, &c.Owner, &c.Members, &c.CanPost, &c.CanDelete, &c.Active, &c.AddedAt)
	return c, wrap("chat", err)
}

// ActiveChats lists the chats the bot is currently admin in.
func (s *Store) ActiveChats(ctx context.Context) ([]Chat, error) {
	rows, err := s.pool.Query(ctx, `select `+chatCols+` from chats where active order by chat_id`)
	if err != nil {
		return nil, wrap("active chats", err)
	}
	defer rows.Close()
	var out []Chat
	for rows.Next() {
		var c Chat
		if err := rows.Scan(&c.ID, &c.Title, &c.Username, &c.Owner, &c.Members, &c.CanPost, &c.CanDelete, &c.Active, &c.AddedAt); err != nil {
			return nil, wrap("active chats", err)
		}
		out = append(out, c)
	}
	return out, wrap("active chats", rows.Err())
}

// Deactivate marks the bot removed from a chat; history stays.
func (s *Store) Deactivate(ctx context.Context, id int64) error {
	_, err := s.pool.Exec(ctx, `update chats set active=false, can_post=false, can_delete=false, updated_at=now() where chat_id=$1`, id)
	return wrap("deactivate", err)
}

// SetMembers stores a member-count sample.
func (s *Store) SetMembers(ctx context.Context, id int64, n int) error {
	_, err := s.pool.Exec(ctx, `update chats set members=$2, updated_at=now() where chat_id=$1`, id, n)
	return wrap("set members", err)
}
