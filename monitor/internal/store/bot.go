package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// Action is one thing an allowed person did.
type Action struct {
	At             time.Time
	UserID, ChatID int64
	UserName       string
	Action, Target string
	Result         string
}

// Record keeps an action. The history is never pruned.
func (s *Store) Record(ctx context.Context, a Action) error {
	return s.exec(ctx, "record action", `insert into actions (at,user_id,user_name,chat_id,action,target,result)
		values ($1,$2,$3,$4,$5,$6,$7)`, a.At, a.UserID, a.UserName, a.ChatID, a.Action, a.Target, a.Result)
}

// Actions returns a page of actions, newest first.
func (s *Store) Actions(ctx context.Context, limit, offset int) ([]Action, error) {
	return query(ctx, s, "actions", pgx.RowToStructByName[Action], `select at, user_id as userid, chat_id as chatid,
		user_name as username, action, target, result from actions order by id desc limit $1 offset $2`, limit, offset)
}

// SeeUser remembers a person's current username.
func (s *Store) SeeUser(ctx context.Context, id int64, username string, now time.Time) error {
	if id <= 0 || username == "" {
		return nil
	}
	return s.exec(ctx, "see user", `insert into seen_users (telegram_id,username,seen_at) values ($1,$2,$3)
		on conflict (telegram_id) do update set username=$2, seen_at=$3`, id, username, now)
}

// UserByName returns who last used a username, among the people seen.
func (s *Store) UserByName(ctx context.Context, username string) (int64, error) {
	var id int64
	err := s.pool.QueryRow(ctx, `select telegram_id from seen_users where lower(username)=$1
		order by seen_at desc limit 1`, strings.ToLower(username)).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrNotFound
	}
	if err != nil {
		return 0, fmt.Errorf("store: user by name: %w", err)
	}
	return id, nil
}
