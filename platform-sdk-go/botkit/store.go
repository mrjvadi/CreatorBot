package botkit

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/mrjvadi/platform-sdk-go/redisx"
)

// ErrNotFound is a missing or expired key.
var ErrNotFound = errors.New("botkit: not found")

// Store is the small key-value surface conversation state and confirm tokens
// need. GetDel must be atomic: of concurrent callers exactly one gets the value.
type Store interface {
	Set(ctx context.Context, key string, val []byte, ttl time.Duration) error
	Get(ctx context.Context, key string) ([]byte, error)
	GetDel(ctx context.Context, key string) ([]byte, error)
	Del(ctx context.Context, key string) error
}

// ── Redis ──────────────────────────────────────────────────────────────────

type redisStore struct{ c *redisx.Client }

// NewRedisStore backs a Store with a namespaced redisx client.
func NewRedisStore(c *redisx.Client) Store { return redisStore{c: c} }

func (r redisStore) Set(ctx context.Context, key string, val []byte, ttl time.Duration) error {
	return r.c.Set(ctx, key, string(val), ttl)
}

func (r redisStore) Get(ctx context.Context, key string) ([]byte, error) {
	v, err := r.c.Get(ctx, key)
	if errors.Is(err, redisx.ErrNil) {
		return nil, ErrNotFound
	}
	return []byte(v), err
}

func (r redisStore) GetDel(ctx context.Context, key string) ([]byte, error) {
	v, err := r.c.GetDel(ctx, key)
	if errors.Is(err, redisx.ErrNil) {
		return nil, ErrNotFound
	}
	return []byte(v), err
}

func (r redisStore) Del(ctx context.Context, key string) error { return r.c.Del(ctx, key) }

// ── memory (tests) ─────────────────────────────────────────────────────────

type memEntry struct {
	val []byte
	exp time.Time // zero: never
}

// MemStore is an in-memory Store for tests and single-process tools.
type MemStore struct {
	mu  sync.Mutex
	m   map[string]memEntry
	now func() time.Time
}

// NewMemStore returns an empty store. now may be nil (time.Now); tests pass a
// controllable clock to expire entries.
func NewMemStore(now func() time.Time) *MemStore {
	if now == nil {
		now = time.Now
	}
	return &MemStore{m: map[string]memEntry{}, now: now}
}

func (s *MemStore) Set(_ context.Context, key string, val []byte, ttl time.Duration) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	e := memEntry{val: append([]byte(nil), val...)}
	if ttl > 0 {
		e.exp = s.now().Add(ttl)
	}
	s.m[key] = e
	return nil
}

func (s *MemStore) live(key string) (memEntry, bool) {
	e, ok := s.m[key]
	if !ok {
		return e, false
	}
	if !e.exp.IsZero() && !s.now().Before(e.exp) {
		delete(s.m, key)
		return e, false
	}
	return e, true
}

func (s *MemStore) Get(_ context.Context, key string) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok := s.live(key)
	if !ok {
		return nil, ErrNotFound
	}
	return append([]byte(nil), e.val...), nil
}

func (s *MemStore) GetDel(_ context.Context, key string) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok := s.live(key)
	if !ok {
		return nil, ErrNotFound
	}
	delete(s.m, key)
	return e.val, nil
}

func (s *MemStore) Del(_ context.Context, key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.m, key)
	return nil
}
