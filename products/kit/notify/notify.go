// Package notify sends private messages to the people who run a bot (its
// admins), for notices the owner must see: a lost right, an ad that ended.
package notify

import (
	"context"
	"log/slog"

	"github.com/mrjvadi/platform-sdk-go/tg"
)

// Sender is the one Bot API call a Notifier needs; *tg.Client implements it.
type Sender interface {
	SendMessage(ctx context.Context, chatID int64, text string, kb *tg.InlineKeyboardMarkup) (tg.Message, error)
}

// Notifier sends private messages.
type Notifier struct {
	tg  Sender
	log *slog.Logger
}

// New builds a Notifier on the Bot API; log may be nil.
func New(t Sender, log *slog.Logger) *Notifier {
	if log == nil {
		log = slog.Default()
	}
	return &Notifier{tg: t, log: log}
}

// Notify sends text to userID. A person who blocked the bot cannot be told;
// that is logged, never retried, and never blocks the caller's own job.
func (n *Notifier) Notify(ctx context.Context, userID int64, text string) {
	if _, err := n.tg.SendMessage(ctx, userID, text, nil); err != nil {
		n.log.Info("notice not delivered", "user", userID, "err", err)
	}
}
