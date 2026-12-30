package chat

import (
	"hash/fnv"
	"sync"
	"time"

	aiv1 "github.com/mrjvadi/platform-contracts/ai/v1"
)

const (
	answerTTL  = 10 * time.Minute
	maxAnswers = 2000
)

// cache keeps recent answers in memory only, so that a caller that lost a reply
// gets it again instead of nothing. Message text is never written anywhere.
type cache struct {
	now func() time.Time

	mu sync.Mutex
	m  map[string]cached
}

type cached struct {
	reply aiv1.ChatReply
	until time.Time
}

func newCache(now func() time.Time) *cache { return &cache{now: now, m: map[string]cached{}} }

func answerKey(instance, key string) string { return instance + "\x00" + key }

func (c *cache) put(instance, key string, r aiv1.ChatReply) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.m) >= maxAnswers {
		c.evict()
	}
	c.m[answerKey(instance, key)] = cached{reply: r, until: c.now().Add(answerTTL)}
}

// evict drops the expired answers, or any one when none has expired.
func (c *cache) evict() {
	for k, v := range c.m {
		if !c.now().Before(v.until) {
			delete(c.m, k)
		}
	}
	for k := range c.m {
		if len(c.m) < maxAnswers {
			return
		}
		delete(c.m, k)
	}
}

func (c *cache) get(instance, key string) (aiv1.ChatReply, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	v, ok := c.m[answerKey(instance, key)]
	if !ok || !c.now().Before(v.until) {
		return aiv1.ChatReply{}, false
	}
	return v.reply, true
}

// stripes serialises hold opening per payer within the process, so that a burst
// of calls opens one hold rather than one each.
type stripes [64]sync.Mutex

func (s *stripes) lock(payer string) (unlock func()) {
	h := fnv.New32a()
	_, _ = h.Write([]byte(payer))
	m := &s[h.Sum32()%uint32(len(s))]
	m.Lock()
	return m.Unlock
}
