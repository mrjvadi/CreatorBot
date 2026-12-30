package broadcast

import (
	"context"
	"errors"
	"fmt"
	"html"
	"log/slog"
	"strings"
	"time"

	"github.com/mrjvadi/platform-sdk-go/tg"
)

// How a Post reaches a chat.

// TextClient is the least a bot can broadcast with.
type TextClient interface {
	SendMessage(ctx context.Context, chat int64, text string, kb *tg.InlineKeyboardMarkup) (tg.Message, error)
}

// OptionClient sends with options; *tg.Client is one.
type OptionClient interface {
	SendMessageOpts(ctx context.Context, chat int64, text string, o tg.SendOpts) (tg.Message, error)
	SendFileOpts(ctx context.Context, chat int64, kind, fileID, caption string, o tg.SendOpts) (tg.Message, error)
}

// FileClient sends a stored file.
type FileClient interface {
	SendFile(ctx context.Context, chat int64, kind, fileID, caption string) (tg.Message, error)
}

// CopyClient copies and forwards an admin's message.
type CopyClient interface {
	CopyMessage(ctx context.Context, chat, from, message int64, o tg.CopyOpts) (tg.MessageID, error)
	ForwardMessage(ctx context.Context, chat, from, message int64, silent bool) (tg.Message, error)
}

// PinClient pins a message.
type PinClient interface {
	PinChatMessage(ctx context.Context, chat, message int64, silent bool) error
}

// File is one file of a code broadcast.
type File struct {
	Kind, FileID, Caption string
	Entities              []tg.MessageEntity
	CaptionAbove, Protect bool
}

// Telegram delivers the posts of a Feed. Client is required; a nil Options,
// Copier or Pinner makes what needs it unavailable.
type Telegram struct {
	Client  TextClient
	Options OptionClient
	Files   FileClient
	Copier  CopyClient
	Pinner  PinClient
	// Items are the files of a code broadcast; a *GoneError says it can no
	// longer be sent. Nil for a product without code broadcasts.
	Items func(ctx context.Context, p Post) ([]File, error)
	// Prepare rewrites a text once per run, not once per recipient.
	Prepare func(ctx context.Context, text string, html bool) string
	// Record remembers a sent message.
	Record func(ctx context.Context, p Post, chat, message int64)
	// Limited is told of a 429 before it is waited out.
	Limited func(ctx context.Context, id int64, after, wait time.Duration)
	Sleep   func(ctx context.Context, d time.Duration)
	// Slack is added to Telegram's retry_after.
	Slack time.Duration
	Log   *slog.Logger
}

// attempts is how many times one call is tried while Telegram answers 429:
// the first try and three waits.
const attempts = 4

// ErrNoCopier is a client that cannot copy or forward.
var ErrNoCopier = errors.New("this Telegram client cannot copy or forward messages")

// Open prepares a post for its run.
func (t Telegram) Open(ctx context.Context, p Post) (Delivery, error) {
	t = t.defaults()
	var files []File
	switch p.Kind {
	case KindCopy, KindForward:
		if t.Copier == nil {
			return nil, &GoneError{ErrNoCopier.Error()}
		}
	case KindCode:
		if p.CodeID == "" || t.Items == nil {
			return nil, &GoneError{"the code was deleted"}
		}
		var err error
		if files, err = t.Items(ctx, p); err != nil {
			return nil, err
		}
	}
	if t.Prepare != nil {
		p.Text = t.Prepare(ctx, p.Text, p.ParseHTML)
	}
	run := &delivery{t: t, p: p, files: files}
	return run.send, nil
}

func (t Telegram) defaults() Telegram {
	if t.Log == nil {
		t.Log = slog.Default()
	}
	if t.Sleep == nil {
		t.Sleep = sleep
	}
	if t.Record == nil {
		t.Record = func(context.Context, Post, int64, int64) {}
	}
	return t
}

type delivery struct {
	t     Telegram
	p     Post
	files []File
}

// send puts the post in one chat, records what went out (even when a later
// file of the same code failed, so delete-now finds it) and pins it.
func (d *delivery) send(ctx context.Context, chat int64) error {
	ids, err := d.messages(ctx, chat)
	for _, id := range ids {
		d.t.Record(context.WithoutCancel(ctx), d.p, chat, id)
	}
	if err != nil {
		return d.judge(chat, len(ids), err)
	}
	if d.p.Pin && len(ids) > 0 && d.t.Pinner != nil {
		// pinning is a nicety and never fails the send
		if err := d.call(ctx, func(c context.Context) error { return d.t.Pinner.PinChatMessage(c, chat, ids[0], true) }); err != nil {
			d.t.Log.Info("broadcast pin", "id", d.p.ID, "user", chat, "err", err)
		}
	}
	return nil
}

// judge turns a failure into what the run does about it.
func (d *delivery) judge(chat int64, sent int, err error) error {
	var api *tg.APIError
	if errors.As(err, &api) {
		switch {
		case sourceGone(api):
			return &GoneError{"the message to send no longer exists"}
		case api.IsBadFileID() && d.p.Kind == KindCode:
			return &GoneError{"a file of the code can no longer be sent"}
		}
	}
	d.t.Log.Info("broadcast send", "id", d.p.ID, "kind", d.p.Kind, "user", chat, "err", err)
	if sent > 0 {
		return fmt.Errorf("%w: %w", ErrPartly, err)
	}
	if errors.Is(err, context.Canceled) {
		return fmt.Errorf("%w: %w", ErrNotSent, err)
	}
	return err
}

// sourceGone reports Telegram saying the message being copied or forwarded is
// not there any more. That is true for every recipient.
func sourceGone(e *tg.APIError) bool {
	if e.Code != 400 {
		return false
	}
	d := strings.ToLower(e.Description)
	for _, s := range []string{"message to copy not found", "message to forward not found", "message_id_invalid",
		"message can't be copied", "message can't be forwarded"} {
		if strings.Contains(d, s) {
			return true
		}
	}
	return false
}

// call makes one request, waiting out a 429 and trying the same one again.
// Each try has its own deadline that a shutdown does not cancel; the wait
// between tries it does.
func (d *delivery) call(ctx context.Context, fn func(context.Context) error) error {
	for attempt := 1; ; attempt++ {
		send, cancel := context.WithTimeout(context.WithoutCancel(ctx), sendTimeout)
		err := fn(send)
		cancel()
		var api *tg.APIError
		if err == nil || !errors.As(err, &api) || !api.IsTooManyRequests() || attempt >= attempts || ctx.Err() != nil {
			return err
		}
		wait := api.RetryAfter + d.t.Slack
		if d.t.Limited != nil {
			d.t.Limited(ctx, d.p.ID, api.RetryAfter, wait)
		}
		d.t.Sleep(ctx, wait)
	}
}

func (d *delivery) button() *tg.InlineKeyboardMarkup {
	if d.p.ButtonURL == "" {
		return nil
	}
	return &tg.InlineKeyboardMarkup{InlineKeyboard: [][]tg.InlineKeyboardButton{{{Text: d.p.ButtonTitle, URL: d.p.ButtonURL}}}}
}

// messages sends the post and returns the ids of what went out.
func (d *delivery) messages(ctx context.Context, chat int64) ([]int64, error) {
	switch d.p.Kind {
	case KindCopy:
		var id tg.MessageID
		err := d.call(ctx, func(c context.Context) (err error) {
			id, err = d.t.Copier.CopyMessage(c, chat, d.p.SrcChatID, d.p.SrcMessageID, tg.CopyOpts{ReplyMarkup: d.button()})
			return err
		})
		return one(id.MessageID, err)
	case KindForward:
		var m tg.Message
		err := d.call(ctx, func(c context.Context) (err error) {
			m, err = d.t.Copier.ForwardMessage(c, chat, d.p.SrcChatID, d.p.SrcMessageID, false)
			return err
		})
		return one(m.MessageID, err)
	case KindCode:
		return d.sendFiles(ctx, chat)
	}
	return d.text(ctx, chat)
}

func one(id int64, err error) ([]int64, error) {
	if err != nil {
		return nil, err
	}
	return []int64{id}, nil
}

// text sends the admin's words: plain unless the post asked for HTML, so a
// plain "<" arrives as typed instead of being refused.
func (d *delivery) text(ctx context.Context, chat int64) ([]int64, error) {
	var m tg.Message
	err := d.call(ctx, func(c context.Context) (err error) {
		if d.t.Options != nil {
			o := tg.SendOpts{ReplyMarkup: d.button()}
			if d.p.ParseHTML {
				o.ParseMode = "HTML"
			}
			m, err = d.t.Options.SendMessageOpts(c, chat, d.p.Text, o)
			return err
		}
		// a client without options always reads HTML
		text := d.p.Text
		if !d.p.ParseHTML {
			text = html.EscapeString(text)
		}
		m, err = d.t.Client.SendMessage(c, chat, text, d.button())
		return err
	})
	return one(m.MessageID, err)
}

// sendFiles sends a code's files, one message each, in order.
func (d *delivery) sendFiles(ctx context.Context, chat int64) ([]int64, error) {
	var ids []int64
	for _, f := range d.files {
		var m tg.Message
		err := d.call(ctx, func(c context.Context) (err error) {
			if d.t.Options != nil && (f.Protect || len(f.Entities) > 0) {
				m, err = d.t.Options.SendFileOpts(c, chat, f.Kind, f.FileID, f.Caption,
					tg.SendOpts{ProtectContent: f.Protect, ShowCaptionAbove: f.CaptionAbove, CaptionEntities: f.Entities})
				return err
			}
			m, err = d.t.Files.SendFile(c, chat, f.Kind, f.FileID, f.Caption)
			return err
		})
		if err != nil {
			return ids, err
		}
		ids = append(ids, m.MessageID)
	}
	return ids, nil
}
