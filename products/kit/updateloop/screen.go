package updateloop

import (
	"context"
	"errors"
	"log/slog"
	"strings"

	"github.com/mrjvadi/platform-sdk-go/tg"
)

// Command is the word of a "/word" or "/word@bot arg" message, lower-cased;
// "" for any other text.
func Command(text string) string {
	first, _, _ := strings.Cut(strings.TrimSpace(text), " ")
	word, ok := strings.CutPrefix(first, "/")
	if !ok {
		return ""
	}
	word, _, _ = strings.Cut(word, "@")
	return strings.ToLower(word)
}

// Screens is the part of the Bot API Show needs; *tg.Client implements it.
type Screens interface {
	SendMessage(ctx context.Context, chatID int64, text string, kb *tg.InlineKeyboardMarkup) (tg.Message, error)
	EditMessageText(ctx context.Context, chatID, messageID int64, text string, kb *tg.InlineKeyboardMarkup) error
}

// Show sends a screen, or edits the message edit (0: none); a message too old
// to edit is replaced by a new one. log may be nil.
func Show(ctx context.Context, t Screens, log *slog.Logger, chat, edit int64, text string, kb *tg.InlineKeyboardMarkup) {
	if edit != 0 {
		err := t.EditMessageText(ctx, chat, edit, text, kb)
		if err == nil {
			return
		}
		var api *tg.APIError
		if errors.As(err, &api) && strings.Contains(api.Description, "not modified") {
			return
		}
	}
	if _, err := t.SendMessage(ctx, chat, text, kb); err != nil {
		if log == nil {
			log = slog.Default()
		}
		log.Info("send", "chat", chat, "err", err)
	}
}
