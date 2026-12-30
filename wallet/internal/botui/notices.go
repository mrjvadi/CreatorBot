package botui

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	walletv1 "github.com/mrjvadi/platform-contracts/wallet/v1"
	"github.com/mrjvadi/platform-sdk-go/botkit"
	"github.com/mrjvadi/platform-sdk-go/tg"
)

// Messenger is the part of botkit.Sender the notifier needs.
type Messenger interface {
	SendScreen(ctx context.Context, chatID int64, screen botkit.Screen, markup any) (tg.Message, error)
}

// Notifier tells users what happened to their withdrawals and refunds. walletd holds no
// Telegram token, so it keeps an outbox; this loop claims from it, sends and
// acknowledges. It runs beside the update poller and shares nothing with it:
// whatever happens here, including a panic, never touches the update loop.
//
// Delivery is at-least-once. If the process dies between a successful send and
// the ack, the lease runs out and the message is sent again. A user may
// rarely see one twice; they never miss one.
type Notifier struct {
	BE   Backend
	Out  Messenger
	Log  *slog.Logger
	Wait time.Duration // between polls when the outbox is empty (default 15s)
	Pace time.Duration // between two sends, to stay under Telegram's limits (default 50ms)
	Take int           // notices per claim (default 10)
}

func (n *Notifier) wait() time.Duration {
	if n.Wait > 0 {
		return n.Wait
	}
	return 15 * time.Second
}

func (n *Notifier) pace() time.Duration {
	if n.Pace > 0 {
		return n.Pace
	}
	return 50 * time.Millisecond
}

func (n *Notifier) take() int {
	if n.Take > 0 {
		return n.Take
	}
	return 10
}

// Run loops until ctx is cancelled, then returns. A notice being sent when
// shutdown arrives is finished and acknowledged first.
func (n *Notifier) Run(ctx context.Context) {
	for ctx.Err() == nil {
		full := n.safeOnce(ctx)
		d := n.wait()
		if full {
			d = n.pace() // a full batch means there is probably more
		}
		if !sleepCtx(ctx, d) {
			return
		}
	}
}

func sleepCtx(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return true
	case <-ctx.Done():
		return false
	}
}

func (n *Notifier) safeOnce(ctx context.Context) (full bool) {
	defer func() {
		if r := recover(); r != nil {
			n.Log.Error("notice loop panicked; continuing", "panic", fmt.Sprint(r))
			full = false
		}
	}()
	return n.Once(ctx) >= n.take()
}

// Once claims one batch and delivers it, returning how many were claimed.
func (n *Notifier) Once(ctx context.Context) int {
	reply, err := n.BE.NoticesClaim(ctx, n.take())
	if err != nil {
		if ctx.Err() == nil {
			n.Log.Warn("claiming notices failed", "err", err)
		}
		return 0
	}
	for i, it := range reply.Items {
		if ctx.Err() != nil {
			// Shutting down: leave the rest leased; their leases expire and
			// the next process takes them.
			return len(reply.Items)
		}
		n.deliver(ctx, it)
		if i < len(reply.Items)-1 {
			sleepCtx(ctx, n.pace())
		}
	}
	return len(reply.Items)
}

func (n *Notifier) deliver(ctx context.Context, it walletv1.Notice) {
	screen, ok := NoticeScreen(it)
	outcome := walletv1.OutcomeDelivered
	if !ok {
		n.Log.Error("unknown notice kind; giving up on it", "notice", it.ID, "kind", it.Kind)
		outcome = walletv1.OutcomeDead
	} else if _, err := n.Out.SendScreen(ctx, it.TelegramID, screen, noticeKb(it)); err != nil {
		outcome = classifySend(err)
		n.Log.Warn("notice not delivered", "notice", it.ID, "outcome", outcome, "attempt", it.Attempts, "err", err)
	}
	// Ack even when shutdown has begun: a message that left must be marked.
	actx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if _, err := n.BE.NoticeAck(actx, it.ID, outcome); err != nil {
		// The lease will expire and the notice come back: at-least-once.
		n.Log.Warn("acknowledging a notice failed; it will be offered again", "notice", it.ID, "err", err)
	}
}

// classifySend: a user who blocked the bot (403) or whose chat is gone
// (400 chat not found) can never be reached: dead. Everything else (network,
// 429, 5xx, a timeout) is worth another try.
func classifySend(err error) string {
	var ae *tg.APIError
	if errors.As(err, &ae) && ae.IsBlocked() {
		return walletv1.OutcomeDead
	}
	return walletv1.OutcomeRetry
}
