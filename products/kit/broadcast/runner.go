package broadcast

import (
	"context"
	"errors"
	"log/slog"
	"time"
)

// Queue is the state of the broadcasts; Feed.Queue is one.
type Queue interface {
	Running(ctx context.Context) (Broadcast, bool, error)
	// Recover turns claims nobody settled into unknown.
	Recover(ctx context.Context, id int64) (int, error)
	// Claim takes the next pending person; ok is false when there is nobody
	// left or the broadcast is no longer running.
	Claim(ctx context.Context, id int64) (user int64, ok bool, err error)
	Settle(ctx context.Context, id, user int64, to State) error
	// Release puts a claimed person back because nothing was delivered.
	Release(ctx context.Context, id, user int64, until time.Time) error
	// Finish marks a running broadcast with nobody left as done.
	Finish(ctx context.Context, id int64) error
	// Halt pauses a running broadcast and says why.
	Halt(ctx context.Context, id int64, reason string) error
	// Fail ends a broadcast that can never be sent.
	Fail(ctx context.Context, id int64, reason string) error
}

// Delivery sends one prepared broadcast to one chat. It may wait out a 429
// itself (ctx ends the wait) but must send each request with a context that a
// shutdown does not cancel, so the answer is always known.
type Delivery func(ctx context.Context, chat int64) error

// Sender delivers one message to one chat.
type Sender interface {
	Send(ctx context.Context, chat int64, m Message) error
}

// DefaultPace keeps a broadcast at 20 messages a second at most.
const DefaultPace = 50 * time.Millisecond

const (
	pollEvery   = 2 * time.Second
	sendTimeout = 30 * time.Second
	writeWait   = 5 * time.Second
	retrySlack  = time.Second
	// this many unclear answers in a row mean Telegram is unreachable: stop
	// before the whole audience is spent as "unknown".
	maxUnclear   = 10
	reasonDown   = "unreachable"
	reasonDenied = "unauthorized"
)

// GoneError says what is being sent no longer exists: every recipient would
// get the same answer, so the broadcast ends.
type GoneError struct{ Reason string }

func (e *GoneError) Error() string { return "broadcast: " + e.Reason }

// ErrPartly says part of the message reached the person before err: they are
// counted as failed and never sent to again.
var ErrPartly = errors.New("broadcast: partly delivered")

// ErrNotSent says a shutdown stopped a Delivery before anything reached the
// person: they are put back and get it on the next run.
var ErrNotSent = errors.New("broadcast: not sent")

// Options is what NewRunner needs; Queue and one of Sender or Open are required.
type Options struct {
	Queue  Queue
	Sender Sender
	// Open prepares a broadcast for its run, once: it replaces Sender for a
	// product whose broadcasts are more than a Message. A nil Delivery without
	// an error means try again later; a *GoneError ends the broadcast.
	Open func(ctx context.Context, bc Broadcast) (Delivery, error)
	// Moved is told, at most every MovedEvery and whenever a run stops, so a
	// product can redraw its progress message.
	Moved      func(ctx context.Context, id int64)
	MovedEvery time.Duration
	// Enabled says the owner has broadcasting on; nil means always. While off
	// nothing is sent and nothing is lost.
	Enabled func(ctx context.Context) bool
	// Blocked records a customer who blocked the bot.
	Blocked func(ctx context.Context, user int64) error
	Pace    time.Duration
	Now     func() time.Time
	// Sleep waits d or until ctx ends.
	Sleep func(ctx context.Context, d time.Duration)
	Log   *slog.Logger
}

// Runner sends the running broadcast of one instance.
type Runner struct {
	o    Options
	wake chan struct{}
}

// NewRunner fills the defaults.
func NewRunner(o Options) (*Runner, error) {
	if o.Queue == nil || (o.Sender == nil && o.Open == nil) {
		return nil, errors.New("broadcast: a queue and a sender are required")
	}
	if o.Open == nil {
		o.Open = plain(o.Sender)
	}
	if o.Moved == nil {
		o.Moved = func(context.Context, int64) {}
	}
	if o.MovedEvery <= 0 {
		o.MovedEvery = 3 * time.Second
	}
	if o.Enabled == nil {
		o.Enabled = func(context.Context) bool { return true }
	}
	if o.Blocked == nil {
		o.Blocked = func(context.Context, int64) error { return nil }
	}
	if o.Pace <= 0 {
		o.Pace = DefaultPace
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Sleep == nil {
		o.Sleep = sleep
	}
	if o.Log == nil {
		o.Log = slog.Default()
	}
	return &Runner{o: o, wake: make(chan struct{}, 1)}, nil
}

func sleep(ctx context.Context, d time.Duration) {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
	case <-t.C:
	}
}

// Wake makes Run look for work now.
func (r *Runner) Wake() {
	select {
	case r.wake <- struct{}{}:
	default:
	}
}

// Run sends until ctx ends.
func (r *Runner) Run(ctx context.Context) {
	t := time.NewTicker(pollEvery)
	defer t.Stop()
	for {
		if err := r.Drive(ctx); err != nil && ctx.Err() == nil {
			r.o.Log.Warn("broadcast interrupted", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-r.wake:
		case <-t.C:
		}
	}
}

// plain delivers a broadcast's Message through a Sender.
func plain(sender Sender) func(context.Context, Broadcast) (Delivery, error) {
	return func(_ context.Context, bc Broadcast) (Delivery, error) {
		return func(ctx context.Context, chat int64) error {
			send, cancel := context.WithTimeout(context.WithoutCancel(ctx), sendTimeout)
			defer cancel()
			return sender.Send(send, chat, bc.Message)
		}, nil
	}
}

// Drive sends the running broadcast, if any, until it is finished, paused,
// cancelled or ctx ends.
func (r *Runner) Drive(ctx context.Context) error {
	if !r.o.Enabled(ctx) {
		return nil
	}
	bc, ok, err := r.o.Queue.Running(ctx)
	if err != nil || !ok {
		return err
	}
	if n, err := r.o.Queue.Recover(ctx, bc.ID); err != nil {
		return err
	} else if n > 0 {
		r.o.Log.Warn("broadcast: unsettled sends are not repeated", "id", bc.ID, "count", n)
	}
	send, err := r.o.Open(ctx, bc)
	var gone *GoneError
	if errors.As(err, &gone) {
		return r.fail(ctx, bc.ID, gone.Reason)
	}
	if err != nil || send == nil {
		return err
	}
	if bc.WaitUntil != nil {
		r.pause(ctx, bc.WaitUntil.Sub(r.o.Now()))
	}
	return r.loop(ctx, bc.ID, send)
}

func (r *Runner) fail(ctx context.Context, id int64, reason string) error {
	r.o.Log.Warn("broadcast failed", "id", id, "reason", reason)
	err := r.o.Queue.Fail(ctx, id, reason)
	r.o.Moved(ctx, id)
	return err
}

// loop takes one person after another until there is nobody or it must stop.
func (r *Runner) loop(ctx context.Context, id int64, send Delivery) error {
	var moved time.Time
	unclear := 0
	for ctx.Err() == nil && r.o.Enabled(ctx) {
		user, ok, err := r.o.Queue.Claim(ctx, id)
		if err != nil {
			return err
		}
		if !ok {
			err := r.o.Queue.Finish(ctx, id)
			r.o.Moved(ctx, id)
			return err
		}
		if unclear, err = r.one(ctx, id, send, user, unclear); err != nil {
			var gone *GoneError
			if errors.As(err, &gone) {
				return r.fail(context.WithoutCancel(ctx), id, gone.Reason)
			}
			return err
		}
		if now := r.o.Now(); now.Sub(moved) >= r.o.MovedEvery {
			moved = now
			r.o.Moved(ctx, id)
		}
	}
	return nil
}

func (r *Runner) pause(ctx context.Context, d time.Duration) {
	if d > 0 {
		r.o.Sleep(ctx, d)
	}
}

// one sends to a claimed person and records what happened. It returns how many
// unclear answers there have been in a row.
func (r *Runner) one(ctx context.Context, id int64, send Delivery, user int64, unclear int) (int, error) {
	start := r.o.Now()
	err := send(ctx, user)
	// the answer is recorded even when the process is stopping
	write, done := context.WithTimeout(context.WithoutCancel(ctx), writeWait)
	defer done()
	var gone *GoneError
	if errors.As(err, &gone) {
		return unclear, err
	}
	verdict := classify(err)
	if errors.Is(err, ErrNotSent) {
		return unclear, r.o.Queue.Release(write, id, user, r.o.Now())
	}
	switch verdict.kind {
	case retry:
		wait := verdict.after + retrySlack
		if err := r.o.Queue.Release(write, id, user, r.o.Now().Add(wait)); err != nil {
			return unclear, err
		}
		r.pause(ctx, wait)
		return unclear, nil
	case denied:
		if err := r.o.Queue.Release(write, id, user, r.o.Now()); err != nil {
			return unclear, err
		}
		return unclear, r.o.Queue.Halt(write, id, reasonDenied)
	}
	if verdict.state == Blocked {
		if err := r.o.Blocked(write, user); err != nil {
			r.o.Log.Warn("broadcast: blocked customer not marked", "user", user, "err", err)
		}
	}
	if err := r.o.Queue.Settle(write, id, user, verdict.state); err != nil {
		return unclear, err
	}
	if verdict.state != Unknown {
		unclear = 0
	} else if unclear++; unclear >= maxUnclear {
		return 0, r.o.Queue.Halt(write, id, reasonDown)
	}
	r.pause(ctx, r.o.Pace-r.o.Now().Sub(start))
	return unclear, nil
}
