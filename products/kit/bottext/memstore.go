package bottext

import (
	"context"
	"maps"
	"slices"
	"sync"
	"time"
)

// MemStore is a Store in memory, for tests and the demo harness.
type MemStore struct {
	now func() time.Time

	mu       sync.Mutex
	snap     Snapshot
	history  map[string][]Revision
	failures map[string]Failure
	nextID   int64
}

// NewMemStore returns an empty store.
func NewMemStore(now func() time.Time) *MemStore {
	return &MemStore{now: now, snap: Snapshot{Overrides: map[string]Override{}},
		history: map[string][]Revision{}, failures: map[string]Failure{}}
}

func (s *MemStore) copySnapshot() Snapshot {
	return Snapshot{Version: s.snap.Version, Overrides: maps.Clone(s.snap.Overrides)}
}

// Load implements Store.
func (s *MemStore) Load(context.Context) (Snapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.copySnapshot(), nil
}

// Save implements Store.
func (s *MemStore) Save(_ context.Context, actor, version int64, changes map[string]Override) (Snapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if version != s.snap.Version {
		return Snapshot{}, ErrVersion
	}
	s.snap.Version++
	for key, o := range changes {
		if o.zero() {
			delete(s.snap.Overrides, key)
		} else {
			s.snap.Overrides[key] = o
		}
		s.nextID++
		h := append([]Revision{{ID: s.nextID, Actor: actor, At: s.now(), Override: o}}, s.history[key]...)
		s.history[key] = h[:min(len(h), HistoryKept)]
		delete(s.failures, key)
	}
	return s.copySnapshot(), nil
}

// History implements Store.
func (s *MemStore) History(_ context.Context, key string) ([]Revision, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.history[key]), nil
}

// RecordFailure implements Store.
func (s *MemStore) RecordFailure(_ context.Context, key, reason string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.failures[key] = Failure{Reason: reason, At: s.now()}
	return nil
}

// Failures implements Store.
func (s *MemStore) Failures(context.Context) (map[string]Failure, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return maps.Clone(s.failures), nil
}
