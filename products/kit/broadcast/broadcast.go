// Package broadcast sends one message to many users of a bot, safely.
//
// One engine (Runner) paces the sends, records each person before Telegram is
// called so no restart, second process or retry reaches them twice, waits out
// a 429, marks who blocked the bot and stops when Telegram is unreachable. A
// send whose outcome is unclear is never repeated.
//
// The broadcasts are a Feed: the recipients are read behind a cursor as the run
// goes (FeedSchema), with drafts, copy and forward of an admin's message, pin,
// auto-delete, delete-now, pause and the panel routes (Panel). A bot with named
// audiences sets FeedConfig.Segmented.
//
// A bot adopts the Feed with a users table, the two tables of FeedSchema in its
// migration and a bot client (*tg.Client):
//
//	feed := broadcast.NewFeed(broadcast.FeedConfig{DB: pool,
//		Recipients: `select telegram_id from users where not blocked`,
//		Invalid: store.ErrInvalid, NotFound: store.ErrNotFound})
//	send := broadcast.Telegram{Client: bot, Options: bot, Copier: bot, Pinner: bot,
//		Record: func(ctx context.Context, p broadcast.Post, chat, msg int64) {
//			_ = feed.RecordBroadcastMessage(ctx, p.ID, chat, msg, p.AutoDeleteAfter)
//		}}
//	runner, err := broadcast.NewRunner(broadcast.Options{Queue: feed.Queue(), Blocked: markBlocked,
//		Enabled: func(ctx context.Context) bool { return switches.On(ctx, "broadcast") },
//		Open: func(ctx context.Context, b broadcast.Broadcast) (broadcast.Delivery, error) {
//			post, err := feed.Broadcast(ctx, b.ID)
//			if err != nil {
//				return nil, err
//			}
//			return send.Open(ctx, post)
//		}})
//	go runner.Run(ctx)
//	go deletes every few seconds: broadcast.Sweeper{Store: feed, Delete: bot.DeleteMessage}.Sweep(ctx)
//	broadcast.Panel{Store: feed, ...}.Routes(mux) // the routes webkit's broadcast page reads
package broadcast

import (
	"errors"
	"strings"
	"time"
	"unicode/utf8"
)

// Status of a broadcast.
type Status string

// Paused and running broadcasts can still send; done and cancelled never do.
const (
	Running   Status = "running"
	Paused    Status = "paused"
	Done      Status = "done"
	Cancelled Status = "cancelled"
)

// State of one recipient.
type State string

// Sending is a claim: it becomes unknown if nobody settles it.
const (
	Pending State = "pending"
	Sending State = "sending"
	Sent    State = "sent"
	Failed  State = "failed"
	Blocked State = "blocked"
	Unknown State = "unknown"
)

// Limits of a message.
const (
	MaxText   = 4000
	MaxButton = 64
	MaxURL    = 512
)

var (
	// ErrInvalid is a message that cannot be sent.
	ErrInvalid = errors.New("broadcast: invalid message")
	// ErrBusy means another broadcast of this instance is running.
	ErrBusy = errors.New("broadcast: another broadcast is running")
	// ErrNobody means the audience is empty.
	ErrNobody = errors.New("broadcast: nobody to send to")
	// ErrState means the broadcast cannot do that now.
	ErrState = errors.New("broadcast: not possible in its current state")
	// ErrNotFound means no such broadcast in this instance.
	ErrNotFound = errors.New("broadcast: not found")
)

// Message is plain text with at most one link button.
type Message struct {
	Text        string
	ButtonTitle string
	ButtonURL   string
}

// Check refuses what Telegram or a customer would not take.
func (m Message) Check() error {
	switch {
	case strings.TrimSpace(m.Text) == "" || utf8.RuneCountInString(m.Text) > MaxText:
		return ErrInvalid
	case (m.ButtonTitle == "") != (m.ButtonURL == ""):
		return ErrInvalid
	case m.ButtonURL == "":
		return nil
	case utf8.RuneCountInString(m.ButtonTitle) > MaxButton || len(m.ButtonURL) > MaxURL:
		return ErrInvalid
	case !strings.HasPrefix(m.ButtonURL, "https://") && !strings.HasPrefix(m.ButtonURL, "tg://"):
		return ErrInvalid
	}
	return nil
}

// Broadcast is what a Runner is sending.
type Broadcast struct {
	ID int64
	// Message is what a Sender delivers; a Feed leaves it empty and prepares
	// the post itself (Options.Open).
	Message
	Status    Status
	WaitUntil *time.Time
}
