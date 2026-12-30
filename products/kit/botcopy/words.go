// Package botcopy is what the products' own botcopy packages share: the words
// of one bot (a kit/bottext Book with the values every text may use), the
// notices sent outside a conversation, and the settings earlier releases kept
// words in. Each product declares its own texts and keeps its own rules.
package botcopy

import (
	"cmp"
	"context"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mrjvadi/products/kit/bottext"
	"github.com/mrjvadi/products/kit/lang"
)

// Options may be left empty.
type Options struct {
	Keys bottext.Keys // fills {{service.key}}
	Log  *slog.Logger
	// BotName is {bot_name}.
	BotName string
	Now     func() time.Time
	// Lang is the bot's language and catalogues; nil: Persian.
	Lang *lang.Bot
	// LangOf is the language of one chat (lang.Bot.For), for a message sent
	// outside that user's update; nil: the bot's.
	LangOf func(ctx context.Context, chat int64) string
	// Shown is bottext.Options.Shown.
	Shown func(ctx context.Context, button string) bool
	// OwnButtons is bottext.Options.OwnButtons.
	OwnButtons func(ctx context.Context) bool
	// Emoji is bottext.Options.Emoji.
	Emoji func(ctx context.Context) bool
}

// Copy is the bot's words: the Book plus the values every text may use.
type Copy struct {
	*bottext.Book
	name   string
	now    func() time.Time
	cat    *lang.Bundle
	bot    *lang.Bot
	langOf func(ctx context.Context, chat int64) string
}

// New builds the Copy of a declaration over store.
func New(reg bottext.Registry, store bottext.Store, o Options) (*Copy, error) {
	opts := bottext.Options{Keys: o.Keys, Log: o.Log, BotName: o.BotName, Shown: o.Shown, OwnButtons: o.OwnButtons, Emoji: o.Emoji}
	cat := lang.Kit()
	if o.Lang != nil {
		cat = o.Lang.Bundle
		opts.Catalogue, opts.Language = o.Lang.Bundle, o.Lang.Code
	}
	book, err := bottext.New(reg, store, opts)
	if err != nil {
		return nil, err
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	return &Copy{Book: book, name: o.BotName, now: o.Now, cat: cat, bot: o.Lang, langOf: o.LangOf}, nil
}

// PanelStore keeps what the texts page saves: in pool, or in memory when there
// is none (tests).
func PanelStore(pool *pgxpool.Pool) bottext.Store {
	if pool == nil {
		return bottext.NewMemStore(time.Now)
	}
	return bottext.NewPGStore(pool)
}

type personKey struct{}

type person struct{ first, username string }

// WithPerson puts who a message is for into ctx, for {first_name} and
// {username}.
func WithPerson(ctx context.Context, first, username string) context.Context {
	return context.WithValue(ctx, personKey{}, person{first, username})
}

// in puts the language of chat into ctx, unless ctx already says one.
func (c *Copy) in(ctx context.Context, chat int64) context.Context {
	if _, ok := lang.From(ctx); ok {
		return ctx
	}
	switch {
	case c.langOf != nil && chat != 0:
		return lang.With(ctx, c.langOf(ctx, chat))
	case c.bot != nil:
		return lang.With(ctx, c.bot.Code(ctx))
	}
	return ctx
}

const msgPrefix = "\x01m:"

// Msg is a value of a notice that is itself a catalogue message: it is written
// in the language of whoever the notice goes to.
func Msg(key string) string { return msgPrefix + key }

const (
	numPrefix   = "\x01n:"
	clockPrefix = "\x01c:"
	datePrefix  = "\x01d:"
)

// Num is a number of a notice, written in the reader's digits.
func Num(n int) string { return numPrefix + strconv.Itoa(n) }

// Clock is the time of day of t, written in the reader's digits.
func Clock(t time.Time) string { return clockPrefix + strconv.FormatInt(t.Unix(), 10) }

// DateTime is t as the reader writes a date and a time.
func DateTime(t time.Time) string { return datePrefix + strconv.FormatInt(t.Unix(), 10) }

// written is a marked value of a notice in words' language; any other value is
// left as it is.
func written(words lang.Printer, v string) string {
	if key, ok := strings.CutPrefix(v, msgPrefix); ok {
		return words.T(key)
	}
	for prefix, write := range map[string]func(int64) string{
		numPrefix:   words.Int,
		clockPrefix: func(n int64) string { return words.Time(time.Unix(n, 0)) },
		datePrefix:  func(n int64) string { return words.DateTime(time.Unix(n, 0)) },
	} {
		if number, ok := strings.CutPrefix(v, prefix); ok {
			if n, err := strconv.ParseInt(number, 10, 64); err == nil {
				return write(n)
			}
		}
	}
	return v
}

// Values are extra plus the values every text may use, written in the language
// of the chat. A value of extra wins (a text's own {time} is its wait, not the
// clock).
func (c *Copy) Values(ctx context.Context, chat int64, extra bottext.Values) bottext.Values {
	p, _ := ctx.Value(personKey{}).(person)
	code, _ := lang.From(c.in(ctx, chat))
	words := c.cat.Printer(code)
	now := c.now()
	out := bottext.Values{
		"first_name": p.first, "username": p.username, "bot_name": cmp.Or(c.name, words.T("botcopy.bot_name")),
		"user_id": strconv.FormatInt(chat, 10),
		"date":    words.Date(now), "time": words.Time(now),
	}
	for k, v := range extra {
		out[k] = written(words, v)
	}
	return out
}

// Say sends the text of key to chat through send, falling back to the default
// wording when Telegram refuses the owner's.
func (c *Copy) Say(ctx context.Context, chat int64, key string, extra bottext.Values, send func(html string) error) error {
	ctx = c.in(ctx, chat)
	return c.Send(ctx, key, c.Values(ctx, chat, extra), send)
}

// HTML is the text of key as Telegram HTML, for a place that cannot retry (a
// part of a longer message).
func (c *Copy) HTML(ctx context.Context, chat int64, key string, extra bottext.Values) string {
	ctx = c.in(ctx, chat)
	r, err := c.Render(ctx, key, c.Values(ctx, chat, extra))
	if err != nil {
		return ""
	}
	return r.HTML
}

// Words is the text of key without styles, for a toast.
func (c *Copy) Words(ctx context.Context, key string, extra bottext.Values) string {
	s, err := c.Plain(ctx, key, c.Values(ctx, 0, extra))
	if err != nil {
		return ""
	}
	return s
}

// Button is the label in force of a declared button.
func (c *Copy) Button(ctx context.Context, key string) string {
	label, _ := c.Label(ctx, key)
	return label
}

// Pressed carries out the press of an owner's button: open for one that leads
// to a screen, send for one that says a message. It is false for data that is
// no such button, or one that does nothing now.
func (c *Copy) Pressed(ctx context.Context, chat int64, data string, open func(screen string), send func(html string) error) (bool, error) {
	a, ok := c.Own(ctx, data)
	switch {
	case !ok:
		return false, nil
	case a.Kind == bottext.OwnScreen:
		open(a.Screen)
		return true, nil
	}
	return true, c.SayOwn(ctx, chat, a.ID, send)
}

// SayOwn sends the message of an owner's own button to chat.
func (c *Copy) SayOwn(ctx context.Context, chat int64, id string, send func(html string) error) error {
	ctx = c.in(ctx, chat)
	return c.SendOwn(ctx, id, c.Values(ctx, chat, nil), send)
}
