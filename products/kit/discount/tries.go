package discount

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// Wrong codes allowed per customer inside the window.
const (
	MaxTries  = 5
	TryWindow = 10 * time.Minute
)

// ReserveCodeTry counts one try before the code is looked at, under a lock per
// customer, so parallel tries cannot slip past the limit. A try that turns out
// not to be a wrong guess is taken back with ForgiveCodeTry.
func (s *Codes) ReserveCodeTry(ctx context.Context, user int64, now time.Time) (int64, error) {
	tx, err := s.c.DB.Begin(ctx)
	if err != nil {
		return 0, s.c.Wrap("code try", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	id, err := s.reserve(ctx, tx, user, now)
	if errors.Is(err, ErrTooMany) {
		return 0, err
	}
	if err != nil {
		return 0, s.c.Wrap("code try", err)
	}
	return id, s.c.Wrap("code try", tx.Commit(ctx))
}

func (s *Codes) reserve(ctx context.Context, tx pgx.Tx, user int64, now time.Time) (int64, error) {
	if _, err := tx.Exec(ctx, `select pg_advisory_xact_lock(hashtextextended(`+s.c.Instance+` || ':code:' || $1::bigint::text, 0))`, user); err != nil {
		return 0, err
	}
	if _, err := tx.Exec(ctx, `delete from code_tries where user_id = $1 and at <= $2`, user, now.Add(-TryWindow)); err != nil {
		return 0, err
	}
	var n int
	if err := tx.QueryRow(ctx, `select count(*) from code_tries where user_id = $1`, user).Scan(&n); err != nil {
		return 0, err
	}
	if n >= MaxTries {
		return 0, ErrTooMany
	}
	var id int64
	return id, tx.QueryRow(ctx, `insert into code_tries (user_id, at) values ($1, $2) returning id`, user, now).Scan(&id)
}

// ForgiveCodeTry removes a reserved try.
func (s *Codes) ForgiveCodeTry(ctx context.Context, id int64) error {
	_, err := s.c.DB.Exec(ctx, `delete from code_tries where id = $1`, id)
	return s.c.Wrap("forgive code try", err)
}

// Try runs f, which looks at a typed code, inside the guessing limit: after
// too many refusals it answers ErrTooMany without calling f.
func (s *Codes) Try(ctx context.Context, user int64, now time.Time, f func() error) error {
	id, err := s.ReserveCodeTry(ctx, user, now)
	if err != nil {
		return err
	}
	err = f()
	if !IsRefusal(err) {
		// a try that cannot be forgiven only makes the limit stricter
		_ = s.ForgiveCodeTry(ctx, id)
	}
	return err
}
