// Package promoplantest is the plan store for tests of a bot that shows ads:
// the plans live in memory, so no database is needed to give a Puller a plan.
package promoplantest

import (
	"context"
	"sync"
	"time"

	"github.com/mrjvadi/products/kit/promoplan"
)

// MemStore is a promoplan.Store in memory.
type MemStore struct {
	mu  sync.Mutex
	all map[string]promoplan.Stored
}

var _ promoplan.Store = (*MemStore)(nil)

// New holds the given plans.
func New(plans ...promoplan.Stored) *MemStore {
	m := &MemStore{all: map[string]promoplan.Stored{}}
	for _, p := range plans {
		m.all[p.Provider] = p
	}
	return m
}

// All implements promoplan.Store.
func (m *MemStore) All(context.Context) ([]promoplan.Stored, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]promoplan.Stored, 0, len(m.all))
	for _, p := range m.all {
		out = append(out, p)
	}
	return out, nil
}

// Save implements promoplan.Store.
func (m *MemStore) Save(_ context.Context, s promoplan.Stored) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.all[s.Provider] = s
	return nil
}

// Extend implements promoplan.Store.
func (m *MemStore) Extend(_ context.Context, provider string, rev int64, validUntil, pulledAt time.Time) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.all[provider]
	if !ok || s.Rev != rev {
		return false, nil
	}
	s.ValidUntil, s.PulledAt = validUntil, pulledAt
	m.all[provider] = s
	return true, nil
}

// Delete implements promoplan.Store.
func (m *MemStore) Delete(_ context.Context, provider string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.all, provider)
	return nil
}

// Retain implements promoplan.Store.
func (m *MemStore) Retain(_ context.Context, providers []string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	keep := map[string]bool{}
	for _, p := range providers {
		keep[p] = true
	}
	for k := range m.all {
		if !keep[k] {
			delete(m.all, k)
		}
	}
	return nil
}

// DropExpired implements promoplan.Store.
func (m *MemStore) DropExpired(_ context.Context, now time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for k, s := range m.all {
		if !s.ValidUntil.After(now) {
			delete(m.all, k)
		}
	}
	return nil
}
