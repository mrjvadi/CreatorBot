package emojilib

import (
	"context"
	"slices"

	"github.com/mrjvadi/platform-sdk-go/tg"
)

// Sender is the bot's way of answering; its Telegram client is one.
type Sender interface {
	SendMessage(ctx context.Context, chatID int64, text string, kb *tg.InlineKeyboardMarkup) (tg.Message, error)
}

// Keeps captures an admin's message and says so to them in lang when it
// brought new emoji. The message is then handled as usual, so a failure is
// only logged. The caller has already checked that the sender is an admin;
// a nil library does nothing.
func (l *Library) Keeps(ctx context.Context, to Sender, lang string, m *tg.Message) {
	if l == nil || m == nil || m.From == nil {
		return
	}
	n, err := l.Capture(ctx, m.From.ID, m)
	if err != nil {
		l.Log.Warn("keeping custom emoji", "err", err)
	}
	if n == 0 {
		return
	}
	if _, err := to.SendMessage(ctx, m.Chat.ID, SavedText(lang, n), nil); err != nil {
		l.Log.Info("saying that emoji were kept", "err", err)
	}
}

// Carries reports whether a message holds a custom emoji, so a bot need not
// look up who sent every other message.
func Carries(m *tg.Message) bool {
	return m != nil && slices.ContainsFunc(slices.Concat(m.Entities, m.CaptionEntities),
		func(e tg.MessageEntity) bool { return e.Type == "custom_emoji" })
}
