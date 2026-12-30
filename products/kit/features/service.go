package features

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"sync"
)

// Store is the product's settings table; every product's store already has
// these two.
type Store interface {
	Settings(ctx context.Context) (map[string]string, error)
	SetSetting(ctx context.Context, key, value string) error
}

// Service reads and writes a product's switches. It is safe for concurrent use
// and one process shares one Service between its bot and its panel.
type Service struct {
	catalogue Catalogue
	store     Store
	log       *slog.Logger

	writing sync.Mutex // one change at a time: a change reads, then writes

	mu    sync.Mutex
	known map[string]string // the last rows read; nil before the first
	gen   uint64            // raised by every write, so a slower read is not kept
}

// New builds a Service. log may be nil.
func New(c Catalogue, s Store, log *slog.Logger) (*Service, error) {
	if s == nil {
		return nil, errors.New("features: a store is required")
	}
	if err := c.Check(); err != nil {
		return nil, err
	}
	if log == nil {
		log = slog.Default()
	}
	return &Service{catalogue: c, store: s, log: log}, nil
}

// Catalogue is what the Service was built with.
func (s *Service) Catalogue() Catalogue { return s.catalogue }

// Snapshot is the state now. When the settings cannot be read it is the last
// state that could be, and before any, the defaults: a failure never switches a
// restriction off by itself.
func (s *Service) Snapshot(ctx context.Context) Set {
	return s.catalogue.Read(s.rows(ctx))
}

// On is Snapshot(ctx).On(key).
func (s *Service) On(ctx context.Context, key string) bool { return s.Snapshot(ctx).On(key) }

func (s *Service) rows(ctx context.Context) map[string]string {
	s.mu.Lock()
	gen := s.gen
	s.mu.Unlock()
	rows, err := s.store.Settings(ctx)
	s.mu.Lock()
	defer s.mu.Unlock()
	if err != nil {
		s.log.Warn("features: reading the settings; using the last known state", "err", err)
		return s.known
	}
	if gen == s.gen {
		s.known = rows
	}
	return rows
}

// Change switches key to "0", "1" or "" (back to the default).
func (s *Service) Change(ctx context.Context, key, value string) error {
	if err := s.catalogue.Validate(key, value); err != nil {
		return err
	}
	f, _ := s.catalogue.Find(key)
	s.writing.Lock()
	defer s.writing.Unlock()
	rows, err := s.store.Settings(ctx)
	if err != nil {
		return fmt.Errorf("features: reading the settings: %w", err)
	}
	next := maps.Clone(rows)
	if next == nil {
		next = map[string]string{}
	}
	for _, w := range f.backing().Writes(rows, value) {
		if err := s.store.SetSetting(ctx, w.Key, w.Value); err != nil {
			return fmt.Errorf("features: storing %s: %w", w.Key, err)
		}
		if w.Value == "" {
			delete(next, w.Key)
		} else {
			next[w.Key] = w.Value
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.gen++
	s.known = next
	return nil
}
