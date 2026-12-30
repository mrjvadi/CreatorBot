package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

// Reminder reads one waiting reminder.
func (s *Store) Reminder(ctx context.Context, id int64) (Reminder, error) {
	got, err := query(ctx, s, "reminder", pgx.RowToStructByPos[Reminder],
		`select `+reminderColumns+` from reminders where id = $1 and sent_at is null`, id)
	if err != nil {
		return Reminder{}, err
	}
	if len(got) == 0 {
		return Reminder{}, ErrNotFound
	}
	return got[0], nil
}

// SetReminder writes what a button decided.
func (s *Store) SetReminder(ctx context.Context, r Reminder) error {
	return s.exec(ctx, "set reminder", `update reminders set chat_id = $2, due_at = $3, asking = $4, ask_msg = $5, ask_until = null
		where id = $1 and sent_at is null`, r.ID, r.Chat, r.Due, r.Asking, r.Ask)
}

// Asked keeps the message whose buttons a wish waits for, and until when.
func (s *Store) Asked(ctx context.Context, id, message int64, until time.Time) error {
	return s.exec(ctx, "asked", `update reminders set ask_msg = $2, ask_until = $3 where id = $1`, id, message, until)
}

// Unanswered takes the wishes whose buttons were not pressed in time: each is
// returned once, to be kept where it was asked. One without a time is dropped.
func (s *Store) Unanswered(ctx context.Context, now time.Time) ([]Reminder, error) {
	list, err := query(ctx, s, "unanswered", pgx.RowToStructByPos[Reminder], `
		update reminders set ask_until = null where id in (
			select id from reminders where sent_at is null and ask_until <= $1 for update skip locked)
		returning `+reminderColumns, now)
	if err != nil {
		return nil, err
	}
	for _, r := range list {
		if r.Asking == "time" {
			if err := s.exec(ctx, "drop untimed", `delete from reminders where id = $1`, r.ID); err != nil {
				return nil, err
			}
		}
	}
	return list, nil
}

// Retry puts a reminder back for later, keeping the time that was asked for.
func (s *Store) Retry(ctx context.Context, id int64, at time.Time) error {
	return s.exec(ctx, "retry", `update reminders set planned_at = coalesce(planned_at, due_at), due_at = $2, sent_at = null where id = $1`, id, at)
}

// Again puts a daily reminder to its next day.
func (s *Store) Again(ctx context.Context, id int64, at time.Time) error {
	return s.exec(ctx, "again", `update reminders set planned_at = null, due_at = $2, sent_at = null where id = $1`, id, at)
}

// Settle writes what the bot knows about a reminder the model set.
func (s *Store) Settle(ctx context.Context, r Reminder) error {
	return s.exec(ctx, "settle reminder", `update reminders set content = $2, origin_msg = $3, asker = $4, lang = $5 where id = $1`,
		r.ID, r.Content, r.Origin, r.Asker, r.Lang)
}
