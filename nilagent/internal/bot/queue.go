package bot

import (
	"context"
	"sync"

	"github.com/mrjvadi/nilagent/internal/store"
)

// waiting is how many messages of one person may wait behind the running one.
const waiting = 3

// lanes runs one job at a time for each person in each chat, at most a few at once for
// everyone.
type lanes struct {
	mu     sync.Mutex
	byTalk map[store.Talk]*lane
	slots  chan struct{}
	wg     sync.WaitGroup
	closed bool
}

type job func(ctx context.Context)

type queued struct {
	ctx context.Context
	run job
}

type lane struct {
	queue  []queued
	cancel context.CancelCauseFunc
}

func newLanes(atOnce int) *lanes {
	return &lanes{byTalk: map[store.Talk]*lane{}, slots: make(chan struct{}, atOnce)}
}

// errStopped is why a job's context ends when its person pressed Stop.
var errStopped = stopped{}

type stopped struct{}

func (stopped) Error() string { return "stopped by the person" }

// add queues run for a talk; false when too many already wait.
func (l *lanes) add(ctx context.Context, user store.Talk, run job) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return true
	}
	if q, ok := l.byTalk[user]; ok {
		if len(q.queue) >= waiting {
			return false
		}
		q.queue = append(q.queue, queued{ctx, run})
		return true
	}
	q := &lane{queue: []queued{{ctx, run}}}
	l.byTalk[user] = q
	l.wg.Add(1)
	go l.work(user, q) //nolint:contextcheck // each job carries its own context in the queue
	return true
}

func (l *lanes) work(user store.Talk, q *lane) {
	defer l.wg.Done()
	for {
		next, ctx, cancel, ok := l.take(user, q)
		if !ok {
			return
		}
		select {
		case l.slots <- struct{}{}:
			next.run(ctx)
			<-l.slots
		case <-ctx.Done():
			// Stopped while waiting for its turn: the job says so itself.
			next.run(ctx)
		}
		cancel(nil)
	}
}

func (l *lanes) take(user store.Talk, q *lane) (queued, context.Context, context.CancelCauseFunc, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(q.queue) == 0 || l.closed {
		delete(l.byTalk, user)
		return queued{}, nil, nil, false
	}
	next := q.queue[0]
	q.queue = q.queue[1:]
	ctx, cancel := context.WithCancelCause(next.ctx)
	q.cancel = cancel
	return next, ctx, cancel, true
}

// running reports whether the talk has a job.
func (l *lanes) running(user store.Talk) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	_, ok := l.byTalk[user]
	return ok
}

// stop cancels the talk's running job and drops what waits.
func (l *lanes) stop(user store.Talk) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if q, ok := l.byTalk[user]; ok {
		q.queue = nil
		if q.cancel != nil {
			q.cancel(errStopped)
		}
	}
}

// close ends every job and waits for them.
func (l *lanes) close() {
	l.mu.Lock()
	l.closed = true
	for _, q := range l.byTalk {
		if q.cancel != nil {
			q.cancel(context.Canceled)
		}
	}
	l.mu.Unlock()
	l.wg.Wait()
}

func (l *lanes) wait() { l.wg.Wait() }
