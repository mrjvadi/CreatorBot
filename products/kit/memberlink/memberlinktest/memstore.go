package memberlinktest

import (
	"context"
	"fmt"
	"sync"
	"time"

	linkv1 "github.com/mrjvadi/platform-contracts/link/v1"

	"github.com/mrjvadi/products/kit/link"
	"github.com/mrjvadi/products/kit/pgstore"
)

type rec struct {
	pair link.Pair
	key  linkv1.Key
}

// MemStore is a link.Store in memory with one key per pairing (no rotation,
// no sealing), enough for a bot's tests.
type MemStore struct {
	mu    sync.Mutex
	order []string
	byAdr map[string]*rec
}

// NewMemStore makes an empty store.
func NewMemStore() *MemStore { return &MemStore{byAdr: map[string]*rec{}} }

var _ link.Store = (*MemStore)(nil)

func (s *MemStore) put(p link.NewPair, role link.Role, in link.Issued, connected bool) link.Pair {
	r, ok := s.byAdr[p.Address]
	if !ok {
		r = &rec{}
		s.byAdr[p.Address] = r
		s.order = append(s.order, p.Address)
	}
	pair := link.Pair{Address: p.Address, Product: p.Product, Username: p.Username, Label: p.Label, Role: role, KeyID: in.KeyID}
	if connected {
		now := time.Now()
		pair.ConnectedAt = &now
	}
	r.pair, r.key = pair, in.Key
	return pair
}

// List implements link.Store.
func (s *MemStore) List(context.Context) ([]link.Pair, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]link.Pair, 0, len(s.order))
	for _, a := range s.order {
		out = append(out, s.byAdr[a].pair)
	}
	return out, nil
}

// Get implements link.Store.
func (s *MemStore) Get(_ context.Context, address string) (link.Pair, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.byAdr[address]
	if !ok {
		return link.Pair{}, pgstore.ErrNotFound
	}
	return r.pair, nil
}

// Create implements link.Store (the provider side).
func (s *MemStore) Create(_ context.Context, p link.NewPair) (link.Pair, link.Issued, error) {
	key, err := linkv1.NewKey()
	if err != nil {
		return link.Pair{}, link.Issued{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	in := link.Issued{KeyID: 1, Key: key}
	return s.put(p, link.Provider, in, false), in, nil
}

// Put implements link.Store (the consumer side).
func (s *MemStore) Put(_ context.Context, p link.NewPair, in link.Issued) (link.Pair, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.put(p, link.Consumer, in, true), nil
}

// Confirm implements link.Store.
func (s *MemStore) Confirm(_ context.Context, address string) (link.Pair, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.byAdr[address]
	if !ok {
		return link.Pair{}, pgstore.ErrNotFound
	}
	now := time.Now()
	r.pair.ConnectedAt = &now
	return r.pair, nil
}

// Rotate is not needed by a bot's tests.
func (s *MemStore) Rotate(context.Context, string) (link.Pair, link.Issued, error) {
	return link.Pair{}, link.Issued{}, fmt.Errorf("memberlinktest: rotate: %w", pgstore.ErrInvalid)
}

// Delete implements link.Store.
func (s *MemStore) Delete(_ context.Context, address string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.byAdr[address]; !ok {
		return pgstore.ErrNotFound
	}
	delete(s.byAdr, address)
	for i, a := range s.order {
		if a == address {
			s.order = append(s.order[:i], s.order[i+1:]...)
			break
		}
	}
	return nil
}

// Key implements link.Store.
func (s *MemStore) Key(_ context.Context, address string, keyID uint16) (link.Pair, linkv1.Key, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.byAdr[address]
	if !ok || r.pair.KeyID != keyID {
		return link.Pair{}, linkv1.Key{}, pgstore.ErrNotFound
	}
	return r.pair, r.key, nil
}

// Signing implements link.Store.
func (s *MemStore) Signing(_ context.Context, address string) (link.Pair, linkv1.Key, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.byAdr[address]
	if !ok {
		return link.Pair{}, linkv1.Key{}, pgstore.ErrNotFound
	}
	return r.pair, r.key, nil
}

// Touch implements link.Store.
func (s *MemStore) Touch(_ context.Context, address, username string, at time.Time, errText string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.byAdr[address]
	if !ok {
		return nil
	}
	if username != "" {
		r.pair.Username = username
	}
	if !at.IsZero() {
		r.pair.LastSeenAt = &at
	}
	r.pair.LastError = errText
	return nil
}
