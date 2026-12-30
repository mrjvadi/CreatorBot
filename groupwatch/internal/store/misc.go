package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// MarkOwnerStarted records that a person pressed /start, so the bot may write to them.
func (s *Store) MarkOwnerStarted(ctx context.Context, user int64) error {
	_, err := s.pool.Exec(ctx, `insert into owners_started (user_id) values ($1) on conflict do nothing`, user)
	return wrap("owner started", err)
}

// OwnerStarted reports whether the person pressed /start.
func (s *Store) OwnerStarted(ctx context.Context, user int64) (bool, error) {
	var ok bool
	err := s.pool.QueryRow(ctx, `select exists(select 1 from owners_started where user_id=$1)`, user).Scan(&ok)
	return ok, wrap("owner started", err)
}

// Post is a posted ad, keyed by the request's idempotency key.
type Post struct {
	Key       string
	Campaign  int64
	ChatID    int64
	MessageID int64
}

// PostByKey returns the post made for a key, ErrNotFound when none.
func (s *Store) PostByKey(ctx context.Context, key string) (Post, error) {
	var p Post
	err := s.pool.QueryRow(ctx, `select key, campaign, chat_id, message_id from posts where key=$1`, key).
		Scan(&p.Key, &p.Campaign, &p.ChatID, &p.MessageID)
	return p, wrap("post by key", err)
}

// SavePost remembers a post; the first one for a key wins.
func (s *Store) SavePost(ctx context.Context, p Post) error {
	_, err := s.pool.Exec(ctx, `insert into posts (key, campaign, chat_id, message_id) values ($1,$2,$3,$4) on conflict do nothing`,
		p.Key, p.Campaign, p.ChatID, p.MessageID)
	return wrap("save post", err)
}

// ReportDone reports whether a chat's report for a day was published.
func (s *Store) ReportDone(ctx context.Context, chatID int64, day string) (bool, error) {
	var ok bool
	err := s.pool.QueryRow(ctx, `select exists(select 1 from reports where chat_id=$1 and day=$2)`, chatID, day).Scan(&ok)
	return ok, wrap("report done", err)
}

// MarkReported records a published report.
func (s *Store) MarkReported(ctx context.Context, chatID int64, day string, score int) error {
	_, err := s.pool.Exec(ctx, `insert into reports (chat_id, day, score) values ($1,$2,$3) on conflict do nothing`, chatID, day, score)
	return wrap("mark reported", err)
}

// Ask is an approval question sent to a chat's owner.
type Ask struct {
	ID        int64
	AskID     string
	Campaign  int64
	ChatID    int64
	Owner     int64
	State     string
	MessageID int64
	ExpiresAt time.Time
}

// Ask states.
const (
	AskPending  = "pending"
	AskAnswered = "answered"
	AskExpired  = "expired"
)

// CreateAsk stores a pending ask; a repeated AskID returns the stored one.
func (s *Store) CreateAsk(ctx context.Context, a Ask) (Ask, error) {
	err := s.pool.QueryRow(ctx, `
insert into asks (ask_id, campaign, chat_id, owner, expires_at) values ($1,$2,$3,$4,$5)
on conflict (ask_id) do update set ask_id = asks.ask_id
returning id, state, message_id`, a.AskID, a.Campaign, a.ChatID, a.Owner, a.ExpiresAt).Scan(&a.ID, &a.State, &a.MessageID)
	return a, wrap("create ask", err)
}

// SetAskMessage remembers the preview's message id.
func (s *Store) SetAskMessage(ctx context.Context, id, messageID int64) error {
	_, err := s.pool.Exec(ctx, `update asks set message_id=$2 where id=$1`, id, messageID)
	return wrap("set ask message", err)
}

// DeleteAsk removes an ask whose preview could not be delivered.
func (s *Store) DeleteAsk(ctx context.Context, id int64) error {
	_, err := s.pool.Exec(ctx, `delete from asks where id=$1`, id)
	return wrap("delete ask", err)
}

const askCols = `id, ask_id, campaign, chat_id, owner, state, message_id, expires_at`

func scanAsk(row pgx.Row) (Ask, error) {
	var a Ask
	err := row.Scan(&a.ID, &a.AskID, &a.Campaign, &a.ChatID, &a.Owner, &a.State, &a.MessageID, &a.ExpiresAt)
	return a, err
}

// Answer closes a pending ask once, for the owner it was sent to. It returns
// ErrNotFound when the ask is not pending, is somebody else's, or ran out of
// time: a second tap, or a forwarded button, does nothing.
func (s *Store) Answer(ctx context.Context, id, owner int64, at time.Time) (Ask, error) {
	a, err := scanAsk(s.pool.QueryRow(ctx, `update asks set state='answered', answered_at=$3
		where id=$1 and owner=$2 and state='pending' and expires_at > $3 returning `+askCols, id, owner, at))
	return a, wrap("answer ask", err)
}

// ExpireAsks closes every pending ask whose time ran out and returns them.
func (s *Store) ExpireAsks(ctx context.Context, now time.Time) ([]Ask, error) {
	rows, err := s.pool.Query(ctx, `update asks set state='expired', answered_at=$1
		where state='pending' and expires_at <= $1 returning `+askCols, now)
	if err != nil {
		return nil, wrap("expire asks", err)
	}
	defer rows.Close()
	var out []Ask
	for rows.Next() {
		a, err := scanAsk(rows)
		if err != nil {
			return nil, wrap("expire asks", err)
		}
		out = append(out, a)
	}
	return out, wrap("expire asks", rows.Err())
}

// IsNotFound reports ErrNotFound.
func IsNotFound(err error) bool { return errors.Is(err, ErrNotFound) }
