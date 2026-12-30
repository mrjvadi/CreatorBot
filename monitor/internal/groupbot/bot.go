// Package groupbot answers the allowed people in the allowed chats: what is
// broken, whose bot it is, and a few small actions. Everyone else gets
// silence. It never shows money, a token, a private link or anything a
// customer's user wrote.
package groupbot

import (
	"context"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/mrjvadi/platform-sdk-go/botkit"
	"github.com/mrjvadi/platform-sdk-go/tg"
	"github.com/mrjvadi/products/kit/lang"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"

	"github.com/mrjvadi/monitor/internal/creator"
	"github.com/mrjvadi/monitor/internal/store"
	"github.com/mrjvadi/monitor/internal/switches"
)

// stale is how old a command may be and still be answered: one sent while the
// monitor was down is not.
const stale = 5 * time.Minute

// The accounts Telegram writes anonymous admins and channels as.
const (
	anonymousAdmin = 1087968824
	channelSender  = 136817688
)

// Chat is what the bot says into Telegram.
type Chat interface {
	Send(ctx context.Context, chat, replyTo int64, html string, kb *tg.InlineKeyboardMarkup) error
	Edit(ctx context.Context, chat, message int64, html string, kb *tg.InlineKeyboardMarkup) error
	Answer(ctx context.Context, callback, text string) error
}

// Directory says whose bot is whose. creator.Client is the real one.
type Directory interface {
	Bots(ctx context.Context, user int64) ([]creator.Bot, error)
	Bot(ctx context.Context, id string) (creator.Bot, error)
	Find(ctx context.Context, username string) ([]creator.Bot, error)
	Check(ctx context.Context, id string) (creatorv1.CheckReply, error)
	Restart(ctx context.Context, id, operator string) error
	// Names says who these instances are; what is unknown is left empty.
	Names(ctx context.Context, ids []string) map[string]creator.Named
}

// Bot is the group bot.
type Bot struct {
	Store     *store.Store
	Chat      Chat
	Directory Directory
	Lang      lang.Printer
	// Owner is always allowed, in a listed chat or their own private chat.
	Owner int64
	// Username is the bot's own, to tell /check@other from /check.
	Username string
	Now      func() time.Time
	Log      *slog.Logger
}

// Handle processes one update.
func (b *Bot) Handle(ctx context.Context, u tg.Update) {
	var err error
	switch {
	case u.Message != nil:
		err = b.message(ctx, u.Message)
	case u.CallbackQuery != nil:
		err = b.callback(ctx, u.CallbackQuery)
	}
	if err != nil {
		b.Log.Error("group bot", "update", u.UpdateID, "err", err)
	}
}

// access is who may do what in one chat right now; it is read again for every
// message and button.
type access struct {
	on             switches.Set
	listed, person bool
}

func (b *Bot) access(ctx context.Context, user int64, chat tg.Chat) (access, error) {
	stored, err := b.Store.Switches(ctx)
	if err != nil {
		return access{}, err
	}
	people, err := b.Store.People(ctx)
	if err != nil {
		return access{}, err
	}
	own := b.Owner != 0 && user == b.Owner
	a := access{on: stored, person: own || slices.Contains(people.Allowed, user)}
	a.listed = slices.Contains(people.Chats, chat.ID) || own && chat.Type == "private"
	return a, nil
}

func (a access) ok() bool { return a.on.On(switches.Bot) && a.listed && a.person }

// request is one command being answered.
type request struct {
	msg       *tg.Message
	name, arg string
	on        switches.Set
}

// command splits "/name@bot arg"; it is "" for anything that is not a command
// for this bot.
func (b *Bot) command(text string) (name, arg string) {
	if !strings.HasPrefix(text, "/") {
		return "", ""
	}
	head, rest, _ := strings.Cut(text, " ")
	name, to, addressed := strings.Cut(head[1:], "@")
	if addressed && !strings.EqualFold(to, b.Username) {
		return "", ""
	}
	return strings.ToLower(name), strings.TrimSpace(rest)
}

func (b *Bot) message(ctx context.Context, m *tg.Message) error {
	name, arg := b.command(m.Text)
	run := b.commands()[name]
	if run == nil || m.Date != 0 && b.Now().Sub(time.Unix(m.Date, 0)) > stale {
		return nil
	}
	user := int64(0)
	if m.From != nil {
		user = m.From.ID
	}
	a, err := b.access(ctx, user, m.Chat)
	if err != nil {
		return err
	}
	if anonymous(m) {
		if a.listed && a.on.On(switches.Bot) {
			return b.say(ctx, m, b.Lang.T("bot.anonymous"), nil)
		}
		return nil
	}
	if !a.ok() {
		return nil
	}
	b.remember(ctx, m)
	err = run(ctx, request{msg: m, name: name, arg: arg, on: a.on})
	b.record(ctx, *m.From, m.Chat.ID, "/"+name, arg, err)
	if err != nil {
		_ = b.say(ctx, m, b.Lang.T("bot.failed"), nil)
	}
	return err
}

func anonymous(m *tg.Message) bool {
	return m.From == nil || m.SenderChat != nil || m.From.ID == anonymousAdmin || m.From.ID == channelSender
}

// remember keeps the usernames of the people seen, for /check @name.
func (b *Bot) remember(ctx context.Context, m *tg.Message) {
	people := []*tg.User{m.From}
	if r := m.ReplyToMessage; r != nil && !anonymous(r) {
		people = append(people, r.From)
	}
	for _, p := range people {
		if err := b.Store.SeeUser(ctx, p.ID, p.Username, b.Now()); err != nil {
			b.Log.Warn("username not kept", "err", err)
		}
	}
}

func (b *Bot) record(ctx context.Context, by tg.User, chat int64, action, target string, failed error) {
	result := "ok"
	if failed != nil {
		result = "failed"
	}
	if len(target) > 100 {
		target = strings.ToValidUTF8(target[:100], "")
	}
	err := b.Store.Record(ctx, store.Action{
		At: b.Now(), UserID: by.ID, UserName: by.Username, ChatID: chat, Action: action, Target: target, Result: result,
	})
	if err != nil {
		b.Log.Error("action not recorded", "action", action, "err", err)
	}
}

func (b *Bot) say(ctx context.Context, to *tg.Message, html string, kb *botkit.Kb) error {
	var markup *tg.InlineKeyboardMarkup
	if kb != nil {
		markup = kb.Markup()
	}
	return b.Chat.Send(ctx, to.Chat.ID, to.MessageID, html, markup)
}

func userValue(id int64) string { return "<code>" + strconv.FormatInt(id, 10) + "</code>" }
