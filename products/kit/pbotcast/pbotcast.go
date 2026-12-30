// Package pbotcast lets a platform bot send the broadcasts platformbots keeps:
// kit's Runner over a queue that is two NATS subjects. The bot holds the token
// and sends; the service holds the queue and the counts.
package pbotcast

import (
	"context"
	"log/slog"
	"sync/atomic"
	"time"

	pbotv1 "github.com/mrjvadi/platform-contracts/pbot/v1"
	"github.com/mrjvadi/platform-sdk-go/natsx"
	"github.com/mrjvadi/platform-sdk-go/servicekey"
	"github.com/mrjvadi/platform-sdk-go/tg"

	"github.com/mrjvadi/products/kit/broadcast"
)

// Calls are the two questions a bot asks.
type Calls struct {
	Claim  func(context.Context, pbotv1.BroadcastClaim) (pbotv1.BroadcastClaimReply, error)
	Settle func(context.Context, pbotv1.BroadcastSettle) (pbotv1.BroadcastSettleReply, error)
}

// NATS is the calls of one bot; secret is its SERVICE_HMAC_SECRET.
func NATS(conn *natsx.Conn, bot, secret string) Calls {
	id := pbotv1.Service(bot)
	caller := pbotv1.Caller{ServiceID: id, ServiceKey: servicekey.Derive(secret, id)}
	return Calls{
		Claim: func(ctx context.Context, q pbotv1.BroadcastClaim) (pbotv1.BroadcastClaimReply, error) {
			q.Caller = caller
			return natsx.Request[pbotv1.BroadcastClaim, pbotv1.BroadcastClaimReply](ctx, conn, pbotv1.SubjBroadcastClaim(bot), q)
		},
		Settle: func(ctx context.Context, q pbotv1.BroadcastSettle) (pbotv1.BroadcastSettleReply, error) {
			q.Caller = caller
			return natsx.Request[pbotv1.BroadcastSettle, pbotv1.BroadcastSettleReply](ctx, conn, pbotv1.SubjBroadcastSettle(bot), q)
		},
	}
}

const (
	callTimeout = 3 * time.Second
	// A report is safe to repeat: it applies only to the person still claimed.
	settleTries = 3
	settlePause = 200 * time.Millisecond
)

// Telegram is what sending a text needs; *tg.Client is one.
type Telegram interface {
	broadcast.TextClient
	broadcast.OptionClient
}

var _ Telegram = (*tg.Client)(nil)

// Start runs the send loop of a bot until ctx ends; enabled is its broadcast
// switch. wait returns once the person being sent to is written down: call it
// before closing the connection.
func Start(ctx context.Context, calls Calls, api Telegram, enabled func() bool, log *slog.Logger) (wait func(), err error) {
	send := broadcast.Telegram{Client: api, Options: api, Log: log}
	runner, err := broadcast.NewRunner(Options(NewQueue(calls, log), send, enabled, log))
	if err != nil {
		return nil, err
	}
	done := make(chan struct{})
	go func() { defer close(done); runner.Run(ctx) }()
	return func() { <-done }, nil
}

// Queue is platformbots as broadcast.Runner reads it.
type Queue struct {
	calls Calls
	log   *slog.Logger
	away  atomic.Bool // the service did not answer, and that was said
}

var _ broadcast.Queue = (*Queue)(nil)

// NewQueue builds a queue over the calls.
func NewQueue(calls Calls, log *slog.Logger) *Queue {
	if log == nil {
		log = slog.Default()
	}
	return &Queue{calls: calls, log: log}
}

// Options is a Runner's set-up for a platform bot: enabled is the bot's
// broadcast switch and send delivers a text.
func Options(q *Queue, send broadcast.Telegram, enabled func() bool, log *slog.Logger) broadcast.Options {
	return broadcast.Options{
		Queue: q, Log: log,
		Enabled: func(context.Context) bool { return enabled() },
		Open: func(ctx context.Context, b broadcast.Broadcast) (broadcast.Delivery, error) {
			return send.Open(ctx, broadcast.Post{ID: b.ID, Kind: broadcast.KindText, Text: b.Text,
				ButtonTitle: b.ButtonTitle, ButtonURL: b.ButtonURL})
		},
	}
}

// claim waits for its answer even when the bot is stopping: a claim left
// unheard would count one person as unknown.
func (q *Queue) claim(ctx context.Context, c pbotv1.BroadcastClaim) (pbotv1.BroadcastClaimReply, error) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), callTimeout)
	defer cancel()
	return q.calls.Claim(ctx, c)
}

func (q *Queue) settle(ctx context.Context, s pbotv1.BroadcastSettle) error {
	var err error
	for try := range settleTries {
		if try > 0 {
			select {
			case <-ctx.Done():
				return err
			case <-time.After(settlePause):
			}
		}
		call, cancel := context.WithTimeout(ctx, callTimeout)
		_, err = q.calls.Settle(call, s)
		cancel()
		if err == nil {
			return nil
		}
	}
	return err
}

// Running is the broadcast to send now. A service that is not there is not an
// error: it is asked again, and said once.
func (q *Queue) Running(ctx context.Context) (broadcast.Broadcast, bool, error) {
	r, err := q.claim(ctx, pbotv1.BroadcastClaim{Op: pbotv1.OpRunning})
	if err != nil {
		if ctx.Err() == nil && q.away.CompareAndSwap(false, true) {
			q.log.Warn("broadcast: platformbots cannot be reached; asking again", "err", err)
		}
		return broadcast.Broadcast{}, false, nil
	}
	if q.away.CompareAndSwap(true, false) {
		q.log.Warn("broadcast: platformbots answers again")
	}
	if !r.Found {
		return broadcast.Broadcast{}, false, nil
	}
	return broadcast.Broadcast{ID: r.ID, Status: broadcast.Running, WaitUntil: r.WaitUntil,
		Message: broadcast.Message{Text: r.Text, ButtonTitle: r.ButtonTitle, ButtonURL: r.ButtonURL}}, true, nil
}

// Recover turns claims nobody settled into unknown.
func (q *Queue) Recover(ctx context.Context, id int64) (int, error) {
	r, err := q.claim(ctx, pbotv1.BroadcastClaim{Op: pbotv1.OpRecover, ID: id})
	return r.Recovered, err
}

// Claim takes the next person. It is never repeated: a lost answer leaves a
// claim that the next Recover counts as unknown.
func (q *Queue) Claim(ctx context.Context, id int64) (int64, bool, error) {
	r, err := q.claim(ctx, pbotv1.BroadcastClaim{Op: pbotv1.OpClaim, ID: id})
	return r.User, r.Found, err
}

// Settle records what became of a claimed person.
func (q *Queue) Settle(ctx context.Context, id, user int64, to broadcast.State) error {
	return q.settle(ctx, pbotv1.BroadcastSettle{Op: pbotv1.OpSettle, ID: id, User: user, State: string(to)})
}

// Release puts a claimed person back.
func (q *Queue) Release(ctx context.Context, id, user int64, until time.Time) error {
	return q.settle(ctx, pbotv1.BroadcastSettle{Op: pbotv1.OpRelease, ID: id, User: user, Until: until})
}

// Finish marks a running broadcast with nobody left as done.
func (q *Queue) Finish(ctx context.Context, id int64) error {
	return q.settle(ctx, pbotv1.BroadcastSettle{Op: pbotv1.OpFinish, ID: id})
}

// Halt pauses a running broadcast and says why.
func (q *Queue) Halt(ctx context.Context, id int64, reason string) error {
	return q.settle(ctx, pbotv1.BroadcastSettle{Op: pbotv1.OpHalt, ID: id, Reason: reason})
}

// Fail ends a broadcast that can never be sent.
func (q *Queue) Fail(ctx context.Context, id int64, reason string) error {
	return q.settle(ctx, pbotv1.BroadcastSettle{Op: pbotv1.OpFail, ID: id, Reason: reason})
}
