package botcopy

import (
	"context"
	"log/slog"
	"strings"

	"github.com/mrjvadi/platform-sdk-go/tg"

	"github.com/mrjvadi/products/kit/bottext"
)

// Telegram is what answering an owner's button needs.
type Telegram interface {
	SendMessage(ctx context.Context, chat int64, text string, keyboard *tg.InlineKeyboardMarkup) (tg.Message, error)
	AnswerCallbackQuery(ctx context.Context, id, text string, alert bool) error
}

// Said answers q, a press under one of the bot's messages, when it is an owner's
// own button in a bot that has no screen for one to open, only messages to say.
// Anyone may press it. It reports whether q was one.
func (c *Copy) Said(ctx context.Context, t Telegram, log *slog.Logger, q *tg.CallbackQuery) bool {
	if !strings.HasPrefix(q.Data, bottext.CallbackPrefix) {
		return false
	}
	ctx = WithPerson(ctx, q.From.FirstName, q.From.Username)
	chat := q.Message.Chat.ID
	_, err := c.Pressed(ctx, chat, q.Data, func(string) {}, func(html string) error {
		_, err := t.SendMessage(ctx, chat, html, nil)
		return err
	})
	if err != nil {
		log.Info("own message not sent", "user", q.From.ID, "err", err)
	}
	if err := t.AnswerCallbackQuery(ctx, q.ID, "", false); err != nil {
		log.Debug("answerCallbackQuery", "err", err)
	}
	return true
}
