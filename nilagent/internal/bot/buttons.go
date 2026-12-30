package bot

import (
	"context"
	"strconv"
	"time"

	"github.com/mrjvadi/platform-sdk-go/botkit"
	"github.com/mrjvadi/platform-sdk-go/tg"
	"github.com/mrjvadi/products/kit/lang"

	"github.com/mrjvadi/products/kit/bottext"
)

// Arrangement is what an operator arranged in the panel (products/kit/botbuttons).
type Arrangement interface {
	Arrange(ctx context.Context, screen string, rows [][]tg.InlineKeyboardButton) [][]tg.InlineKeyboardButton
	// Press sends the message of an operator's own button.
	Press(ctx context.Context, data string, v bottext.Values, send func(html string) error) error
}

// keys is the keyboard of a fixed screen as it leaves: what the code built,
// arranged. The buttons under answers never pass through here.
func (b *Bot) keys(ctx context.Context, v visit, screen string, kb *botkit.Kb) *tg.InlineKeyboardMarkup {
	m := kb.Markup()
	if m == nil || b.c.Buttons == nil {
		return m
	}
	rows := b.c.Buttons.Arrange(lang.With(ctx, screenLang(v.set, v.person)), screen, m.InlineKeyboard)
	return &tg.InlineKeyboardMarkup{InlineKeyboard: rows}
}

// ownPress answers an operator's own button that sends a message.
func (b *Bot) ownPress(ctx context.Context, v visit, q *tg.CallbackQuery) error {
	if b.c.Buttons == nil {
		return nil
	}
	now := b.c.Now().In(b.c.Zone)
	values := bottext.Values{"user_id": strconv.FormatInt(v.user.ID, 10), "bot_name": b.identity().Username,
		"first_name": q.From.FirstName, "username": "", "date": now.Format(time.DateOnly), "time": now.Format("15:04")}
	if q.From.Username != "" {
		values["username"] = "@" + q.From.Username
	}
	err := b.c.Buttons.Press(lang.With(ctx, screenLang(v.set, v.person)), q.Data, values, func(html string) error {
		_, err := b.send(ctx, v.chat, html, nil)
		return err
	})
	if err != nil {
		return b.line(ctx, v, v.words.T("run.expired"))
	}
	return nil
}
