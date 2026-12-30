package forcejoin

import (
	"context"
	"strconv"
	"sync"
	"time"
)

// Cache is a string store with expiry; redisx.Client is one (a missing key is
// any error).
type Cache interface {
	Get(ctx context.Context, key string) (string, error)
	Set(ctx context.Context, key, value string, ttl time.Duration) error
}

// Pending keeps, on the server, what a user was doing when the wall stopped
// them, so «عضو شدم» can carry on with it. The product validates what Take
// returns, as if the user had just sent it.
type Pending struct {
	Cache Cache // nil: kept in memory, lost on restart
	TTL   time.Duration

	mu  sync.Mutex
	mem map[int64]held
}

type held struct {
	action string
	until  time.Time
}

// maxAction is longer than any command or link payload.
const maxAction = 512

func (p *Pending) key(user int64) string { return "forcejoin:pending:" + strconv.FormatInt(user, 10) }

func (p *Pending) ttl() time.Duration {
	if p.TTL > 0 {
		return p.TTL
	}
	return time.Hour
}

// Save replaces what the user was doing.
func (p *Pending) Save(ctx context.Context, user int64, action string) error {
	if len(action) > maxAction {
		action = ""
	}
	if p.Cache != nil {
		return p.Cache.Set(ctx, p.key(user), action, p.ttl())
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.mem == nil || len(p.mem) >= maxCached {
		p.mem = map[int64]held{}
	}
	p.mem[user] = held{action, time.Now().Add(p.ttl())}
	return nil
}

// Take returns it once; "" when there is nothing.
func (p *Pending) Take(ctx context.Context, user int64) string {
	if p.Cache != nil {
		action, err := p.Cache.Get(ctx, p.key(user))
		if err != nil || action == "" {
			return ""
		}
		_ = p.Cache.Set(ctx, p.key(user), "", time.Second)
		return action
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	h, ok := p.mem[user]
	delete(p.mem, user)
	if !ok || time.Now().After(h.until) {
		return ""
	}
	return h.action
}
