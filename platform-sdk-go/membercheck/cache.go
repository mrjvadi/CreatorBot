package membercheck

import (
	"container/list"
	"sync"
	"time"
)

type key struct{ chat, user int64 }

// entry is a verified answer. CheckedAt is when Telegram said it, not when it
// was stored: the contract has the caller judge an answer's age by it.
type entry struct {
	key       key
	status    Status
	checkedAt time.Time
	expires   time.Time
}

// cache holds verified answers only, in memory, oldest out first when full.
// Nothing here is persistent: losing it costs a few Telegram calls.
type cache struct {
	mu    sync.Mutex
	max   int
	order *list.List // front = oldest
	byKey map[key]*list.Element
}

func newCache(max int) *cache {
	return &cache{max: max, order: list.New(), byKey: make(map[key]*list.Element)}
}

// get returns a live entry. An expired one is dropped on the way.
func (c *cache) get(k key, now time.Time) (entry, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	el, ok := c.byKey[k]
	if !ok {
		return entry{}, false
	}
	e := el.Value.(entry)
	if !now.Before(e.expires) {
		c.order.Remove(el)
		delete(c.byKey, k)
		return entry{}, false
	}
	return e, true
}

// put stores or replaces. A replaced entry moves to the back: it is new.
func (c *cache) put(e entry) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if el, ok := c.byKey[e.key]; ok {
		c.order.Remove(el)
	}
	c.byKey[e.key] = c.order.PushBack(e)
	for c.order.Len() > c.max {
		oldest := c.order.Front()
		c.order.Remove(oldest)
		delete(c.byKey, oldest.Value.(entry).key)
	}
}

func (c *cache) len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.order.Len()
}
