package groupbot

import (
	"context"

	"github.com/mrjvadi/platform-sdk-go/botkit"
	"github.com/mrjvadi/platform-sdk-go/tg"
)

// Telegram is the Chat of a real bot.
type Telegram struct{ Sender *botkit.Sender }

// Send answers a message.
func (t Telegram) Send(ctx context.Context, chat, replyTo int64, html string, kb *tg.InlineKeyboardMarkup) error {
	parts := botkit.Split(html, botkit.MaxMessage)
	for i, part := range parts {
		o := tg.SendOpts{ParseMode: "HTML", ReplyTo: replyTo}
		if i == len(parts)-1 && kb != nil && len(kb.InlineKeyboard) > 0 {
			o.Markup = kb
		}
		if _, err := t.Sender.API.SendMessageOpts(ctx, chat, part, o); err != nil {
			return err
		}
	}
	return nil
}

// Edit replaces a message the bot sent.
func (t Telegram) Edit(ctx context.Context, chat, message int64, html string, kb *tg.InlineKeyboardMarkup) error {
	return t.Sender.Edit(ctx, chat, message, html, kb)
}

// Answer closes a button's spinner.
func (t Telegram) Answer(ctx context.Context, callback, text string) error {
	return t.Sender.AnswerCallback(ctx, callback, text, false)
}
