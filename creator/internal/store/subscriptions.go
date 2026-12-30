package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mrjvadi/creator/internal/subscription"
)

// nullTime maps Go's zero time onto SQL NULL.
//
// A zero time.Time is not "the beginning of time", it is "no time". Writing it
// as 0001-01-01 would make a never-cancelled subscription look cancelled a very
// long time ago, and every comparison against it would quietly succeed.
func nullTime(t time.Time) any {
	if t.IsZero() {
		return nil
	}
	return t
}

func timeOrZero(t *time.Time) time.Time {
	if t == nil {
		return time.Time{}
	}
	return *t
}

const subscriptionColumns = `id, user_id, plan_id, version_id,
	started_at, expires_at, grace_until, renewals, cancelled_at`

func scanSubscription(row pgx.Row) (subscription.Subscription, error) {
	var (
		s         subscription.Subscription
		cancelled *time.Time
	)
	if err := row.Scan(&s.ID, &s.User, &s.Plan, &s.Version,
		&s.StartedAt, &s.ExpiresAt, &s.GraceUntil, &s.Renewals, &cancelled); err != nil {
		return subscription.Subscription{}, err
	}
	s.CancelledAt = timeOrZero(cancelled)
	return s, nil
}

func insertSubscription(ctx context.Context, tx pgx.Tx, s subscription.Subscription) error {
	_, err := tx.Exec(ctx, `
		insert into subscriptions (id, user_id, plan_id, version_id,
		                           started_at, expires_at, grace_until, renewals, cancelled_at)
		values ($1, $2, $3, $4, $5, $6, $7, $8, $9)`,
		string(s.ID), string(s.User), string(s.Plan), string(s.Version),
		s.StartedAt, s.ExpiresAt, s.GraceUntil, s.Renewals, nullTime(s.CancelledAt))
	return wrap("insert subscription", err)
}

// Subscription reads one.
func (s *Store) Subscription(ctx context.Context, id subscription.ID) (subscription.Subscription, error) {
	sub, err := scanSubscription(s.pool.QueryRow(ctx,
		`select `+subscriptionColumns+` from subscriptions where id = $1`, string(id)))
	if err != nil {
		return subscription.Subscription{}, wrap("read subscription", err)
	}
	return sub, nil
}

// SaveSubscription writes a subscription that already exists — a renewal, or a
// cancellation.
//
// Creating one is not done here. A subscription is only ever born from a
// completed purchase, and that happens inside Complete's transaction so the
// payment and the thing it bought cannot come apart. Leaving a public "create a
// subscription" method here would be an invitation to do it the other way.
//
// The columns this does not touch are the ones a renewal must not move: the
// buyer, the plan and the version they were sold. A renewal extends a term; it
// does not quietly upgrade someone to a build they did not buy.
func (s *Store) SaveSubscription(ctx context.Context, sub subscription.Subscription) error {
	tag, err := s.pool.Exec(ctx, `
		update subscriptions
		   set expires_at = $2, grace_until = $3, renewals = $4, cancelled_at = $5
		 where id = $1`,
		string(sub.ID), sub.ExpiresAt, sub.GraceUntil, sub.Renewals, nullTime(sub.CancelledAt))
	if err != nil {
		return wrap("save subscription", err)
	}
	if tag.RowsAffected() == 0 {
		return wrap("save subscription", pgx.ErrNoRows)
	}
	return nil
}

// CancelRenewal marks the subscription "do not renew" at now. It changes only
// a subscription that is not yet cancelled, so two cancels leave the first
// time, and it returns whether this call was the one that changed it. The term
// and grace are untouched: cancelling is not stopping.
func (s *Store) CancelRenewal(ctx context.Context, id subscription.ID, now time.Time) (bool, error) {
	tag, err := s.pool.Exec(ctx,
		`update subscriptions set cancelled_at = $2 where id = $1 and cancelled_at is null`, string(id), now)
	if err != nil {
		return false, wrap("cancel renewal", err)
	}
	return tag.RowsAffected() == 1, nil
}

// ResumeRenewal clears the cancellation, but only while the paid term is still
// running (expires_at > now): the guard is in the statement, so a resume cannot
// race the clock past expiry. It returns whether a row changed.
func (s *Store) ResumeRenewal(ctx context.Context, id subscription.ID, now time.Time) (bool, error) {
	tag, err := s.pool.Exec(ctx,
		`update subscriptions set cancelled_at = null
		  where id = $1 and cancelled_at is not null and expires_at > $2`, string(id), now)
	if err != nil {
		return false, wrap("resume renewal", err)
	}
	return tag.RowsAffected() == 1, nil
}

// SubscriptionsFor lists a user's subscriptions, newest first.
func (s *Store) SubscriptionsFor(ctx context.Context, user subscription.UserID) ([]subscription.Subscription, error) {
	rows, err := s.pool.Query(ctx,
		`select `+subscriptionColumns+` from subscriptions
		  where user_id = $1 order by started_at desc`, string(user))
	if err != nil {
		return nil, wrap("list subscriptions", err)
	}
	return collectSubscriptions(rows)
}

// DueForRenewal lists subscriptions whose term ends within the window and which
// have not been cancelled.
//
// The window matters: renewing exactly at expiry means every renewal races the
// moment the thing stops working. Looking ahead gives the charge somewhere to
// fail and be retried while the customer is still inside their paid term.
func (s *Store) DueForRenewal(ctx context.Context, now time.Time, within time.Duration, limit int) ([]subscription.Subscription, error) {
	if limit <= 0 {
		limit = 100
	}
	rows, err := s.pool.Query(ctx, `
		select `+subscriptionColumns+` from subscriptions
		 where cancelled_at is null
		   and expires_at <= $1
		 order by expires_at
		 limit $2`, now.Add(within), limit)
	if err != nil {
		return nil, wrap("list renewals due", err)
	}
	return collectSubscriptions(rows)
}

// Lapsed lists subscriptions whose grace period has run out.
//
// These are the ones whose instances should be stopped. A subscription in grace
// still runs: grace exists so a failed renewal does not take someone's service
// away before anyone has had a chance to notice.
//
// Cancellation does not make a subscription lapsed. Cancelling means "do not
// renew", not "stop now" — someone who cancels mid-term keeps what they paid
// for, and their instance runs until the grace period ends like anyone else's.
// An earlier version of this query treated any cancelled subscription as
// lapsed, which would have had a reconciler tear down a paid-for instance the
// moment the customer pressed cancel. The domain (subscription.StateAt) had it
// right; the query did not, and nothing tested the two against each other.
func (s *Store) Lapsed(ctx context.Context, now time.Time, limit int) ([]subscription.Subscription, error) {
	if limit <= 0 {
		limit = 100
	}
	rows, err := s.pool.Query(ctx, `
		select `+subscriptionColumns+` from subscriptions
		 where grace_until < $1
		 order by grace_until
		 limit $2`, now, limit)
	if err != nil {
		return nil, wrap("list lapsed subscriptions", err)
	}
	return collectSubscriptions(rows)
}

func collectSubscriptions(rows pgx.Rows) ([]subscription.Subscription, error) {
	defer rows.Close()
	var out []subscription.Subscription
	for rows.Next() {
		s, err := scanSubscription(rows)
		if err != nil {
			return nil, wrap("scan subscription", err)
		}
		out = append(out, s)
	}
	return out, wrap("scan subscription", rows.Err())
}
