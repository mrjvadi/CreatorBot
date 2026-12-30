package runreport

import (
	"context"
	"sync"
	"time"

	"github.com/mrjvadi/products/kit/lang"
)

// Reading is one person asking a bot for a report. The bot decides the two
// rights; what they allow is decided here, the same for every bot.
type Reading struct {
	Admin bool // may read every report of this bot
	// SharingOn is the owner's switch for shared reports.
	SharingOn bool
	Settings  Settings
	// Metrics is what a run cannot measure; nil: everything is measured.
	Metrics func(Run) Metrics
	// Words is the reader's language; the zero value: Persian.
	Words lang.Printer
}

// ReadText is the report named by code (as typed) as a bot message; ok is
// false when there is none this person may read. A report whose hidden parts
// cannot be read is not shown at all.
func (s *Store) ReadText(ctx context.Context, code string, who Reading) (text string, ok bool, err error) {
	id, valid := ParseCode(code)
	if !valid {
		return "", false, nil
	}
	run, err := s.Run(ctx, id)
	if err != nil {
		return "", false, nil //nolint:nilerr // an unknown id and no right look the same
	}
	if !who.Admin && !(run.Shared && who.SharingOn) {
		return "", false, nil
	}
	rows, err := who.Settings.Settings(ctx)
	if err != nil {
		return "", false, err
	}
	var m Metrics
	if who.Metrics != nil {
		m = who.Metrics(run)
	}
	r, err := s.Report(ctx, id, VisibleFrom(rows), m)
	if err != nil {
		return "", false, err
	}
	words := who.Words
	if words.Lang.Code == "" {
		words = lang.Kit().Printer(lang.Default)
	}
	return r.Text(words), true, nil
}

// Limiter bounds how often one caller may look up a report, so ids cannot be
// guessed by asking often. The zero value allows nothing; use NewLimiter.
type Limiter struct {
	mu     sync.Mutex
	most   int
	now    func() time.Time
	window time.Time
	used   map[int64]int
}

// NewLimiter allows most lookups a minute for each caller; now may be nil.
func NewLimiter(most int, now func() time.Time) *Limiter {
	if now == nil {
		now = time.Now
	}
	return &Limiter{most: most, now: now, used: map[int64]int{}}
}

// Allow counts one lookup of who.
func (l *Limiter) Allow(who int64) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if now := l.now(); now.Sub(l.window) >= time.Minute {
		l.window = now
		clear(l.used)
	}
	l.used[who]++
	return l.used[who] <= l.most
}
