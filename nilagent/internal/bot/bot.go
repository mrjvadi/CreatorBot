// Package bot is the agent in Telegram: who is answered, the screens, one run
// at a time for each person, and the reminders.
package bot

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/mrjvadi/platform-sdk-go/botkit"
	"github.com/mrjvadi/platform-sdk-go/tg"
	"github.com/mrjvadi/products/kit/lang"
	"github.com/mrjvadi/products/kit/run"
	"github.com/mrjvadi/products/kit/updateloop"

	"github.com/mrjvadi/nilagent/internal/agent"
	"github.com/mrjvadi/nilagent/internal/bank"
	"github.com/mrjvadi/nilagent/internal/leak"
	"github.com/mrjvadi/nilagent/internal/learned"
	"github.com/mrjvadi/nilagent/internal/providers"
	"github.com/mrjvadi/nilagent/internal/settings"
	"github.com/mrjvadi/nilagent/internal/store"
	"github.com/mrjvadi/nilagent/internal/tools"
	"github.com/mrjvadi/nilagent/internal/transfer"
)

const (
	quickTimeout = 30 * time.Second
	// runsAtOnce bounds the answers being made, and so the memory they take.
	runsAtOnce = 4
)

// Config is what the bot is made of.
type Config struct {
	TG       *tg.Client
	Store    *store.Store
	Model    agent.Model
	Tools    *tools.Box
	Settings func(context.Context) (settings.Settings, error)
	Admins   []int64
	Words    *lang.Bundle
	// Leaks stops a message that would carry one of the service's secrets.
	Leaks *leak.Filter
	// Bank is the knowledge bank; nil when there is none.
	Bank *bank.Bank
	// Files downloads and Links publishes; nil when files are not set up.
	Files *transfer.Downloader
	Links *transfer.Links
	// Providers draw, speak and listen; nil when there are none.
	Providers *providers.Set
	// Hold and Gap pace the message shown while an answer is made; zero is the
	// usual pace.
	Hold, Gap time.Duration
	// Quota says whether the model's limit is reached; nil when nothing does.
	Quota interface{ Down() bool }
	Now   func() time.Time
	Zone  *time.Location
	Log   *slog.Logger
	// Ops manages the platform for its owners; nil when it is not set up.
	Ops *Ops
	// Buttons arranges the fixed keyboards; nil leaves them as built.
	Buttons Arrangement
}

// Bot is the running bot.
type Bot struct {
	c      Config
	sender *botkit.Sender
	lanes  *lanes
	memo   *memo

	overheard *overheard
	pace      *pace
	confirms  *confirms
	managed   managed
	talker    *learned.Keeper
	// lessons are the messages being learned, so that one is learned once.
	lessons sync.Map
	// quiet are the chats already told that there is no capacity.
	quiet quiet
	side  *later
	// moving runs the file jobs, two at once for everyone.
	moving *lanes
	reused *reuse
	prices priceCache
	// flights are the shared runs others wait for, refreshes the entries just
	// run anew.
	flights   flights
	refreshes refreshes

	mu       sync.RWMutex
	me       tg.User
	lastFail string // the class of the last failure to reach Telegram
}

// New builds a Bot.
func New(c Config) *Bot {
	if c.Hold == 0 {
		c.Hold = hold
	}
	if c.Gap == 0 {
		c.Gap = gap
	}
	return &Bot{c: c, sender: &botkit.Sender{API: c.TG}, lanes: newLanes(runsAtOnce), memo: newMemo(),
		overheard: newOverheard(), pace: newPace(), confirms: newConfirms(), side: newLater(),
		moving: newLanes(2), reused: &reuse{}, talker: learned.NewKeeper()}
}

// Identity is who Telegram says the bot is, and why it could not be asked.
func (b *Bot) Identity() (username string, ok bool, failure string) {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return b.me.Username, b.me.ID != 0, b.lastFail
}

func (b *Bot) identity() tg.User {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return b.me
}

// Run identifies the bot, publishes its menu and reads updates until ctx ends,
// then waits for the running answers to stop.
func (b *Bot) Run(ctx context.Context) {
	_ = b.RunSessions(ctx, func(ctx context.Context, serve func(context.Context) error) error { return serve(ctx) })
}

// RunSessions is Run where sessions decides how often the bot starts over:
// serve is called once for each token, one call at a time, and returns when its
// context ends. What is queued, and the reminders, live through all of them.
func (b *Bot) RunSessions(ctx context.Context, sessions func(context.Context, func(context.Context) error) error) error {
	var wg sync.WaitGroup
	var background sync.Once
	err := sessions(ctx, func(sctx context.Context) error {
		if !b.identify(sctx) {
			return nil
		}
		b.publish(sctx)
		background.Do(func() {
			wg.Add(2)
			go func() {
				defer wg.Done()
				b.remindLoop(ctx)
			}()
			go func() {
				defer wg.Done()
				run.Every(ctx, time.Hour, b.Adapt)
			}()
		})
		b.poll(sctx)
		return nil
	})
	b.lanes.close()
	b.moving.close()
	b.side.wg.Wait()
	wg.Wait()
	return err
}

// poll starts at offset zero: another bot numbers its updates its own way.
func (b *Bot) poll(ctx context.Context) {
	updateloop.Loop{
		Poll: func(ctx context.Context, offset int64) ([]tg.Update, error) {
			return b.c.TG.GetUpdatesFor(ctx, offset, updateloop.Timeout,
				[]string{tg.UpdateMessage, tg.UpdateCallbackQuery, tg.UpdateStoppedMessage, tg.UpdateMyChatMember})
		},
		Handle: func(ctx context.Context, u tg.Update) { b.Handle(ctx, u) },
		Log:    b.c.Log,
	}.Run(ctx)
}

func (b *Bot) identify(ctx context.Context) bool {
	for {
		qctx, cancel := context.WithTimeout(ctx, quickTimeout)
		me, err := b.c.TG.GetMe(qctx)
		cancel()
		b.mu.Lock()
		if err == nil {
			b.me, b.lastFail = me, ""
		} else {
			b.lastFail = "telegram did not accept the token or did not answer"
		}
		b.mu.Unlock()
		if err == nil {
			return true
		}
		b.c.Log.Warn("getMe", "err", err)
		select {
		case <-ctx.Done():
			return false
		case <-time.After(10 * time.Second):
		}
	}
}

// ReadsAll reports whether Telegram's privacy mode is off, so that every group
// message arrives.
func (b *Bot) ReadsAll() bool { return b.identity().CanReadAllGroupMessages }

// Wait blocks until no answer is being made and nothing is being learned;
// tests use it.
func (b *Bot) Wait() {
	b.lanes.wait()
	b.moving.wait()
	b.side.wg.Wait()
}

// Handle takes one update. Screens are answered here; an answer of the model
// is made beside the loop, so that Stop can arrive.
func (b *Bot) Handle(ctx context.Context, u tg.Update) {
	qctx, cancel := context.WithTimeout(ctx, quickTimeout)
	defer cancel()
	fresh, err := b.c.Store.FirstSight(qctx, u.UpdateID, b.c.Now())
	if err != nil {
		b.c.Log.Warn("update not recorded", "err", err)
		return
	}
	if !fresh {
		return
	}
	updateloop.Guard(qctx, nil, b.c.Log, u, func() {
		if err := b.route(ctx, qctx, u); err != nil && !errors.Is(err, context.Canceled) {
			b.c.Log.Warn("update failed", "update", u.UpdateID, "err", err)
		}
	})
}

// route gets two contexts: base outlives the update and is what an answer runs
// under; ctx bounds the quick work.
func (b *Bot) route(base, ctx context.Context, u tg.Update) error {
	switch {
	case u.StoppedMessageGeneration != nil:
		// Drafts exist in private chats only, where the chat is the person.
		chat := u.StoppedMessageGeneration.Chat.ID
		b.lanes.stop(store.Talk{Chat: chat, User: chat})
		return nil
	case u.MyChatMember != nil:
		return b.membership(ctx, u.MyChatMember)
	case u.Message != nil && isGroup(u.Message.Chat.Type):
		return b.groupMessage(base, ctx, u.Message)
	case u.Message != nil && u.Message.Chat.Type == "private" && u.Message.From != nil && !u.Message.From.IsBot:
		return b.message(base, ctx, u.Message)
	case u.CallbackQuery != nil && u.CallbackQuery.Message != nil && !u.CallbackQuery.From.IsBot:
		return b.callback(base, ctx, u.CallbackQuery)
	}
	return nil
}

func (b *Bot) admin(id int64) bool { return slices.Contains(b.c.Admins, id) }
