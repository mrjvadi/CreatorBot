package bot

import (
	"context"

	"github.com/mrjvadi/platform-sdk-go/tg"
)

// Every message goes without a link preview: Telegram would fetch the address,
// and an address in an answer is text of others. And every message passes the
// secret filter last.

// safe is text, or the line that replaces it when it carries a secret.
func (b *Bot) safe(text string) string {
	if b.c.Leaks.Leaks(text) {
		b.c.Log.Error("a message carrying a secret was withheld")
		return escape(b.c.Words.Printer("fa").T("answer.withheld"))
	}
	return text
}

// send sends ready HTML, one message.
func (b *Bot) send(ctx context.Context, chat int64, html string, kb *tg.InlineKeyboardMarkup) (tg.Message, error) {
	return b.c.TG.SendMessageOpts(ctx, chat, b.safe(html), tg.SendOpts{ParseMode: "HTML", ReplyMarkup: kb, NoLinkPreview: true})
}

// sendReply sends to a visit's chat, as a reply in a group.
func (b *Bot) sendReply(ctx context.Context, v visit, html string, kb *tg.InlineKeyboardMarkup) (tg.Message, error) {
	o := tg.SendOpts{ParseMode: "HTML", ReplyMarkup: kb, NoLinkPreview: true, ReplyTo: v.reply}
	m, err := b.c.TG.SendMessageOpts(ctx, v.chat, b.safe(html), o)
	// The message answered may be gone by now.
	if o.ReplyTo != 0 && badRequest(err) {
		o.ReplyTo = 0
		return b.c.TG.SendMessageOpts(ctx, v.chat, b.safe(html), o)
	}
	return m, err
}

// say sends one of the bot's own lines.
func (b *Bot) say(ctx context.Context, chat int64, text string) error {
	_, err := b.send(ctx, chat, escape(text), nil)
	return err
}

// line answers a visit with one of the bot's own lines.
func (b *Bot) line(ctx context.Context, v visit, text string) error {
	_, err := b.sendReply(ctx, v, escape(text), nil)
	return err
}

// show sends a screen, or edits the message edit (0: none) into it.
func (b *Bot) show(ctx context.Context, chat, edit int64, html string, kb *tg.InlineKeyboardMarkup) error {
	if edit != 0 {
		return b.sender.EditOrSend(ctx, chat, edit, b.safe(html), kb)
	}
	_, err := b.send(ctx, chat, html, kb)
	return err
}
