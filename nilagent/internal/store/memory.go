package store

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// Limits of what one person keeps.
const (
	MaxMemories  = 50
	MaxReminders = 50
)

// Memory is something a person asked to be remembered.
type Memory struct {
	ID      int64
	Content string
}

// Remember keeps one more, up to MaxMemories.
func (s *Store) Remember(ctx context.Context, user int64, content string, now time.Time) (int64, error) {
	return s.insertCapped(ctx, "remember", user, MaxMemories,
		`select count(*) from memories where user_id = $1`,
		`insert into memories (user_id, content, created_at) values ($1, $2, $3) returning id`,
		content, now)
}

// insertCapped counts and inserts under a lock of the person, so two calls at
// once cannot pass the cap together. insert's first parameter is the person.
func (s *Store) insertCapped(ctx context.Context, what string, user int64, limit int, count, insert string, args ...any) (int64, error) {
	var id int64
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `select pg_advisory_xact_lock($1::bigint)`, user); err != nil {
			return err
		}
		var n int
		if err := tx.QueryRow(ctx, count, user).Scan(&n); err != nil {
			return err
		}
		if n >= limit {
			return ErrFull
		}
		return tx.QueryRow(ctx, insert, append([]any{user}, args...)...).Scan(&id)
	})
	if err != nil {
		return 0, fmt.Errorf("store: %s: %w", what, err)
	}
	return id, nil
}

// Memories are a person's, oldest first.
func (s *Store) Memories(ctx context.Context, user int64) ([]Memory, error) {
	return query(ctx, s, "memories", pgx.RowToStructByPos[Memory], `select id, content from memories where user_id = $1 order by id`, user)
}

// ForgetMemory removes one of the person's memories; 0 removes all.
func (s *Store) ForgetMemory(ctx context.Context, user, id int64) error {
	tag, err := s.pool.Exec(ctx, `delete from memories where user_id = $1 and ($2::bigint = 0 or id = $2::bigint)`, user, id)
	if err != nil {
		return fmt.Errorf("store: forget: %w", err)
	}
	if id != 0 && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// Reminder is a message to be sent later.
type Reminder struct {
	ID      int64
	User    int64
	Chat    int64
	Content string
	Due     time.Time
	// Tool and Args are a live lookup made at the time; Daily repeats.
	Tool, Args string
	Daily      bool
	// Origin is the message that asked, Ask the one whose buttons wait.
	Origin, Ask int64
	// Asking is "place" or "time" while a button was not pressed.
	Asking string
	// Asker is their first name, Lang the language they asked in.
	Asker, Lang string
	// Planned is the time asked for while a failed lookup is retried.
	Planned *time.Time
}

const reminderColumns = `id, user_id, chat_id, content, due_at, tool, args, daily, origin_msg, ask_msg, asking, asker, lang, planned_at`

// AddReminder keeps one more pending reminder, up to MaxReminders.
func (s *Store) AddReminder(ctx context.Context, r Reminder, now time.Time) (int64, error) {
	return s.insertCapped(ctx, "reminder", r.User, MaxReminders,
		`select count(*) from reminders where user_id = $1 and sent_at is null`,
		`insert into reminders (user_id, chat_id, content, due_at, created_at, tool, args, daily, origin_msg, asking, asker, lang)
		values ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12) returning id`,
		r.Chat, r.Content, r.Due, now, r.Tool, r.Args, r.Daily, r.Origin, r.Asking, r.Asker, r.Lang)
}

// Reminders are a person's pending ones, the next first.
func (s *Store) Reminders(ctx context.Context, user int64) ([]Reminder, error) {
	return query(ctx, s, "reminders", pgx.RowToStructByPos[Reminder],
		`select `+reminderColumns+` from reminders where user_id = $1 and sent_at is null order by due_at, id`, user)
}

// CancelReminder removes one of the person's pending reminders.
func (s *Store) CancelReminder(ctx context.Context, user, id int64) error {
	tag, err := s.pool.Exec(ctx, `delete from reminders where user_id = $1 and id = $2 and sent_at is null`, user, id)
	if err != nil {
		return fmt.Errorf("store: cancel: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// ClaimDue marks up to n due reminders as sent and returns them. Each is
// returned to one caller only, before it is sent: sent at most once.
func (s *Store) ClaimDue(ctx context.Context, now time.Time, n int) ([]Reminder, error) {
	return query(ctx, s, "due", pgx.RowToStructByPos[Reminder], `
		update reminders set sent_at = $1 where id in (
			select id from reminders where sent_at is null and due_at <= $1 order by due_at limit $2 for update skip locked)
		returning `+reminderColumns, now, n)
}

// Unclaim puts back a reminder that Telegram certainly did not send.
func (s *Store) Unclaim(ctx context.Context, id int64) error {
	return s.exec(ctx, "unclaim", `update reminders set sent_at = null where id = $1`, id)
}
