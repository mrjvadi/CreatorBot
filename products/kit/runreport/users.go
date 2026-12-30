package runreport

import (
	"context"
	"time"

	"github.com/mrjvadi/products/kit/pgstore"
)

func wrapReport(err error) error { return pgstore.Wrap("report", err) }

// Stay is one stay of one person; a return is another. The times are absent
// when the owner hides them.
type Stay struct {
	UserID     int64      `json:"user_id"`
	JoinedAt   *time.Time `json:"joined_at,omitempty"`
	LeftAt     *time.Time `json:"left_at,omitempty"`
	LeftApprox bool       `json:"left_approx,omitempty"`
	LeftInGap  bool       `json:"left_in_gap,omitempty"`
	Seconds    *int64     `json:"seconds,omitempty"`
	// Approx says Seconds is not exact: a leave or a join whose time is unknown.
	Approx bool   `json:"approx,omitempty"`
	Source string `json:"source"`
	In     bool   `json:"in"`
}

// Stays is a page of the people of a run, newest join first; user narrows to
// one id (0: all).
func (s *Store) Stays(ctx context.Context, run string, v Visible, user int64, limit, offset int) ([]Stay, int, error) {
	gaps, err := s.Gaps(ctx, run)
	if err != nil {
		return nil, 0, err
	}
	const where = "run_id = $1 and ($2::bigint = 0 or user_id = $2)"
	var total int
	if err := s.pool.QueryRow(ctx, "select count(*) from report_members where "+where, run, user).Scan(&total); err != nil {
		return nil, 0, wrapReport(err)
	}
	rows, err := s.pool.Query(ctx, `select user_id, joined_at, left_at, left_approx, left_in_gap, source from report_members
		where `+where+` order by joined_at desc, id desc limit $3 offset $4`, run, user, limit, offset)
	if err != nil {
		return nil, 0, wrapReport(err)
	}
	defer rows.Close()
	var out []Stay
	for rows.Next() {
		var x Stay
		var joined time.Time
		if err := rows.Scan(&x.UserID, &joined, &x.LeftAt, &x.LeftApprox, &x.LeftInGap, &x.Source); err != nil {
			return nil, 0, wrapReport(err)
		}
		x.In = x.LeftAt == nil
		if v.Has(ShowUserTimes) {
			secs := int64(stayed(joined, x.LeftAt, s.now(), gaps) / time.Second)
			x.JoinedAt, x.Seconds = &joined, &secs
			x.Approx = x.LeftApprox || x.LeftInGap || x.Source == SourceRecheck
		} else {
			x.LeftAt = nil
		}
		out = append(out, x)
	}
	return out, total, wrapReport(rows.Err())
}

// stayed is how long a stay counts: up to the leave or now, less the outages,
// and never past the valid_until of one that is not over.
func stayed(joined time.Time, left *time.Time, now time.Time, gaps []Gap) time.Duration {
	end := now
	if left != nil {
		end = *left
	}
	var lost time.Duration
	for _, g := range gaps {
		back := end
		if g.ClosedAt != nil && g.ReturnedAt != nil {
			back = *g.ReturnedAt
		}
		from, to := g.ValidUntil, back
		if joined.After(from) {
			from = joined
		}
		if end.Before(to) {
			to = end
		}
		if to.After(from) {
			lost += to.Sub(from)
		}
	}
	return max(end.Sub(joined)-lost, 0)
}
