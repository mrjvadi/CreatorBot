// Package notify tells a customer, in Telegram, before a bot of theirs stops:
// 7, 3 and 1 day before the term ends, when it enters its grace period, and
// when it has stopped. It only sends: no polling, no getUpdates, no NATS
// subject. Any process may send with a bot token while another one polls it,
// so creatord uses the token creatorbot polls with (the pattern of
// ads/internal/notify).
//
// Exactly once per instance, per expiry, per point: the sweeper claims a row
// in instance_notices before sending (migration 0014). See Sweeper.Sweep.
package notify

import (
	"context"
	"errors"
	"log/slog"
	"strconv"
	"strings"
	"time"

	walletv1 "github.com/mrjvadi/platform-contracts/wallet/v1"
	"github.com/mrjvadi/platform-sdk-go/botkit"
	"github.com/mrjvadi/platform-sdk-go/tg"
)

// Sender delivers one screen. Errors from the Bot API must stay
// *tg.APIError so a refusal can be told from a hiccup.
type Sender interface {
	Send(ctx context.Context, chatID int64, sc botkit.Screen, kb *tg.InlineKeyboardMarkup) error
}

// Balancer reads a wallet balance.
type Balancer interface {
	Balance(ctx context.Context, user string) (walletv1.BalanceReply, error)
}

// TelegramSender sends through a bot's API client, waiting out a 429.
func TelegramSender(api *tg.Client) Sender {
	return tgSender{s: &botkit.Sender{API: api, MaxRetryWait: 5 * time.Second}}
}

type tgSender struct{ s *botkit.Sender }

func (t tgSender) Send(ctx context.Context, chatID int64, sc botkit.Screen, kb *tg.InlineKeyboardMarkup) error {
	var m any
	if kb != nil {
		m = kb
	}
	_, err := t.s.SendScreen(ctx, chatID, sc, m)
	return err
}

// Config tunes a Sweeper.
type Config struct {
	// BotUsername is creatorbot's @name for the button; empty hides it.
	BotUsername string
	// BotName, when set, gives that username as it is now.
	BotName func() string
	// AutoRenewActive says whether creatord really renews subscriptions by
	// itself. While it does not (creator/REVIEW.md 3.1), a notice never
	// promises it, whatever the customer's switch says.
	AutoRenewActive bool
	// Batch bounds how many notices one pass sends (default 200).
	Batch int
	// Pace is the pause between sends (default 50ms, about 20 per second,
	// under Telegram's ~30/s bulk limit).
	Pace time.Duration
	// Stale is how old an unfinished claim must be before another sweeper
	// takes it over (default 15m).
	Stale time.Duration
}

// Sweeper finds due notices and sends each once.
type Sweeper struct {
	st    Store
	send  Sender
	bal   Balancer // may be nil
	cfg   Config
	now   func() time.Time
	log   *slog.Logger
	sleep func(context.Context, time.Duration)
}

// New builds a sweeper.
func New(st Store, send Sender, bal Balancer, now func() time.Time, cfg Config, log *slog.Logger) (*Sweeper, error) {
	if st == nil || send == nil || now == nil {
		return nil, errors.New("notify: a store, a sender and a clock are required")
	}
	if cfg.Batch <= 0 {
		cfg.Batch = 200
	}
	if cfg.Pace <= 0 {
		cfg.Pace = 50 * time.Millisecond
	}
	if cfg.Stale <= 0 {
		cfg.Stale = 15 * time.Minute
	}
	cfg.BotUsername = strings.TrimPrefix(strings.TrimSpace(cfg.BotUsername), "@")
	if log == nil {
		log = slog.Default()
	}
	return &Sweeper{st: st, send: send, bal: bal, cfg: cfg, now: now, log: log, sleep: sleepCtx}, nil
}

func sleepCtx(ctx context.Context, d time.Duration) {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
	case <-ctx.Done():
	}
}

// Result counts one pass.
type Result struct{ Sent, GaveUp, Retry, Skipped int }

// Sweep runs one pass.
//
// For each due notice: claim it (only one replica wins), build the text, send.
// A transient failure (network, 429, 5xx) deletes the claim so the next pass
// retries; a permanent one (403 blocked, 400 chat not found, other 4xx) keeps
// the claim marked given up, logs it, and is not retried. A send is recorded
// as sent only when Telegram accepted it.
func (s *Sweeper) Sweep(ctx context.Context) (Result, error) {
	var res Result
	now := s.now()
	due, err := s.st.Due(ctx, now, s.cfg.Batch, s.cfg.Stale)
	if err != nil {
		return res, err
	}
	for i, c := range due {
		if err := ctx.Err(); err != nil {
			return res, err
		}
		chat, ok := chatID(c.User)
		if !ok {
			res.Skipped++
			continue
		}
		won, err := s.st.Claim(ctx, c, now, s.cfg.Stale)
		if err != nil {
			return res, err
		}
		if !won {
			res.Skipped++
			continue
		}
		sc, kb := s.Compose(ctx, c)
		err = s.send.Send(ctx, chat, sc, kb)
		switch classify(err) {
		case outcomeOK:
			if e := s.st.Sent(ctx, c, s.now()); e != nil {
				s.log.Error("notice sent but not recorded", "instance", c.Instance, "kind", c.Kind, "err", e)
			}
			res.Sent++
		case outcomePermanent:
			if e := s.st.GiveUp(ctx, c, s.now(), "telegram refused"); e != nil {
				s.log.Error("notice give-up not recorded", "instance", c.Instance, "kind", c.Kind, "err", e)
			}
			s.log.Warn("expiry notice not deliverable; not retrying", "instance", c.Instance, "kind", c.Kind, "user", c.User, "err", err)
			res.GaveUp++
		default:
			if e := s.st.Release(ctx, c); e != nil {
				s.log.Error("notice claim not released", "instance", c.Instance, "kind", c.Kind, "err", e)
			}
			s.log.Warn("expiry notice failed; will retry at the next sweep", "instance", c.Instance, "kind", c.Kind, "err", err)
			res.Retry++
		}
		if i < len(due)-1 {
			s.sleep(ctx, s.cfg.Pace)
		}
	}
	return res, nil
}

type outcome int

const (
	outcomeOK outcome = iota
	outcomePermanent
	outcomeTransient
)

func classify(err error) outcome {
	if err == nil {
		return outcomeOK
	}
	var ae *tg.APIError
	if errors.As(err, &ae) {
		switch {
		case ae.IsTooManyRequests() || ae.Code >= 500:
			return outcomeTransient
		case ae.IsBlocked() || (ae.Code >= 400 && ae.Code < 500):
			return outcomePermanent
		}
	}
	return outcomeTransient // network, timeout, cancelled: nothing proves Telegram refused
}

func chatID(user string) (int64, bool) {
	s, ok := strings.CutPrefix(user, "user:")
	if !ok {
		return 0, false
	}
	n, err := strconv.ParseInt(s, 10, 64)
	return n, err == nil && n > 0
}
