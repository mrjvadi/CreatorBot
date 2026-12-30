package search

import (
	"sync"
	"time"

	emojiv1 "github.com/mrjvadi/platform-contracts/emoji/v1"
)

const (
	cacheFor     = 24 * time.Hour
	cacheEntries = 5000
	// offFor is how long "search is off" is answered without asking again, so
	// the owner's grant works within half a minute.
	offFor = 30 * time.Second
)

// switchedOff remembers tgagent's last "off".
type switchedOff struct {
	mu    sync.Mutex
	now   func() time.Time
	until time.Time
}

func (o *switchedOff) is() bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.now().Before(o.until)
}

func (o *switchedOff) remember() {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.until = o.now().Add(offFor)
}

type entry struct {
	reply emojiv1.SearchReply
	until time.Time
}

type cache struct {
	mu   sync.Mutex
	now  func() time.Time
	kept map[string]entry
}

func newCache(now func() time.Time) *cache { return &cache{now: now, kept: map[string]entry{}} }

func (c *cache) get(key string) (emojiv1.SearchReply, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.kept[key]
	if !ok || !c.now().Before(e.until) {
		return emojiv1.SearchReply{}, false
	}
	return e.reply, true
}

func (c *cache) put(key string, reply emojiv1.SearchReply) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	if len(c.kept) >= cacheEntries {
		for k, e := range c.kept {
			// The expired ones, then any one.
			if !now.Before(e.until) || len(c.kept) >= cacheEntries {
				delete(c.kept, k)
			}
		}
	}
	c.kept[key] = entry{reply: reply, until: now.Add(cacheFor)}
}

// meter counts the searches of the running window, per bot and together.
type meter struct {
	mu     sync.Mutex
	now    func() time.Time
	limits Limits
	since  time.Time
	total  int
	bots   map[string]int
}

func newMeter(l Limits, now func() time.Time) *meter {
	return &meter{limits: l, now: now, bots: map[string]int{}}
}

func (m *meter) take(bot string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if now := m.now(); now.Sub(m.since) >= m.limits.Window {
		m.since, m.total, m.bots = now, 0, map[string]int{}
	}
	// A refused bot does not use up the others' share.
	if m.total >= m.limits.Total || m.bots[bot] >= m.limits.PerBot {
		return false
	}
	m.total++
	m.bots[bot]++
	return true
}

// giveBack returns a search that never reached Telegram.
func (m *meter) giveBack(bot string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.bots[bot] > 0 {
		m.bots[bot]--
		m.total--
	}
}
