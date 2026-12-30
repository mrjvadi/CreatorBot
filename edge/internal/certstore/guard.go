package certstore

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// An edge that was taken over can write and delete here. So every change to a
// stored value is logged with the edge's name, the value it replaced is kept
// outside the served tree, and the storage has a size it cannot grow past.
const (
	maxKeys  = 20000
	maxBytes = 256 << 20
	// keptVersions is how many days' first previous values each key keeps.
	keptVersions    = 7
	maxHistoryBytes = 512 << 20
)

var errFull = errors.New("certstore: the storage is full")

type edgeName struct{}

// usage is what the storage and its history hold, counted once at the first
// write and kept up from there: nothing else writes to either.
type usage struct {
	sizes   map[string]int64
	bytes   int64
	history int64
}

func (s *Server) count(ctx context.Context) error {
	if s.used != nil {
		return nil
	}
	u := &usage{sizes: map[string]int64{}}
	keys, err := s.storage.List(ctx, "", true)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	for _, k := range keys {
		info, err := s.storage.Stat(ctx, k)
		if err != nil || !info.IsTerminal {
			continue
		}
		u.sizes[k] = info.Size
		u.bytes += info.Size
	}
	if s.history != "" {
		_ = filepath.WalkDir(s.history, func(_ string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return nil //nolint:nilerr // what cannot be read is not counted
			}
			if info, err := d.Info(); err == nil {
				u.history += info.Size()
			}
			return nil
		})
	}
	s.used = u
	return nil
}

// put stores one value, keeping the one it replaces. s.mu is held.
func (s *Server) put(ctx context.Context, key string, value []byte) error {
	if err := s.count(ctx); err != nil {
		return err
	}
	old, had := s.used.sizes[key]
	if !had && len(s.used.sizes) >= s.maxKeys || s.used.bytes-old+int64(len(value)) > s.maxBytes {
		return errFull
	}
	if had {
		prev, err := s.storage.Load(ctx, key)
		if err != nil {
			return err
		}
		if !bytes.Equal(prev, value) {
			if err := s.keep(key, prev); err != nil {
				return err
			}
			s.changed(ctx, "overwrite", key)
		}
	}
	if err := s.storage.Store(ctx, key, value); err != nil {
		return err
	}
	s.used.sizes[key] = int64(len(value))
	s.used.bytes += int64(len(value)) - old
	return nil
}

// drop deletes a value, or everything under a directory, keeping each first.
// s.mu is held.
func (s *Server) drop(ctx context.Context, key string) error {
	if err := s.count(ctx); err != nil {
		return err
	}
	var gone []string
	for k := range s.used.sizes {
		if k == key || strings.HasPrefix(k, key+"/") {
			gone = append(gone, k)
		}
	}
	for _, k := range gone {
		prev, err := s.storage.Load(ctx, k)
		if err != nil {
			return err
		}
		if err := s.keep(k, prev); err != nil {
			return err
		}
	}
	if err := s.storage.Delete(ctx, key); err != nil {
		return err
	}
	if len(gone) > 0 {
		s.changed(ctx, "delete", key, "values", len(gone))
	}
	for _, k := range gone {
		s.used.bytes -= s.used.sizes[k]
		delete(s.used.sizes, k)
	}
	return nil
}

func (s *Server) changed(ctx context.Context, what, key string, more ...any) {
	edge, _ := ctx.Value(edgeName{}).(string)
	s.log.Info("an edge changed the certificate storage", append([]any{"edge", edge, "change", what, "key", key}, more...)...)
}

// keep writes a value about to be lost to history/<key>~<day>. The first one
// of a day stays, so writing again and again does not push the good one out.
func (s *Server) keep(key string, value []byte) error {
	// Challenge tokens and OCSP staples are short lived and worth nothing.
	if s.history == "" || strings.Contains(key, "challenge_tokens") || strings.HasPrefix(key, "ocsp") {
		return nil
	}
	path := filepath.Join(s.history, filepath.FromSlash(key))
	name := path + "~" + s.now().UTC().Format("20060102")
	if _, err := os.Stat(name); err == nil {
		return nil
	}
	if s.used.history+int64(len(value)) > s.maxHistory {
		s.log.Error("certificate history is full: the change is refused", "key", key, "dir", s.history)
		return errFull
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(name, value, 0o600); err != nil {
		return err
	}
	s.used.history += int64(len(value))
	s.prune(path)
	return nil
}

func (s *Server) prune(path string) {
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil {
		return
	}
	var versions []string
	for _, e := range entries {
		day, ok := strings.CutPrefix(e.Name(), filepath.Base(path)+"~")
		if _, err := time.Parse("20060102", day); ok && err == nil {
			versions = append(versions, filepath.Join(filepath.Dir(path), e.Name()))
		}
	}
	slices.Sort(versions)
	for _, old := range versions[:max(0, len(versions)-keptVersions)] {
		info, err := os.Stat(old)
		if err == nil && os.Remove(old) == nil {
			s.used.history -= info.Size()
		}
	}
}
