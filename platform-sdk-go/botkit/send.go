package botkit

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/mrjvadi/platform-sdk-go/tg"
)

// Sender sends HTML messages. Callers pass text that is already escaped
// (Esc around anything user-supplied); every send uses parse_mode HTML.
//
// tg.Client reports a 429 (APIError.RetryAfter) but does not wait; Sender does,
// because a 429 means the message was not sent, so sending it again is safe.
type Sender struct {
	API *tg.Client
	// MaxRetryWait caps how long one 429 may make us wait (default 10s); a
	// longer demand is returned as the error rather than stalling a worker.
	MaxRetryWait time.Duration
	// Retries429 is how many times a 429 is retried (default 2).
	Retries429 int
	// Rich says whether screens go out in their rich form; nil means never.
	Rich func() bool
	// Arrange, when set, rewrites the rows of every *Kb on its way out: the one
	// place where an operator's arrangement of a screen is applied. screen is
	// "" for a keyboard no screen names.
	Arrange func(ctx context.Context, screen string, rows [][]tg.InlineKeyboardButton) [][]tg.InlineKeyboardButton
}

// markup is markupOrNil after Arrange.
func (s *Sender) markup(ctx context.Context, m any) any {
	k, ok := m.(*Kb)
	if !ok || k == nil || s.Arrange == nil || len(k.rows) == 0 {
		return markupOrNil(m)
	}
	rows := s.Arrange(ctx, k.screen, k.rows)
	if len(rows) == 0 {
		return nil
	}
	return &tg.InlineKeyboardMarkup{InlineKeyboard: rows}
}

func (s *Sender) wait() time.Duration {
	if s.MaxRetryWait > 0 {
		return s.MaxRetryWait
	}
	return 10 * time.Second
}

func (s *Sender) tries() int {
	if s.Retries429 > 0 {
		return s.Retries429
	}
	return 2
}

// with429 runs fn, retrying after Telegram's retry_after on a 429.
func (s *Sender) with429(ctx context.Context, fn func() error) error {
	var err error
	for attempt := 0; ; attempt++ {
		err = fn()
		var ae *tg.APIError
		if err == nil || !errors.As(err, &ae) || !ae.IsTooManyRequests() || attempt >= s.tries() {
			return err
		}
		d := ae.RetryAfter
		if d <= 0 {
			d = time.Second
		}
		if d > s.wait() {
			return err
		}
		select {
		case <-time.After(d):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// markupOrNil guards typed-nil markups (a nil *tg.InlineKeyboardMarkup in an any).
func markupOrNil(m any) any {
	switch v := m.(type) {
	case nil:
		return nil
	case *tg.InlineKeyboardMarkup:
		if v == nil {
			return nil
		}
	case *tg.ReplyKeyboardMarkup:
		if v == nil {
			return nil
		}
	case *Kb:
		if mk := v.Markup(); mk != nil {
			return mk
		}
		return nil
	case *ReplyKb:
		return v.Markup()
	}
	return m
}

func inlineOrNil(m any) *tg.InlineKeyboardMarkup {
	if v, ok := markupOrNil(m).(*tg.InlineKeyboardMarkup); ok && v != nil {
		return v
	}
	return nil
}

// Send sends text to a chat, split into several messages if it is over 4096.
// The markup (inline, reply keyboard or remove) goes on the last piece. It
// returns the last message sent.
func (s *Sender) Send(ctx context.Context, chatID int64, text string, markup any) (tg.Message, error) {
	parts := Split(text, MaxMessage)
	if len(parts) == 0 {
		parts = []string{"…"}
	}
	markup = s.markup(ctx, markup)
	var last tg.Message
	for i, p := range parts {
		o := tg.SendOpts{ParseMode: "HTML"}
		if i == len(parts)-1 {
			o.Markup = markup
		}
		err := s.with429(ctx, func() error {
			var e error
			last, e = s.API.SendMessageOpts(ctx, chatID, p, o)
			return e
		})
		if err != nil {
			return last, err
		}
	}
	return last, nil
}

// Edit changes a message's text and inline keyboard. Text over the limit is
// not editable into one message; use EditOrSend.
func (s *Sender) Edit(ctx context.Context, chatID, msgID int64, text string, kb *tg.InlineKeyboardMarkup) error {
	return s.with429(ctx, func() error { return s.API.EditMessageText(ctx, chatID, msgID, text, kb) })
}

// AnswerCallback stops the button's spinner, optionally with a toast.
func (s *Sender) AnswerCallback(ctx context.Context, id, text string, alert bool) error {
	return s.with429(ctx, func() error { return s.API.AnswerCallbackQuery(ctx, id, text, alert) })
}

// editIsHarmless reports Telegram's "nothing to do" reply: the text and
// keyboard are already what we asked for, so the user sees the right screen.
func editIsHarmless(err error) bool {
	var ae *tg.APIError
	return errors.As(err, &ae) && ae.Code == 400 && strings.Contains(strings.ToLower(ae.Description), "message is not modified")
}

// editMustResend reports an edit that can never succeed (message deleted, too
// old, not ours): the right move is a fresh message.
func editMustResend(err error) bool {
	var ae *tg.APIError
	if !errors.As(err, &ae) || ae.Code != 400 {
		return false
	}
	d := strings.ToLower(ae.Description)
	for _, k := range []string{"message to edit not found", "message can't be edited", "message_id_invalid", "message identifier is not specified", "there is no text in the message to edit"} {
		if strings.Contains(d, k) {
			return true
		}
	}
	return false
}

// EditOrSend is menu navigation: edit the message the user pressed a button on,
// and when that cannot work, send the screen as a new message. "Message is not
// modified" is success; a deleted or uneditable message falls back to a send;
// neither is ever surfaced. Only a real failure (network, blocked, bad request)
// is returned. msgID 0, a reply keyboard, or text over the limit all send.
func (s *Sender) EditOrSend(ctx context.Context, chatID, msgID int64, text string, markup any) error {
	m := s.markup(ctx, markup)
	_, isInline := m.(*tg.InlineKeyboardMarkup)
	if msgID == 0 || (m != nil && !isInline) || w16(text) > MaxMessage {
		_, err := s.Send(ctx, chatID, text, m)
		return err
	}
	err := s.Edit(ctx, chatID, msgID, text, inlineOrNil(m))
	switch {
	case err == nil, editIsHarmless(err):
		return nil
	case editMustResend(err):
		_, err = s.Send(ctx, chatID, text, m)
		return err
	}
	return err
}
