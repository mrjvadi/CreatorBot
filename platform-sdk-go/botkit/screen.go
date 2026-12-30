package botkit

import (
	"context"
	"errors"
	"net/http"

	"github.com/mrjvadi/platform-sdk-go/tg"
)

// Screen is a message in two forms, such as a page.Page.
type Screen interface {
	HTML() string // for sendMessage; every app shows it
	Rich() string // for sendRichMessage
}

// richOn reports whether the rich form is wanted now.
func (s *Sender) richOn() bool { return s.Rich != nil && s.Rich() }

// refused is Telegram not taking a message as it is written: nothing was sent,
// so the plain form may follow.
func refused(err error) bool {
	var ae *tg.APIError
	return errors.As(err, &ae) && (ae.Code == http.StatusBadRequest || ae.Code == http.StatusNotFound)
}

// SendScreen sends a screen, rich when that is on, and plain when Telegram
// refuses the rich form.
func (s *Sender) SendScreen(ctx context.Context, chatID int64, sc Screen, markup any) (tg.Message, error) {
	markup = s.markup(ctx, markup)
	if s.richOn() {
		var m tg.Message
		err := s.with429(ctx, func() error {
			var e error
			m, e = s.API.SendRichMessage(ctx, chatID, sc.Rich(), true, markupOrNil(markup))
			return e
		})
		if !refused(err) {
			return m, err
		}
	}
	return s.Send(ctx, chatID, sc.HTML(), markup)
}

// EditOrSendScreen is EditOrSend for a screen.
func (s *Sender) EditOrSendScreen(ctx context.Context, chatID, msgID int64, sc Screen, markup any) error {
	m := s.markup(ctx, markup)
	kb, inline := m.(*tg.InlineKeyboardMarkup)
	if !s.richOn() {
		return s.EditOrSend(ctx, chatID, msgID, sc.HTML(), m)
	}
	if msgID == 0 || m != nil && !inline {
		_, err := s.SendScreen(ctx, chatID, sc, m)
		return err
	}
	err := s.with429(ctx, func() error { return s.API.EditMessageRich(ctx, chatID, msgID, sc.Rich(), true, kb) })
	switch {
	case err == nil, editIsHarmless(err):
		return nil
	case editMustResend(err):
		_, err = s.SendScreen(ctx, chatID, sc, m)
		return err
	case refused(err):
		return s.EditOrSend(ctx, chatID, msgID, sc.HTML(), m)
	}
	return err
}

// ReplyScreen sends a screen as a new message.
func (c *Ctx) ReplyScreen(sc Screen, markup any) error {
	_, err := c.Bot.sender.SendScreen(c.ctx, c.ChatID, sc, markup)
	return err
}

// EditScreen is Edit for a screen.
func (c *Ctx) EditScreen(sc Screen, markup any) error {
	return c.Bot.sender.EditOrSendScreen(c.ctx, c.ChatID, c.MsgID, sc, markup)
}
