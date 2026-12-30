// Package botkit is the small toolkit the platform's Telegram front ends share
// (wallet, creator, ads): a router, a long-poll loop with per-chat ordering,
// conversation state, single-use confirm tokens, keyboards, deep links and
// error text for humans. It uses package tg and nothing third-party.
//
// It knows no product (SDK-01). A bot decides what to say and which daemon to
// ask; this decides how updates reach it and how its replies leave.
//
// # Duplicates
//
// Telegram redelivers: after a restart, everything in the last unacknowledged
// batch comes again. Run never relies on exactly-once. Handlers that move money
// must be idempotent by construction: take a flow with States.Take or a button
// with Tokens.Redeem (both atomic, single use) and send Redemption.Key as the
// command's idempotency key.
package botkit

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/rand"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	"github.com/mrjvadi/platform-sdk-go/tg"
)

// Messages are the bot-level texts, in Persian. Override per bot.
type Messages struct {
	Expired string // flow/token gone
	Slow    string // rate limited
}

// DefaultMessages are used for empty fields.
var DefaultMessages = Messages{
	Expired: "این درخواست منقضی شده است. لطفاً دوباره از ابتدا شروع کنید.",
	Slow:    "کمی آهسته‌تر لطفاً.",
}

// Config builds a Bot. Name, Client and Router are required.
type Config struct {
	// Name namespaces state and tokens ("walletbot"); one name per bot.
	Name   string
	Client *tg.Client
	Router *Router
	Log    *slog.Logger

	// Store backs flows and tokens; nil disables both (a bot with no
	// conversations and no confirm buttons).
	Store    Store
	StateTTL time.Duration // default 15m
	TokenTTL time.Duration // default 10m

	// Limiter caps one user's actions; nil means no limit.
	Limiter *Limiter
	// ErrTable is used when a handler returns an error (see Humanize).
	ErrTable ErrTable
	Messages Messages

	PollTimeout     time.Duration // long-poll wait, default 30s
	MaxWorkers      int           // chats handled concurrently, default 64
	ChatQueue       int           // updates queued per chat, default 16; more are dropped
	HandlerTimeout  time.Duration // per update, default 30s
	ShutdownTimeout time.Duration // grace for running handlers, default 15s
	Sender          Sender        // optional 429 tuning; API is set from Client
}

// Bot is a running front end.
type Bot struct {
	cfg      Config
	log      *slog.Logger
	router   *Router
	sender   *Sender
	states   *States
	tokens   *Tokens
	username string
}

// New validates the config.
func New(cfg Config) (*Bot, error) {
	if cfg.Name == "" || cfg.Client == nil || cfg.Router == nil {
		return nil, errors.New("botkit: Name, Client and Router are required")
	}
	if cfg.Log == nil {
		cfg.Log = slog.Default()
	}
	if cfg.PollTimeout <= 0 {
		cfg.PollTimeout = 30 * time.Second
	}
	if cfg.MaxWorkers <= 0 {
		cfg.MaxWorkers = 64
	}
	if cfg.ChatQueue <= 0 {
		cfg.ChatQueue = 16
	}
	if cfg.HandlerTimeout <= 0 {
		cfg.HandlerTimeout = 30 * time.Second
	}
	if cfg.ShutdownTimeout <= 0 {
		cfg.ShutdownTimeout = 15 * time.Second
	}
	if cfg.Messages.Expired == "" {
		cfg.Messages.Expired = DefaultMessages.Expired
	}
	if cfg.Messages.Slow == "" {
		cfg.Messages.Slow = DefaultMessages.Slow
	}
	b := &Bot{cfg: cfg, log: cfg.Log.With("bot", cfg.Name), router: cfg.Router}
	s := cfg.Sender
	s.API = cfg.Client
	b.sender = &s
	if cfg.Store != nil {
		b.states = NewStates(cfg.Store, cfg.Name, cfg.StateTTL)
		b.tokens = NewTokens(cfg.Store, cfg.Name, cfg.TokenTTL)
	}
	return b, nil
}

// Sender returns the bot's sender, for pushing messages outside a handler.
func (b *Bot) Sender() *Sender { return b.sender }

// States returns the flow keeper, nil without a Store.
func (b *Bot) States() *States { return b.states }

// Tokens returns the confirm-token keeper, nil without a Store.
func (b *Bot) Tokens() *Tokens { return b.tokens }

// Username is the bot's @name, known after Run has called getMe.
func (b *Bot) Username() string { return b.username }

// Run polls until ctx is cancelled, then lets running handlers finish (up to
// ShutdownTimeout) and returns nil. It returns an error only for a token
// Telegram rejects.
func (b *Bot) Run(ctx context.Context) error {
	if err := b.identify(ctx); err != nil {
		if ctx.Err() != nil {
			return nil
		}
		return err
	}
	wctx, cancelWork := context.WithCancel(context.Background())
	defer cancelWork()
	d := newDispatcher(b, wctx)

	var offset int64
	seen := newRecent(2048)
	delay := time.Duration(0)
	allowed := []string{tg.UpdateMessage, tg.UpdateCallbackQuery}
	for ctx.Err() == nil {
		ups, err := b.cfg.Client.GetUpdatesFor(ctx, offset, b.cfg.PollTimeout, allowed)
		if err != nil {
			if ctx.Err() != nil {
				break
			}
			var ae *tg.APIError
			if errors.As(err, &ae) && (ae.Code == 401 || ae.Code == 404) {
				d.stop(cancelWork)
				return fmt.Errorf("botkit: telegram rejected the token: %w", err)
			}
			delay = nextDelay(delay)
			if errors.As(err, &ae) && ae.RetryAfter > delay {
				delay = ae.RetryAfter
			}
			b.log.Warn("getUpdates failed; backing off", "err", err, "delay", delay)
			if !sleep(ctx, jitter(delay)) {
				break
			}
			continue
		}
		delay = 0
		for _, u := range ups {
			if u.UpdateID >= offset {
				offset = u.UpdateID + 1 // acknowledges everything up to here
			}
			if seen.seenBefore(u.UpdateID) {
				continue
			}
			d.submit(ctx, u)
		}
	}
	d.stop(cancelWork)
	return nil
}

func (b *Bot) identify(ctx context.Context) error {
	delay := time.Duration(0)
	for {
		me, err := b.cfg.Client.GetMe(ctx)
		if err == nil {
			b.username = me.Username
			b.log.Info("bot started", "username", me.Username)
			return nil
		}
		var ae *tg.APIError
		if errors.As(err, &ae) && (ae.Code == 401 || ae.Code == 404) {
			return fmt.Errorf("botkit: telegram rejected the token: %w", err)
		}
		delay = nextDelay(delay)
		b.log.Warn("getMe failed; retrying", "err", err, "delay", delay)
		if !sleep(ctx, jitter(delay)) {
			return ctx.Err()
		}
	}
}

func nextDelay(d time.Duration) time.Duration {
	if d <= 0 {
		return time.Second
	}
	if d *= 2; d > 30*time.Second {
		return 30 * time.Second
	}
	return d
}

func jitter(d time.Duration) time.Duration {
	return d - time.Duration(rand.Int63n(int64(d)/4+1))
}

func sleep(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return true
	case <-ctx.Done():
		return false
	}
}

// recent remembers the last n update ids so an in-process redelivery is dropped
// cheaply. It is a convenience, not the guarantee (see the package comment).
type recent struct {
	ring []int64
	set  map[int64]struct{}
	pos  int
}

func newRecent(n int) *recent {
	return &recent{ring: make([]int64, n), set: make(map[int64]struct{}, n)}
}

func (r *recent) seenBefore(id int64) bool {
	if _, ok := r.set[id]; ok {
		return true
	}
	if old := r.ring[r.pos]; old != 0 {
		delete(r.set, old)
	}
	r.ring[r.pos] = id
	r.set[id] = struct{}{}
	r.pos = (r.pos + 1) % len(r.ring)
	return false
}

// ── dispatcher: per-chat order, cross-chat concurrency, bounded goroutines ──

type dispatcher struct {
	b     *Bot
	wctx  context.Context
	sem   chan struct{}
	mu    sync.Mutex
	chats map[int64][]tg.Update // chats with a worker; value is its queue
	wg    sync.WaitGroup
}

func newDispatcher(b *Bot, wctx context.Context) *dispatcher {
	return &dispatcher{b: b, wctx: wctx, sem: make(chan struct{}, b.cfg.MaxWorkers), chats: map[int64][]tg.Update{}}
}

// chatKey picks the sequencing key: the chat. Updates we cannot place are
// returned ok=false and dropped.
func chatKey(u tg.Update) (int64, bool) {
	switch {
	case u.Message != nil:
		return u.Message.Chat.ID, true
	case u.CallbackQuery != nil && u.CallbackQuery.Message != nil:
		return u.CallbackQuery.Message.Chat.ID, true
	}
	return 0, false
}

// submit hands the update to its chat's worker. It is called from the single
// poll goroutine. When MaxWorkers chats are busy it blocks (back-pressure on
// polling, which is bounded by Telegram holding the updates); a chat whose own
// queue is full drops the update instead, so one flooder cannot stall the rest.
func (d *dispatcher) submit(ctx context.Context, u tg.Update) {
	key, ok := chatKey(u)
	if !ok {
		return
	}
	d.mu.Lock()
	if q, busy := d.chats[key]; busy {
		if len(q) >= d.b.cfg.ChatQueue {
			d.mu.Unlock()
			d.b.log.Warn("chat queue full; update dropped", "chat", key, "update_id", u.UpdateID)
			return
		}
		d.chats[key] = append(q, u)
		d.mu.Unlock()
		return
	}
	d.mu.Unlock()
	select {
	case d.sem <- struct{}{}:
	case <-ctx.Done():
		return
	}
	d.mu.Lock()
	d.chats[key] = []tg.Update{u}
	d.mu.Unlock()
	d.wg.Add(1)
	go d.worker(key)
}

func (d *dispatcher) worker(key int64) {
	defer d.wg.Done()
	defer func() { <-d.sem }()
	for {
		d.mu.Lock()
		q := d.chats[key]
		if len(q) == 0 || d.wctx.Err() != nil {
			delete(d.chats, key)
			d.mu.Unlock()
			return
		}
		u := q[0]
		d.chats[key] = q[1:]
		d.mu.Unlock()
		d.b.handle(d.wctx, u)
	}
}

// stop waits for running handlers; after ShutdownTimeout it cancels their
// context and waits a little more. Updates still queued are left to Telegram
// to redeliver (they were never acknowledged past the last poll).
func (d *dispatcher) stop(cancelWork context.CancelFunc) {
	done := make(chan struct{})
	go func() { d.wg.Wait(); close(done) }()
	select {
	case <-done:
		return
	case <-time.After(d.b.cfg.ShutdownTimeout):
	}
	cancelWork()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		d.b.log.Error("handlers did not stop in time; abandoning them")
	}
}

// ── one update ─────────────────────────────────────────────────────────────

func (b *Bot) handle(wctx context.Context, u tg.Update) {
	hctx, cancel := context.WithTimeout(wctx, b.cfg.HandlerTimeout)
	defer cancel()
	c := b.newCtx(hctx, u)
	if c == nil {
		return
	}
	defer func() {
		if r := recover(); r != nil {
			id := NewCorrelationID()
			b.log.Error("handler panicked", "correlation_id", id, "update_id", u.UpdateID, "panic", fmt.Sprint(r), "stack", string(debug.Stack()))
			nctx, ncancel := context.WithTimeout(wctx, 5*time.Second)
			defer ncancel()
			b.notifyFailure(nctx, c, DefaultInternal+"\n\n"+ErrIDLabel+" <code>"+id+"</code>")
		}
	}()
	if !b.cfg.Limiter.Allow(c.UserID) {
		b.log.Debug("rate limited", "user", c.UserID)
		if c.Callback != nil {
			_ = c.Answer(b.cfg.Messages.Slow, false)
		}
		return
	}
	if err := b.dispatch(c); err != nil {
		b.fail(c, err)
	}
	if c.Callback != nil && !c.answered {
		_ = c.Answer("", false)
	}
}

func (b *Bot) newCtx(ctx context.Context, u tg.Update) *Ctx {
	c := &Ctx{ctx: ctx, Bot: b, Update: u, Log: b.log}
	switch {
	case u.Message != nil && u.Message.From != nil:
		if !b.router.allowed(u.Message.Chat.Type) || u.Message.From.IsBot {
			return nil
		}
		c.Message, c.UserID, c.ChatID, c.MsgID = u.Message, u.Message.From.ID, u.Message.Chat.ID, u.Message.MessageID
	case u.CallbackQuery != nil && u.CallbackQuery.Message != nil:
		cq := u.CallbackQuery
		if !b.router.allowed(cq.Message.Chat.Type) || cq.From.IsBot {
			return nil
		}
		c.Callback, c.Message, c.UserID, c.ChatID, c.MsgID = cq, cq.Message, cq.From.ID, cq.Message.Chat.ID, cq.Message.MessageID
	default:
		return nil
	}
	c.Log = b.log.With("user", c.UserID, "update_id", u.UpdateID)
	return c
}

func (b *Bot) dispatch(c *Ctx) error {
	r := b.router
	if c.Callback != nil {
		h, data, route := r.callback(c.Callback.Data)
		if h == nil {
			return nil
		}
		c.Data = data
		return r.guarded(c, route, h)
	}
	m := c.Message
	cmd, args := parseCommand(m.Text, b.username)
	if cmd == "" && strings.HasPrefix(m.Text, "/") {
		return nil // a command for another bot (or a bare "/"): not ours, not text
	}
	if cmd != "" {
		if b.states != nil && !r.keepOnCmd {
			if err := b.states.Clear(c.ctx, c.UserID); err != nil {
				c.Log.Warn("clearing flow failed", "err", err)
			}
		}
		c.Args = args
		if h, ok := r.cmds[cmd]; ok {
			return r.guarded(c, "cmd:"+cmd, h)
		}
		if r.unknownCmd != nil {
			return r.guarded(c, "cmd:*", r.unknownCmd)
		}
		return nil
	}
	if r.step != nil && b.states != nil {
		f, err := b.states.Get(c.ctx, c.UserID)
		switch {
		case err == nil:
			return r.guarded(c, "step:"+f.Name, func(c *Ctx) error { return r.step(c, f) })
		case !errors.Is(err, ErrExpired):
			return err
		}
	}
	if m.Text != "" && r.text != nil {
		return r.guarded(c, "text", r.text)
	}
	return nil
}

func (r *Router) guarded(c *Ctx, route string, h Handler) error {
	if r.guard != nil {
		if handled, err := r.guard(c, route); handled || err != nil {
			return err
		}
	}
	return h(c)
}

func (b *Bot) fail(c *Ctx, err error) {
	var ae *tg.APIError
	switch {
	case errors.Is(err, ErrExpired), errors.Is(err, ErrWrongUser):
		_ = c.Expired()
	case errors.Is(err, context.Canceled):
		b.log.Info("handler cancelled", "user", c.UserID)
	case errors.As(err, &ae) && ae.IsBlocked():
		b.log.Debug("user unreachable", "user", c.UserID)
	default:
		text, _ := Humanize(c.Log, b.cfg.ErrTable, err)
		b.notifyFailure(c.ctx, c, text)
	}
}

func (b *Bot) notifyFailure(ctx context.Context, c *Ctx, text string) {
	if c.Callback != nil && !c.answered {
		c.answered = true
		_ = b.sender.AnswerCallback(ctx, c.Callback.ID, "", false)
	}
	if _, err := b.sender.Send(ctx, c.ChatID, text, nil); err != nil {
		b.log.Warn("could not tell the user about a failure", "user", c.UserID, "err", err)
	}
}
