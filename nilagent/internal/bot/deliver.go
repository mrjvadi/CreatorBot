package bot

import (
	"bytes"
	"context"
	"strings"

	"github.com/mrjvadi/platform-sdk-go/botkit"
	"github.com/mrjvadi/platform-sdk-go/tg"

	"github.com/mrjvadi/nilagent/internal/agent"
	"github.com/mrjvadi/nilagent/internal/format"
	"github.com/mrjvadi/nilagent/internal/tools"
)

// tell sends a line and logs a failure to.
func (b *Bot) tell(ctx context.Context, chat int64, text string) {
	if err := b.say(ctx, chat, text); err != nil {
		b.c.Log.Info("send", "err", err)
	}
}

// replace turns the message msg into this one. When there is none, or Telegram
// refuses the edit, it is sent as a reply and the old one removed. It returns
// the message the words are in.
func (b *Bot) replace(ctx context.Context, v visit, msg int64, html string, kb *tg.InlineKeyboardMarkup) (int64, error) {
	if msg != 0 {
		edit := func() error {
			return b.c.TG.EditMessageOpts(ctx, v.chat, msg, b.safe(html), tg.SendOpts{ParseMode: "HTML", ReplyMarkup: kb, NoLinkPreview: true})
		}
		err := waited(ctx, edit)
		if err == nil {
			return msg, nil
		}
		b.c.Log.Info("edit", "err", err)
		b.remove(ctx, v.chat, msg)
	}
	return b.sendPart(ctx, v, html, kb)
}

func (b *Bot) remove(ctx context.Context, chat, msg int64) {
	if err := b.c.TG.DeleteMessage(ctx, chat, msg); err != nil {
		b.c.Log.Debug("delete", "err", err)
	}
}

// waited calls send, and once more after the wait Telegram asks for.
func waited(ctx context.Context, send func() error) error {
	err := send()
	if wait, ok := retryAfter(err); ok {
		if !sleep(ctx, wait) {
			return ctx.Err()
		}
		err = send()
	}
	return err
}

// ending puts a line in place of the answer that did not come.
func (b *Bot) ending(ctx context.Context, v visit, msg int64, words string, kb *tg.InlineKeyboardMarkup) {
	if _, err := b.replace(ctx, v, msg, escape(v.words.T(words)), kb); err != nil {
		b.c.Log.Info("send", "err", err)
	}
}

func (b *Bot) offerRetry(ctx context.Context, v visit, r request, msg int64, words string) {
	b.memo.change(v.talk(), b.c.Now(), func(k *kept) { k.failed = &r })
	b.ending(ctx, v, msg, words, b.keys(ctx, v, "retry", botkit.NewKb().Row(botkit.BtnPrimary(v.words.T("button.retry"), "retry"))))
}

// deliver writes the answer into the message msg (0: a new reply), and sends
// what comes with it. In a group the answer is one message.
func (b *Bot) deliver(ctx context.Context, v visit, msg int64, res agent.Result) {
	for _, photo := range res.Photos {
		if _, err := b.c.TG.SendPhotoBytes(ctx, v.chat, "page.jpg", photo, ""); err != nil {
			b.c.Log.Info("sendPhoto", "err", err)
		}
	}
	for _, chart := range res.Out.Charts {
		if _, err := b.c.TG.SendFileOpts(ctx, v.chat, "photo", chart, "", tg.SendOpts{}); err != nil {
			b.c.Log.Info("sendPhoto", "err", err)
		}
	}
	ctx = emojiChoice(ctx, v)
	shown := b.visible(v, res)
	id, data := b.recordAnswer(ctx, v, res, shown)
	sent := b.render(ctx, v, msg, shown, b.keyboard(v, id, data, false))
	if id != 0 && sent != 0 {
		if err := b.c.Store.AnswerSent(ctx, id, sent); err != nil {
			b.c.Log.Warn("answer not recorded", "err", err)
		}
	}
	b.extras(ctx, v, res.Out)
	if err := b.c.Store.Answered(ctx, v.user.ID); err != nil {
		b.c.Log.Warn("answer not counted", "err", err)
	}
}

// rich writes the answer as a rich message, for what has a table or code; false
// when the plain form is to be used instead.
func (b *Bot) rich(ctx context.Context, v visit, msg int64, page format.Page, rtl bool, kb *tg.InlineKeyboardMarkup) (int64, bool) {
	if !v.set.Features.RichAnswers || !page.NeedsRich() {
		return 0, false
	}
	html, fits := page.Rich()
	// The plain form says it was withheld.
	if !fits || b.c.Leaks.Leaks(html) {
		return 0, false
	}
	at := msg
	err := waited(ctx, func() error {
		if msg != 0 {
			return b.c.TG.EditMessageRich(ctx, v.chat, msg, html, rtl, kb)
		}
		m, err := b.c.TG.SendRichReply(ctx, v.chat, v.reply, html, rtl, kb)
		at = m.MessageID
		return err
	})
	if err != nil {
		b.c.Log.Info("rich answer", "err", err)
		// An edit can be tried again in the plain form; a new message might arrive twice.
		return 0, msg == 0 && !botkit.Refused(err)
	}
	return at, true
}

func (b *Bot) plain(ctx context.Context, v visit, msg int64, page format.Page, kb *tg.InlineKeyboardMarkup) int64 {
	parts := page.Plain(botkit.MaxMessage)
	if v.group != nil && len(parts) > 0 {
		parts = parts[:1]
	}
	var sent int64
	for i, part := range parts {
		var last *tg.InlineKeyboardMarkup
		if i == len(parts)-1 {
			last = kb
		}
		var id int64
		var err error
		if i == 0 {
			id, err = b.replace(ctx, v, msg, part, last)
		} else {
			id, err = b.sendPart(ctx, v, part, last)
		}
		if err != nil {
			b.c.Log.Info("send", "err", err)
			return sent
		}
		sent = id
	}
	return sent
}

// extras are the audio and the poll that come after the words.
func (b *Bot) extras(ctx context.Context, v visit, out tools.Outputs) {
	for _, audio := range out.Audio {
		if _, err := b.c.TG.SendUpload(ctx, v.chat, tg.Upload{Kind: "voice", Name: "voice.ogg", Content: bytes.NewReader(audio)}); err != nil {
			b.c.Log.Info("sendVoice", "err", err)
		}
	}
	if p := out.Poll; p != nil && !b.c.Leaks.Leaks(p.Question+" "+strings.Join(p.Options, " ")) {
		if err := b.c.TG.SendPoll(ctx, v.chat, p.Question, p.Options); err != nil {
			b.c.Log.Info("sendPoll", "err", err)
		}
	}
}

// sendPart sends one piece, waiting as Telegram asks; a piece it will not read
// as HTML goes as plain text rather than not at all.
func (b *Bot) sendPart(ctx context.Context, v visit, html string, kb *tg.InlineKeyboardMarkup) (int64, error) {
	var m tg.Message
	err := waited(ctx, func() error {
		var err error
		m, err = b.sendReply(ctx, v, html, kb)
		return err
	})
	if badRequest(err) {
		m, err = b.c.TG.SendMessageOpts(ctx, v.chat, b.safe(html), tg.SendOpts{NoLinkPreview: true})
	}
	return m.MessageID, err
}
