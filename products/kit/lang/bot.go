package lang

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"
)

// The settings rows of a bot's language, in the product's settings table, and
// the key of the feature that lets users choose.
const (
	SettingKey = "bot.lang"
	// AllowedKey holds the languages a user may choose, comma separated;
	// empty: all.
	AllowedKey = "bot.lang.allowed"
	// UserFeature is the kit/features key of "the user picks the language";
	// its default is off.
	UserFeature = "user_language"
)

// ErrUnknown is a language the program does not have, or one not allowed.
var ErrUnknown = errors.New("lang: unknown language")

const cacheTTL = 5 * time.Second

// Settings is the product's settings table; every product's store has these
// two.
type Settings interface {
	Settings(ctx context.Context) (map[string]string, error)
	SetSetting(ctx context.Context, key, value string) error
}

// BotOptions may be left empty.
type BotOptions struct {
	// Env is BOT_LANG as the bot was started: the first value only.
	Env string
	// Changed runs after Set and SetAllowed, to refresh the command lists.
	Changed func(context.Context)
	Log     *slog.Logger
	Now     func() time.Time
}

// Bot is the language of one bot instance, live without a restart. One process
// shares one Bot between its bot and its panel.
type Bot struct {
	Bundle *Bundle
	store  Settings
	o      BotOptions

	mu   sync.Mutex
	rows map[string]string
	read time.Time
}

// NewBot reads the bot's language. A valid Env is stored when nothing is yet,
// so a later start without it keeps the language; after that the setting is
// what counts.
func NewBot(ctx context.Context, b *Bundle, s Settings, o BotOptions) (*Bot, error) {
	if b == nil || s == nil {
		return nil, errors.New("lang: a bundle and a settings store are required")
	}
	if o.Log == nil {
		o.Log = slog.Default()
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	o.Env = strings.ToLower(strings.TrimSpace(o.Env))
	bot := &Bot{Bundle: b, store: s, o: o}
	if o.Env == "" {
		return bot, nil
	}
	if !b.Has(o.Env) {
		o.Log.Warn("BOT_LANG is not a language of this bot", "lang", o.Env)
		return bot, nil
	}
	rows, err := s.Settings(ctx)
	if err == nil && rows[SettingKey] == "" {
		err = s.SetSetting(ctx, SettingKey, o.Env)
	}
	if err != nil {
		o.Log.Warn("the first language could not be stored", "err", err)
	}
	return bot, nil
}

// settings are the rows, at most cacheTTL old; on a failed read the last known.
func (b *Bot) settings(ctx context.Context) map[string]string {
	now := b.o.Now()
	b.mu.Lock()
	rows, at := b.rows, b.read
	b.mu.Unlock()
	if !at.IsZero() && now.Sub(at) < cacheTTL {
		return rows
	}
	fresh, err := b.store.Settings(ctx)
	if err != nil {
		b.o.Log.Warn("the bot's language could not be read", "err", err)
		return rows
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.rows, b.read = map[string]string{SettingKey: fresh[SettingKey], AllowedKey: fresh[AllowedKey]}, now
	return b.rows
}

// Code is the bot's language: the stored setting, else BOT_LANG, else Persian.
func (b *Bot) Code(ctx context.Context) string {
	for _, c := range []string{b.settings(ctx)[SettingKey], b.o.Env} {
		if b.Bundle.Has(c) {
			return c
		}
	}
	return Default
}

// Printer of the language of ctx (With), else of the bot.
func (b *Bot) Printer(ctx context.Context) Printer {
	code, ok := From(ctx)
	if !ok {
		code = b.Code(ctx)
	}
	return b.Bundle.Printer(code)
}

// Set changes the bot's language.
func (b *Bot) Set(ctx context.Context, code string) error {
	if !b.Bundle.Has(code) {
		return ErrUnknown
	}
	return b.write(ctx, SettingKey, code)
}

// SetAllowed limits what a user may choose; no codes: every language.
func (b *Bot) SetAllowed(ctx context.Context, codes []string) error {
	if slices.ContainsFunc(codes, func(c string) bool { return !b.Bundle.Has(c) }) {
		return ErrUnknown
	}
	return b.write(ctx, AllowedKey, strings.Join(codes, ","))
}

func (b *Bot) write(ctx context.Context, key, value string) error {
	if err := b.store.SetSetting(ctx, key, value); err != nil {
		return err
	}
	b.mu.Lock()
	b.read = time.Time{}
	b.mu.Unlock()
	if b.o.Changed != nil {
		b.o.Changed(ctx)
	}
	return nil
}

// Allowed are the languages a user may choose, the bot's own always among them.
func (b *Bot) Allowed(ctx context.Context) []Lang {
	own, listed := b.Code(ctx), strings.Split(b.settings(ctx)[AllowedKey], ",")
	all := b.Bundle.Languages()
	if len(listed) == 1 && listed[0] == "" {
		return all
	}
	return slices.DeleteFunc(all, func(l Lang) bool { return l.Code != own && !slices.Contains(listed, l.Code) })
}

func (b *Bot) allows(ctx context.Context, code string) bool {
	return slices.ContainsFunc(b.Allowed(ctx), func(l Lang) bool { return l.Code == code })
}

// Users keeps what each user chose; PGUsers is one.
type Users interface {
	// UserLang is "" when the user has not chosen.
	UserLang(ctx context.Context, user int64) (string, error)
	// SetUserLang stores a choice; "" forgets it.
	SetUserLang(ctx context.Context, user int64, code string) error
}

// For is the language to speak to user: their choice while the feature is on
// (on) and the choice is still allowed, else the bot's. Broadcasts and notices
// ask it for every recipient.
func (b *Bot) For(ctx context.Context, users Users, on bool, user int64) string {
	if on && users != nil {
		code, err := users.UserLang(ctx, user)
		if err != nil {
			b.o.Log.Warn("a user's language could not be read", "err", err)
		}
		if code != "" && b.allows(ctx, code) {
			return code
		}
	}
	return b.Code(ctx)
}

// LangOf is For with its switch read at each call: what botcopy.Options.LangOf
// needs. on asks whether a feature is on (features.Service.On).
func (b *Bot) LangOf(users Users, on func(context.Context, string) bool) func(context.Context, int64) string {
	return func(ctx context.Context, user int64) string { return b.For(ctx, users, on(ctx, UserFeature), user) }
}

// Choose stores a user's choice from the allowed languages.
func (b *Bot) Choose(ctx context.Context, users Users, user int64, code string) error {
	if !b.allows(ctx, code) {
		return ErrUnknown
	}
	return users.SetUserLang(ctx, user, code)
}

// Suggest is the allowed language matching Telegram's language_code, to offer
// first; false when none does. It never chooses by itself.
func (b *Bot) Suggest(ctx context.Context, telegramCode string) (string, bool) {
	code, _, _ := strings.Cut(strings.ToLower(telegramCode), "-")
	return code, b.allows(ctx, code)
}
