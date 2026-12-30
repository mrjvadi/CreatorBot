package deliver

import (
	"context"
	"strings"

	"github.com/mrjvadi/platform-sdk-go/botkit"
	"github.com/mrjvadi/platform-sdk-go/tg"
)

// Telegram writes through a bot.
type Telegram struct{ Sender *botkit.Sender }

// Send sends a message and returns its id.
func (t Telegram) Send(ctx context.Context, chat int64, html string, kb *tg.InlineKeyboardMarkup) (int64, error) {
	m, err := t.Sender.Send(ctx, chat, html, kb)
	return m.MessageID, err
}

// Edit replaces a message's text.
func (t Telegram) Edit(ctx context.Context, chat, message int64, html string, kb *tg.InlineKeyboardMarkup) error {
	err := t.Sender.Edit(ctx, chat, message, html, kb)
	switch {
	case err == nil, strings.Contains(err.Error(), "message is not modified"):
		return nil
	case strings.Contains(err.Error(), "message to edit not found"), strings.Contains(err.Error(), "can't be edited"):
		return ErrGone
	}
	return err
}
