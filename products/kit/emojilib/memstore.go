package emojilib

import (
	"context"
	"slices"
	"sync"
)

// MemStore is a Store in memory, for tests and harnesses.
type MemStore struct {
	mu    sync.Mutex
	items []Emoji // newest first
}

// Add implements Store.
func (s *MemStore) Add(_ context.Context, list []Emoji) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	added := 0
	for _, e := range list {
		if len(s.items) >= MaxKept || slices.ContainsFunc(s.items, func(x Emoji) bool { return x.ID == e.ID }) {
			continue
		}
		s.items = slices.Insert(s.items, added, e)
		added++
	}
	return added, nil
}

// List implements Store.
func (s *MemStore) List(context.Context) ([]Emoji, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.items), nil
}

// Remove implements Store.
func (s *MemStore) Remove(_ context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := slices.IndexFunc(s.items, func(x Emoji) bool { return x.ID == id })
	if i < 0 {
		return ErrNotFound
	}
	s.items = slices.Delete(s.items, i, i+1)
	return nil
}
