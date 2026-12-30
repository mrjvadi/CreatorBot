package runreport

import (
	"context"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"
)

// Kinds of queued events.
const (
	evView = iota
	evJoin
	evLeave
	evSync
)

type event struct {
	kind    int
	subject string
	user    int64
	flag    bool // view: was not a member; leave: the time is approximate
	source  string
	at      time.Time
	done    chan struct{}
}

// queueSize is large enough for a burst of a whole channel's members.
const queueSize = 8192

// retries are the waits before each try at writing one event.
func retries() []time.Duration {
	return []time.Duration{0, 100 * time.Millisecond, 500 * time.Millisecond, 2 * time.Second}
}

// lostEvery is how often lost events are noted again while the database
// refuses even that.
const lostEvery = 10 * time.Second

// Recorder writes events in the order they happened without making the caller
// wait. Run must be running for anything to be written.
type Recorder struct {
	store   *Store
	log     *slog.Logger
	queue   chan event
	dropped atomic.Int64
	// On reports whether recording is switched on; nil: always.
	On func(ctx context.Context) bool

	mu   sync.Mutex
	lost map[string]int // events not written, by subject, still to be noted
}

// NewRecorder builds a Recorder; log may be nil.
func NewRecorder(s *Store, log *slog.Logger) *Recorder {
	if log == nil {
		log = slog.Default()
	}
	return &Recorder{store: s, log: log, queue: make(chan event, queueSize)}
}

func (r *Recorder) put(e event) {
	e.at = r.store.now()
	select {
	case r.queue <- e:
	default:
		r.log.Warn("runreport: queue full, event dropped", "dropped", r.dropped.Add(1))
		r.miss(e.subject)
	}
}

func (r *Recorder) miss(subject string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.lost == nil {
		r.lost = map[string]int{}
	}
	r.lost[subject]++
}

// noteLost puts the lost events on their reports; what fails is kept.
func (r *Recorder) noteLost(ctx context.Context) {
	r.mu.Lock()
	lost := r.lost
	r.lost = nil
	r.mu.Unlock()
	for subject, n := range lost {
		if err := r.store.Lost(ctx, subject, n); err != nil {
			r.log.Warn("runreport: noting lost events", "subject", subject, "err", err)
			r.mu.Lock()
			if r.lost == nil {
				r.lost = map[string]int{}
			}
			r.lost[subject] += n
			r.mu.Unlock()
		}
	}
}

// View queues Store.View.
func (r *Recorder) View(subject string, user int64, out bool) {
	r.put(event{kind: evView, subject: subject, user: user, flag: out})
}

// Join queues Store.Join.
func (r *Recorder) Join(subject string, user int64, source string) {
	r.put(event{kind: evJoin, subject: subject, user: user, source: source})
}

// Leave queues Store.Leave.
func (r *Recorder) Leave(subject string, user int64, approx bool) {
	r.put(event{kind: evLeave, subject: subject, user: user, flag: approx})
}

// Flush waits until everything queued before it is written.
func (r *Recorder) Flush(ctx context.Context) {
	done := make(chan struct{})
	select {
	case r.queue <- event{kind: evSync, done: done}:
	case <-ctx.Done():
		return
	}
	select {
	case <-done:
	case <-ctx.Done():
	}
}

// Run writes until ctx ends, then what is already queued.
func (r *Recorder) Run(ctx context.Context) {
	tick := time.NewTicker(lostEvery)
	defer tick.Stop()
	for {
		select {
		case e := <-r.queue:
			r.write(ctx, e)
		case <-tick.C:
			r.noteLost(ctx)
		case <-ctx.Done():
			last, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			defer cancel()
			for len(r.queue) > 0 {
				r.write(last, <-r.queue)
			}
			r.noteLost(last)
			return
		}
	}
}

func (r *Recorder) write(ctx context.Context, e event) {
	if e.kind == evSync {
		r.noteLost(ctx)
		close(e.done)
		return
	}
	if r.On != nil && !r.On(ctx) {
		return
	}
	var err error
	for _, wait := range retries() {
		select {
		case <-time.After(wait):
		case <-ctx.Done():
		}
		if err = r.apply(ctx, e); err == nil || ctx.Err() != nil {
			break
		}
	}
	if err != nil {
		r.log.Warn("runreport: record", "subject", e.subject, "err", err)
		r.miss(e.subject)
	}
}

func (r *Recorder) apply(ctx context.Context, e event) error {
	switch e.kind {
	case evView:
		return r.store.View(ctx, e.subject, e.user, e.flag, e.at)
	case evJoin:
		return r.store.Join(ctx, e.subject, e.user, e.source, e.at)
	}
	return r.store.Leave(ctx, e.subject, e.user, e.flag, e.at)
}
