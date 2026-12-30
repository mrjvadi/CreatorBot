// Package inbox is the edge's mailbox for payment calls
// (SPEC-PAYMENT-INBOX.md): what the bot could not be given is kept on the
// edge's disk and sent again. It decides nothing about money, and its logs name
// a host, a kind and a count only.
package inbox

import (
	"cmp"
	"crypto/cipher"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"time"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
)

// The limits: a stranger must not be able to fill the disk.
const (
	maxTotal   = 200 << 20
	blockSize  = 4 << 10 // the least a file costs, which also bounds their number
	perMinute  = 50
	keepFor    = 72 * time.Hour
	suffix     = ".call"
	countsFile = "counts.json"
)

var (
	errFull = errors.New("inbox: full")
	errRate = errors.New("inbox: too many for this host")
)

type item struct {
	name     string
	host     string
	sum      [32]byte
	received time.Time
	size     int64
	tries    int
	next     time.Time
}

type store struct {
	dir  string
	aead cipher.AEAD
	now  func() time.Time
	log  *slog.Logger
	max  int64

	mu     sync.Mutex
	items  []*item // oldest first
	size   int64
	recent map[string][]time.Time // stored in the last minute, by host
	counts creatorv1.EdgeInbox    // the totals; the waiting part is computed
	seq    int
}

// openStore reads what an earlier run left. Everything in it is due at once.
func openStore(dir string, now func() time.Time, log *slog.Logger) (*store, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	aead, err := newSealer(filepath.Join(dir, "key"))
	if err != nil {
		return nil, err
	}
	s := &store{dir: dir, aead: aead, now: now, log: log, max: maxTotal, recent: map[string][]time.Time{}}
	if raw, err := os.ReadFile(filepath.Join(dir, countsFile)); err == nil && json.Unmarshal(raw, &s.counts) != nil {
		log.Warn("the payment inbox's counts are unreadable and start again")
	}
	names, err := filepath.Glob(filepath.Join(dir, "*"+suffix))
	if err != nil {
		return nil, err
	}
	for _, path := range names {
		raw, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		c, err := open(aead, raw)
		if err != nil {
			log.Error("a kept payment call is damaged and is dropped", "count", 1)
			s.counts.GivenUp++
			s.counts.LastGivenUp = now().UTC()
			_ = os.Remove(path)
			continue
		}
		s.add(&item{name: filepath.Base(path), host: c.Host, sum: c.sum(), received: c.Received, size: cost(len(raw))})
	}
	slices.SortStableFunc(s.items, func(a, b *item) int { return cmp.Or(a.received.Compare(b.received), cmp.Compare(a.name, b.name)) })
	return s, nil
}

func cost(n int) int64 { return int64(max(n, blockSize)) }

// add is called with s.mu held, or before the store is shared.
func (s *store) add(it *item) {
	s.items = append(s.items, it)
	s.size += it.size
}

// put keeps a call. When it returns nil the call is on the disk, or an equal
// one already is.
func (s *store) put(c Call) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	sum, now := c.sum(), s.now()
	if slices.ContainsFunc(s.items, func(it *item) bool { return it.sum == sum }) {
		return nil
	}
	s.recent[c.Host] = slices.DeleteFunc(s.recent[c.Host], func(t time.Time) bool { return now.Sub(t) >= time.Minute })
	if len(s.recent[c.Host]) >= perMinute {
		return s.refused(c.Host, errRate)
	}
	raw, err := seal(s.aead, c)
	if err != nil {
		return s.refused(c.Host, err)
	}
	if s.size+cost(len(raw)) > s.max {
		return s.refused(c.Host, errFull)
	}
	s.seq++
	name := strconv.FormatInt(c.Received.UnixNano(), 10) + "-" + strconv.Itoa(s.seq) + suffix
	if err := writeFile(filepath.Join(s.dir, name), raw); err != nil {
		return s.refused(c.Host, err)
	}
	s.recent[c.Host] = append(s.recent[c.Host], now)
	s.add(&item{name: name, host: c.Host, sum: sum, received: c.Received, size: cost(len(raw)),
		next: now.Add(delays[0])})
	return nil
}

// refused is called with s.mu held.
func (s *store) refused(host string, why error) error {
	s.counts.LastRefused, s.counts.LastRefusedHost = s.now().UTC(), host
	s.saveCounts()
	return why
}

func (s *store) read(name string) (Call, error) {
	raw, err := os.ReadFile(filepath.Join(s.dir, name))
	if err != nil {
		return Call{}, err
	}
	return open(s.aead, raw)
}

// remove deletes a call that was delivered, or given up.
func (s *store) remove(it *item, delivered bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := slices.Index(s.items, it)
	if i < 0 {
		return
	}
	if err := os.Remove(filepath.Join(s.dir, it.name)); err != nil && !errors.Is(err, os.ErrNotExist) {
		s.log.Error("a kept payment call is not deleted", "host", it.host, "err", err)
	}
	s.items = slices.Delete(s.items, i, i+1)
	s.size -= it.size
	if delivered {
		s.counts.Delivered++
	} else {
		s.counts.GivenUp++
		s.counts.LastGivenUp, s.counts.LastGivenUpHost = s.now().UTC(), it.host
	}
	s.saveCounts()
}

// saveCounts is called with s.mu held.
func (s *store) saveCounts() {
	raw, err := json.Marshal(s.counts)
	if err == nil {
		err = writeFile(filepath.Join(s.dir, countsFile), raw)
	}
	if err != nil {
		s.log.Warn("the payment inbox's counts are not saved", "err", err)
	}
}

func (s *store) snapshot() creatorv1.EdgeInbox {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := s.counts
	out.Waiting = len(s.items)
	if len(s.items) > 0 {
		out.Oldest, out.OldestHost = s.items[0].received.UTC(), s.items[0].host
	}
	return out
}
