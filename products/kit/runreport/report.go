package runreport

import (
	"context"
	"slices"
	"time"
)

// The parts of a report an owner can switch off. A hidden part is not sent.
const (
	ShowTimes     = "times"
	ShowViewers   = "viewers"
	ShowMembers   = "members"
	ShowRemaining = "remaining"
	ShowLeft      = "left"
	ShowUsers     = "users"
	ShowUserTimes = "usertimes"
	ShowChart     = "chart"
)

// Sections is every switchable part, in the order a panel lists them.
func Sections() []string {
	return []string{ShowTimes, ShowViewers, ShowMembers, ShowRemaining, ShowLeft, ShowUsers, ShowUserTimes, ShowChart}
}

// SettingPrefix starts the settings key of a section: "0" hides it.
const SettingPrefix = "report.show."

// Visible reads which sections are shown from the stored settings.
type Visible struct{ rows map[string]string }

// VisibleFrom builds it; nil rows show everything.
func VisibleFrom(rows map[string]string) Visible { return Visible{rows} }

// Has reports whether section is shown.
func (v Visible) Has(section string) bool { return v.rows[SettingPrefix+section] != "0" }

// Metrics is what a run's kind cannot measure. The zero value measures
// everything. An unmeasured figure is reported as not available, never as 0.
// NoUsers: members are counted, but not who they are.
type Metrics struct {
	NoViews, NoMembers, NoLeaves, NoUsers bool
	// NoShows: people are counted, showings are not.
	NoShows bool
	// NeedsUpdate names the sections that are missing only because a connected
	// bot runs an older version; Partial those counted by the updated bots only.
	NeedsUpdate, Partial []string
}

// The states of a run.
const (
	StateRunning = "running"
	StateWaiting = "waiting" // the start time has not come
	StateEnded   = "ended"
)

// Report is one run as a person may see it.
type Report struct {
	ID        string `json:"id"`
	Label     string `json:"label"`
	State     string `json:"state"`
	EndReason string `json:"end_reason,omitempty"`
	Shared    bool   `json:"shared"`
	// Outage is set while the numbers are only good up to a moment in the
	// past; it is never hidden.
	Outage *Gap  `json:"outage,omitempty"`
	Gaps   []Gap `json:"gaps,omitempty"`
	// Lost is set once events could not be written; it is never hidden.
	Lost *Loss `json:"lost,omitempty"`
	// ShareURL opens the shared report in the bot; empty when unknown.
	ShareURL string `json:"share_url,omitempty"`

	Times     *Times     `json:"times,omitempty"`
	Viewers   *int       `json:"viewers,omitempty"`
	Shows     *int64     `json:"shows,omitempty"`
	Joined    *int       `json:"joined,omitempty"`
	StillIn   *int       `json:"still_in,omitempty"`
	Left      *int       `json:"left,omitempty"`
	Remaining *Remaining `json:"remaining,omitempty"`
	Chart     []Day      `json:"chart,omitempty"`
	Users     bool       `json:"users"` // the list of people may be read
	// External says the figures come from the product's own records (Facts).
	External    bool     `json:"external,omitempty"`
	Posts       []Post   `json:"posts,omitempty"`
	Sends       int      `json:"sends,omitempty"`
	Parts       []Part   `json:"parts,omitempty"`
	Unavailable []string `json:"unavailable,omitempty"`
	// NeedsUpdate and Partial are Metrics' two notes.
	NeedsUpdate []string `json:"needs_update,omitempty"`
	Partial     []string `json:"partial,omitempty"`
}

// Loss says that events of the run were not recorded. While Checking, a
// re-check is repairing what it can.
type Loss struct {
	Events   int       `json:"events"`
	At       time.Time `json:"at"`
	Checking bool      `json:"checking"`
}

func (s *Store) loss(ctx context.Context, r Run) (*Loss, error) {
	if r.Lost == 0 || r.LostAt == nil {
		return nil, nil
	}
	l := &Loss{Events: r.Lost, At: *r.LostAt}
	err := s.pool.QueryRow(ctx, "select exists(select 1 from report_gaps where run_id = $1 and by_loss and closed_at is null)", r.ID).Scan(&l.Checking)
	return l, wrapReport(err)
}

// Times are a run's moments.
type Times struct {
	StartedAt   time.Time  `json:"started_at"`
	CountedFrom time.Time  `json:"counted_from"`
	EndedAt     *time.Time `json:"ended_at"`
	StartAt     *time.Time `json:"start_at"`
	EndAt       *time.Time `json:"end_at"`
}

// Remaining is how far each cap still is; a nil field has no cap.
type Remaining struct {
	Members *int `json:"members"`
	Viewers *int `json:"viewers"`
}

// Day is one day of the chart, in Tehran time.
type Day struct {
	Day    string `json:"day"`
	Views  int    `json:"views"`
	Joined int    `json:"joined"`
	Left   int    `json:"left"`
}

func (s *Store) state(r Run) string {
	switch {
	case r.EndedAt != nil:
		return StateEnded
	case r.Limits.StartAt != nil && r.Limits.StartAt.After(s.now()):
		return StateWaiting
	}
	return StateRunning
}

// Report builds the report of one run with the hidden parts left out.
func (s *Store) Report(ctx context.Context, id string, v Visible, m Metrics) (Report, error) {
	r, err := s.Run(ctx, id)
	if err != nil {
		return Report{}, err
	}
	gaps, err := s.Gaps(ctx, id)
	if err != nil {
		return Report{}, err
	}
	out := Report{ID: r.ID, Label: r.Label, State: s.state(r), EndReason: r.EndReason, Shared: r.Shared, Gaps: gaps,
		Users: v.Has(ShowUsers) && !m.NoMembers && !m.NoUsers}
	if i := slices.IndexFunc(gaps, func(g Gap) bool { return g.ClosedAt == nil }); i >= 0 {
		out.Outage = &gaps[i]
	}
	if out.Lost, err = s.loss(ctx, r); err != nil {
		return Report{}, err
	}
	if v.Has(ShowTimes) {
		out.Times = &Times{r.StartedAt, r.CountedFrom, r.EndedAt, r.Limits.StartAt, r.Limits.EndAt}
	}
	out.NeedsUpdate, out.Partial = m.NeedsUpdate, m.Partial
	fillViews(&out, r, v, m)
	if err := s.fillMembers(ctx, &out, r, v, m); err != nil {
		return Report{}, err
	}
	if v.Has(ShowChart) {
		if out.Chart, err = s.chart(ctx, id, v, m); err != nil {
			return Report{}, err
		}
	}
	return out, s.addFacts(ctx, &out, r, v, m)
}

func fillViews(out *Report, r Run, v Visible, m Metrics) {
	if m.NoViews {
		out.Unavailable = append(out.Unavailable, ShowViewers)
	} else if v.Has(ShowViewers) {
		out.Viewers = &r.Viewers
		if !m.NoShows {
			out.Shows = &r.Shows
		}
	}
	if !v.Has(ShowRemaining) {
		return
	}
	left := func(most, have int) *int {
		if most == 0 {
			return nil
		}
		n := max(most-have, 0)
		return &n
	}
	rem := Remaining{}
	if !m.NoMembers && v.Has(ShowMembers) {
		rem.Members = left(r.Limits.MaxMembers, r.Members)
	}
	if !m.NoViews && v.Has(ShowViewers) {
		rem.Viewers = left(r.Limits.MaxViewers, r.Viewers)
	}
	out.Remaining = &rem
}

func (s *Store) fillMembers(ctx context.Context, out *Report, r Run, v Visible, m Metrics) error {
	if m.NoMembers {
		out.Unavailable = append(out.Unavailable, ShowMembers, ShowLeft)
		return nil
	}
	if m.NoLeaves {
		out.Unavailable = append(out.Unavailable, ShowLeft)
	}
	var still, left int
	err := s.pool.QueryRow(ctx, `select count(distinct user_id) filter (where left_at is null),
		count(distinct user_id) filter (where left_at is not null and not exists
			(select 1 from report_members n where n.run_id = m.run_id and n.user_id = m.user_id and n.left_at is null))
		from report_members m where run_id = $1`, r.ID).Scan(&still, &left)
	if err != nil {
		return wrapReport(err)
	}
	if v.Has(ShowMembers) {
		out.Joined = &r.Members
		if !m.NoLeaves {
			out.StillIn = &still
		}
	}
	if v.Has(ShowLeft) && !m.NoLeaves {
		out.Left = &left
	}
	return nil
}

const tehran = `at time zone 'Asia/Tehran'`

func (s *Store) chart(ctx context.Context, run string, v Visible, m Metrics) ([]Day, error) {
	views := v.Has(ShowViewers) && !m.NoViews
	joins := v.Has(ShowMembers) && !m.NoMembers
	leaves := v.Has(ShowLeft) && !m.NoLeaves && !m.NoMembers
	rows, err := s.pool.Query(ctx, `select to_char(day, 'YYYY-MM-DD'), sum(views)::int, sum(joined)::int, sum(gone)::int from (
			select (first_at `+tehran+`)::date as day, 1 as views, 0 as joined, 0 as gone from report_viewers where run_id = $1 and $2
			union all select (joined_at `+tehran+`)::date, 0, 1, 0 from report_members where run_id = $1 and $3
			union all select (left_at `+tehran+`)::date, 0, 0, 1 from report_members where run_id = $1 and left_at is not null and $4
		) e group by day order by day desc limit 90`, run, views, joins, leaves)
	if err != nil {
		return nil, wrapReport(err)
	}
	defer rows.Close()
	var out []Day
	for rows.Next() {
		var d Day
		if err := rows.Scan(&d.Day, &d.Views, &d.Joined, &d.Left); err != nil {
			return nil, wrapReport(err)
		}
		out = append(out, d)
	}
	slices.Reverse(out)
	return out, wrapReport(rows.Err())
}
