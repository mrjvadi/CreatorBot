package forcejoin

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mrjvadi/products/kit/membership"
	"github.com/mrjvadi/products/kit/pgstore"
)

// Requests keeps the join requests of chats whose lock accepts one. A request
// is not a membership and never counts as a join.
type Requests interface {
	// JoinRequest reports a stored request and whether its sender was seen
	// inside since.
	JoinRequest(ctx context.Context, chat, user int64) (exists, joined bool, err error)
	AddJoinRequest(ctx context.Context, chat, user int64, at time.Time) error
	MarkRequestJoined(ctx context.Context, chat, user int64) error
	DropJoinRequest(ctx context.Context, chat, user int64) error
}

// Passes says whether a stored request lets user pass chat, given what was
// just seen of them, and keeps the request true to it. An error passes nothing.
func Passes(ctx context.Context, r Requests, chat, user int64, v membership.Verdict) (bool, error) {
	if v == membership.In {
		return false, r.MarkRequestJoined(ctx, chat, user)
	}
	exists, joined, err := r.JoinRequest(ctx, chat, user)
	if err != nil {
		return false, err
	}
	if exists && joined && v == membership.Out { // they were in and left
		return false, r.DropJoinRequest(ctx, chat, user)
	}
	// Seen inside before but unreadable now: they may have left.
	return exists && !joined, nil
}

// Track keeps a stored request true to a chat_member update: was and is say
// whether the user was and is inside, banned that they were removed for good.
func Track(ctx context.Context, r Requests, chat, user int64, was, is, banned bool) error {
	switch {
	case banned || was && !is:
		return r.DropJoinRequest(ctx, chat, user)
	case is:
		return r.MarkRequestJoined(ctx, chat, user)
	}
	return nil
}

func (e *Engine) passesByRequest(ctx context.Context, chat, user int64, v membership.Verdict) bool {
	pass, err := Passes(ctx, e.cfg.Requests, chat, user, v)
	e.logRequest(chat, err)
	return pass
}

// OnJoinRequest records a request for a chat whose lock accepts one.
func (e *Engine) OnJoinRequest(ctx context.Context, locks []Lock, chat, user int64, at time.Time) error {
	if e.cfg.Requests == nil {
		return nil
	}
	for _, l := range locks {
		if l.Kind == KindChat && l.ChatID == chat && l.JoinRequest {
			return e.cfg.Requests.AddJoinRequest(ctx, chat, user, at)
		}
	}
	return nil
}

// OnMember keeps the cache and the stored request true to a chat_member
// update: was and is say whether the user was and is inside, banned that they
// were removed for good.
func (e *Engine) OnMember(ctx context.Context, chat, user int64, was, is, banned bool) {
	if !is {
		e.forget(chat, user)
	}
	if e.cfg.Requests != nil {
		e.logRequest(chat, Track(ctx, e.cfg.Requests, chat, user, was, is, banned))
	}
}

func (e *Engine) logRequest(chat int64, err error) {
	if err != nil {
		e.cfg.Log.Warn("forcejoin: update join request", "chat", chat, "err", err)
	}
}

// RequestStore is Requests on a table of (chat_id, telegram_id, requested_at,
// joined) under the tenant's RLS, keyed by (instance_id, chat_id,
// telegram_id).
type RequestStore struct {
	pool  *pgxpool.Pool
	table string
}

// NewRequestStore names the table.
func NewRequestStore(pool *pgxpool.Pool, table string) (*RequestStore, error) {
	if pool == nil || !identifier.MatchString(table) {
		return nil, fmt.Errorf("forcejoin: a pool and a table name are required")
	}
	return &RequestStore{pool: pool, table: table}, nil
}

// AddJoinRequest implements Requests; asking again is the same row.
func (s *RequestStore) AddJoinRequest(ctx context.Context, chat, user int64, at time.Time) error {
	_, err := s.pool.Exec(ctx, "insert into "+s.table+" (chat_id, telegram_id, requested_at) values ($1, $2, $3)"+
		" on conflict (instance_id, chat_id, telegram_id) do update set requested_at = excluded.requested_at, joined = false", chat, user, at)
	return pgstore.Wrap("add join request", err)
}

// JoinRequest implements Requests.
func (s *RequestStore) JoinRequest(ctx context.Context, chat, user int64) (exists, joined bool, err error) {
	err = s.pool.QueryRow(ctx, "select joined from "+s.table+" where chat_id = $1 and telegram_id = $2", chat, user).Scan(&joined)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, false, nil
	}
	return err == nil, joined, pgstore.Wrap("read join request", err)
}

// MarkRequestJoined implements Requests.
func (s *RequestStore) MarkRequestJoined(ctx context.Context, chat, user int64) error {
	_, err := s.pool.Exec(ctx, "update "+s.table+" set joined = true where chat_id = $1 and telegram_id = $2 and not joined", chat, user)
	return pgstore.Wrap("mark join request", err)
}

// DropJoinRequest implements Requests.
func (s *RequestStore) DropJoinRequest(ctx context.Context, chat, user int64) error {
	_, err := s.pool.Exec(ctx, "delete from "+s.table+" where chat_id = $1 and telegram_id = $2", chat, user)
	return pgstore.Wrap("drop join request", err)
}
