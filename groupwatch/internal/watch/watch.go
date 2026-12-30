// Package watch is the silent half of the group watcher: it turns every group
// message into numbers in memory, remembers who joined and left, and once a day
// publishes the group's activity report. It never writes in a group.
//
// Message text is read by features.Extract and goes no further: nothing here,
// in the store, or in a log line holds it.
package watch

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/mrjvadi/groupwatch/internal/features"
	"github.com/mrjvadi/groupwatch/internal/store"
)

// Bus publishes events.
type Bus interface {
	Publish(ctx context.Context, subject string, payload any) error
}

// Telegram is what the watcher asks of the Bot API.
type Telegram interface {
	GetChatMemberCount(ctx context.Context, chatID int64) (int, error)
}

// DefaultNewIDFloor is the id above which an account is "new": Telegram hands
// out ids in increasing order, so the id is a rough age.
const DefaultNewIDFloor int64 = 8_000_000_000

// maxKnownUsers bounds the in-memory "already recorded" set per process.
const maxKnownUsers = 500_000

// Watcher measures the groups the bot is admin in.
type Watcher struct {
	Store      *store.Store
	Bus        Bus
	TG         Telegram
	Bot        string // the bot's id, a subject token
	BotID      int64
	Log        *slog.Logger
	Now        func() time.Time
	NewIDFloor int64

	mu    sync.Mutex
	chats map[int64]store.Chat
	segs  map[int64]*segment
	known map[[2]int64]struct{}
}

// New finishes a watcher whose public fields are set.
func New(w *Watcher) *Watcher {
	w.chats = map[int64]store.Chat{}
	w.segs = map[int64]*segment{}
	w.known = map[[2]int64]struct{}{}
	if w.Now == nil {
		w.Now = func() time.Time { return time.Now().UTC() }
	}
	if w.NewIDFloor == 0 {
		w.NewIDFloor = DefaultNewIDFloor
	}
	if w.Log == nil {
		w.Log = slog.Default()
	}
	return w
}

// Load reads the active chats; call once at start.
func (w *Watcher) Load(ctx context.Context) error {
	chats, err := w.Store.ActiveChats(ctx)
	if err != nil {
		return err
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.chats = map[int64]store.Chat{}
	for _, c := range chats {
		w.chats[c.ID] = c
	}
	return nil
}

// Tracked reports whether the bot is admin in the chat.
func (w *Watcher) Tracked(chatID int64) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	_, ok := w.chats[chatID]
	return ok
}

func (w *Watcher) setChat(c store.Chat) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.chats[c.ID] = c
}

func (w *Watcher) dropChat(id int64) {
	w.mu.Lock()
	defer w.mu.Unlock()
	delete(w.chats, id)
}

func (w *Watcher) trackedChats() []store.Chat {
	w.mu.Lock()
	defer w.mu.Unlock()
	out := make([]store.Chat, 0, len(w.chats))
	for _, c := range w.chats {
		out = append(out, c)
	}
	return out
}

// segment is one chat's in-memory accumulator between two flushes.
type segment struct {
	mu      sync.Mutex
	chat    int64
	day     string
	d       *features.Day
	senders map[int64]int
}

func (s *segment) add(f features.Feature) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.d.Add(f)
	s.senders[f.Sender]++
}

// take closes what the segment holds and starts afresh, keeping the hashes.
// ok is false when nothing was added since the last take.
func (s *segment) take() (seg store.Segment, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sum := s.d.Summary()
	if sum.Messages == 0 {
		return store.Segment{}, false
	}
	seg = store.Segment{ChatID: s.chat, Day: s.day, Summary: sum, Senders: s.senders, Hashes: s.d.SeenHashes()}
	s.d = features.NewDay(seg.Hashes)
	s.senders = map[int64]int{}
	return seg, true
}

// segmentFor returns the chat's accumulator for a day, saving the previous
// day's first when the day has turned.
func (w *Watcher) segmentFor(ctx context.Context, chat int64, day string) (*segment, error) {
	w.mu.Lock()
	s := w.segs[chat]
	w.mu.Unlock()
	if s != nil && s.day == day {
		return s, nil
	}
	if s != nil {
		if err := w.saveSegment(ctx, s); err != nil {
			return nil, err
		}
	}
	hashes, err := w.Store.RecentHashes(ctx, chat, w.Now())
	if err != nil {
		return nil, err
	}
	fresh := &segment{chat: chat, day: day, d: features.NewDay(hashes), senders: map[int64]int{}}
	w.mu.Lock()
	defer w.mu.Unlock()
	if cur := w.segs[chat]; cur != nil && cur.day == day {
		return cur, nil
	}
	w.segs[chat] = fresh
	return fresh, nil
}

func (w *Watcher) saveSegment(ctx context.Context, s *segment) error {
	seg, ok := s.take()
	if !ok {
		return nil
	}
	return w.Store.SaveSegment(ctx, seg, w.Now())
}

// Flush stores every accumulator's counts. Called every few minutes and on
// shutdown, so a restart loses at most the last interval.
func (w *Watcher) Flush(ctx context.Context) error {
	w.mu.Lock()
	segs := make([]*segment, 0, len(w.segs))
	for _, s := range w.segs {
		segs = append(segs, s)
	}
	w.mu.Unlock()
	var first error
	for _, s := range segs {
		if err := w.saveSegment(ctx, s); err != nil && first == nil {
			first = err
		}
	}
	return first
}
