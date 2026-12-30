// Package publish is the loud half of the group watcher, the only part that
// ever writes: it posts an ad into a group, takes it down, and asks the
// group's owner in private chat whether an ad may go up.
package publish

import (
	"context"
	"errors"
	"log/slog"
	"time"

	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
	"github.com/mrjvadi/platform-sdk-go/natsx"
	"github.com/mrjvadi/platform-sdk-go/tg"

	"github.com/mrjvadi/groupwatch/internal/store"
)

// Telegram is what the publisher sends through.
type Telegram interface {
	SendMessageOpts(ctx context.Context, chatID int64, text string, o tg.SendOpts) (tg.Message, error)
	SendFileOpts(ctx context.Context, chatID int64, kind, fileID, caption string, o tg.SendOpts) (tg.Message, error)
	DeleteMessage(ctx context.Context, chatID, messageID int64) error
	EditMessageReplyMarkup(ctx context.Context, chatID, messageID int64, keyboard *tg.InlineKeyboardMarkup) error
	AnswerCallbackQuery(ctx context.Context, id, text string, alert bool) error
}

// Bus publishes events.
type Bus interface {
	Publish(ctx context.Context, subject string, payload any) error
}

// Publisher carries out the requests of the ads service.
type Publisher struct {
	Store *store.Store
	TG    Telegram
	Bus   Bus
	Bot   string // the bot's id, a subject token
	Log   *slog.Logger
	Now   func() time.Time
	// Sleep waits out a 429; nil uses a timer. MaxWait bounds one wait, so a
	// request is never held past the caller's own timeout.
	Sleep   func(context.Context, time.Duration) error
	MaxWait time.Duration
}

// New fills the defaults.
func New(p *Publisher) *Publisher {
	if p.Now == nil {
		p.Now = func() time.Time { return time.Now().UTC() }
	}
	if p.Sleep == nil {
		p.Sleep = sleep
	}
	if p.MaxWait == 0 {
		p.MaxWait = 6 * time.Second
	}
	if p.Log == nil {
		p.Log = slog.Default()
	}
	return p
}

func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// attempts is how many times a call that Telegram rate-limits is tried.
const attempts = 3

// retry runs fn, waiting out a 429's retry_after (up to MaxWait) between tries.
func retry[T any](ctx context.Context, p *Publisher, fn func() (T, error)) (T, error) {
	var out T
	var err error
	for i := 0; i < attempts; i++ {
		if out, err = fn(); err == nil {
			return out, nil
		}
		var api *tg.APIError
		if !errors.As(err, &api) || !api.IsTooManyRequests() || api.RetryAfter > p.MaxWait || i == attempts-1 {
			return out, err
		}
		if serr := p.Sleep(ctx, api.RetryAfter); serr != nil {
			return out, serr
		}
	}
	return out, err
}

// Handle turns a typed request handler into a transport handler: decode, call,
// answer in the errors/v1 envelope. A malformed request is answered, not dropped.
func Handle[Req, Res any](log *slog.Logger, name string, fn func(context.Context, Req) (Res, error)) natsx.Handler {
	return func(ctx context.Context, body []byte) (any, error) {
		req, err := natsx.Decode[Req](body)
		if err != nil {
			log.Warn("request refused", "request", name, "reason", "malformed")
			return errorsv1.Fail[Res](errorsv1.New(errorsv1.CodeInvalidArgument, "malformed request")), nil //nolint:nilerr // the refusal is the reply
		}
		res, err := fn(ctx, req)
		if err == nil {
			return errorsv1.Ok(res), nil
		}
		var we *errorsv1.Error
		if !errors.As(err, &we) {
			log.Error("request failed", "request", name, "err", err)
			we = errorsv1.New(errorsv1.CodeInternal, "internal error")
		}
		return errorsv1.Fail[Res](we), nil
	}
}

// telegramError maps a Telegram failure to the contract's errors: a refusal by
// Telegram is final, a transport problem is worth retrying.
func telegramError(op string, err error) *errorsv1.Error {
	var api *tg.APIError
	switch {
	case errors.As(err, &api) && api.IsTooManyRequests():
		return errorsv1.New(errorsv1.CodeResourceExhausted, op+": telegram rate limit")
	case errors.As(err, &api):
		return errorsv1.New(errorsv1.CodeFailedPrecondition, op+": telegram refused").WithReason(reasonOf(api))
	}
	return errorsv1.New(errorsv1.CodeUnavailable, op+": telegram unreachable")
}

func reasonOf(api *tg.APIError) string {
	switch api.Code {
	case 403:
		return "bot_blocked_or_kicked"
	case 400:
		return "bad_request"
	}
	return "telegram_error"
}
