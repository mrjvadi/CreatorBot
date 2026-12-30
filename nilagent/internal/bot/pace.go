package bot

import (
	"sync"
	"time"
)

// Bursts in groups. Someone who keeps running into them waits longer.
const (
	personPerMinute = 5
	groupPerMinute  = 20
	offences        = 3
	cooldown        = 10 * time.Minute
	noticeEvery     = time.Hour
)

type window struct {
	since   time.Time
	count   int
	strikes int
	struck  time.Time
	until   time.Time
}

type pace struct {
	mu      sync.Mutex
	m       map[[2]int64]*window
	noticed map[int64]time.Time
}

func newPace() *pace { return &pace{m: map[[2]int64]*window{}, noticed: map[int64]time.Time{}} }

// allow counts one call of person in group.
func (p *pace) allow(group, person int64, now time.Time) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.m) > 5000 {
		clear(p.m)
	}
	// The person first: their flood must not use up the group's share.
	return p.count([2]int64{group, person}, personPerMinute, now) && p.count([2]int64{group, 0}, groupPerMinute, now)
}

func (p *pace) count(key [2]int64, limit int, now time.Time) bool {
	w := p.m[key]
	if w == nil {
		w = &window{since: now}
		p.m[key] = w
	}
	if now.Before(w.until) {
		return false
	}
	if now.Sub(w.since) >= time.Minute {
		w.since, w.count = now, 0
	}
	w.count++
	if w.count <= limit {
		return true
	}
	if w.count == limit+1 && key[1] != 0 {
		if now.Sub(w.struck) > time.Hour {
			w.strikes = 0
		}
		w.strikes, w.struck = w.strikes+1, now
		if w.strikes >= offences {
			w.until = now.Add(cooldown)
		}
	}
	return false
}

// notice reports whether the group may be told about a limit now.
func (p *pace) notice(group int64, now time.Time) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if now.Sub(p.noticed[group]) < noticeEvery {
		return false
	}
	p.noticed[group] = now
	return true
}
