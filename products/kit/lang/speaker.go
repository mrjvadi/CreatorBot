package lang

import (
	"context"
	"fmt"
	"log/slog"
	"time"
)

// Speaker is how a bot that only serves its admins speaks to them: whether
// they choose a language now, the command menu with /lang while they do, and
// the menus and descriptions Telegram shows.
type Speaker struct {
	Bot     *Bot
	Users   Users // nil: nobody chooses
	API     any   // the Telegram client: Commander and Profiler, when it is one
	Profile Profile
	// On says the owner lets admins choose now.
	On func(context.Context) bool
	// Menu is the product's commands, without /lang.
	Menu func(context.Context) []Command
	// Chats are the chats of the people who run the bot.
	Chats func(context.Context) ([]int64, error)
	Log   *slog.Logger
}

// AdminSpeaker is the Speaker of a product bot: its descriptions are the
// "profile.description" and "profile.short" messages, on says the
// UserFeature switch is on, and the chats with their own menu are its admins'.
func AdminSpeaker[A any](s Speaker, on func(context.Context, string) bool,
	admins func(context.Context) ([]A, error), chat func(A) int64,
) Speaker {
	s.Profile = Profile{Description: "profile.description", Short: "profile.short"}
	s.On = func(ctx context.Context) bool { return on(ctx, UserFeature) }
	s.Chats = func(ctx context.Context) ([]int64, error) {
		list, err := admins(ctx)
		chats := make([]int64, len(list))
		for i, a := range list {
			chats[i] = chat(a)
		}
		return chats, err
	}
	return s
}

// MayChoose says admins choose their language now.
func (s Speaker) MayChoose(ctx context.Context) bool { return s.Users != nil && s.On(ctx) }

// Speaking is ctx in the language of user.
func (s Speaker) Speaking(ctx context.Context, user int64) context.Context {
	return With(ctx, s.Bot.For(ctx, s.Users, s.MayChoose(ctx), user))
}

// Offers says the language button and /lang are there now.
func (s Speaker) Offers(ctx context.Context) bool {
	return s.MayChoose(ctx) && len(s.Bot.Allowed(ctx)) > 1
}

// Commands is the menu: the product's, and /lang while it is offered.
func (s Speaker) Commands(ctx context.Context) []Command {
	cmds := s.Menu(ctx)
	if s.Offers(ctx) {
		cmds = append(cmds, Command{Name: "lang", Key: "command.lang"})
	}
	return cmds
}

// Watch publishes the menu at start and again whenever a switch or a language
// that changes it does. It returns when ctx ends.
func (s Speaker) Watch(ctx context.Context, every time.Duration) {
	Watch(ctx, every, func(ctx context.Context) string {
		return fmt.Sprint(s.Commands(ctx), s.Bot.Code(ctx), s.Bot.Allowed(ctx))
	}, s.Publish)
}

// Publish writes the command menu and the bot's descriptions in the bot's
// language (and, while admins choose, in each allowed one), and in the chat of
// an admin who chose another language, the menu in theirs.
func (s Speaker) Publish(ctx context.Context) {
	var perUser []Lang
	if s.MayChoose(ctx) {
		perUser = s.Bot.Allowed(ctx)
	}
	if api, ok := s.API.(Profiler); ok {
		if err := s.Bot.SetProfile(ctx, api, perUser, s.Profile); err != nil {
			s.Log.Info("set the bot's description", "err", err)
		}
	}
	api, ok := s.API.(Commander)
	if !ok {
		return
	}
	cmds := s.Commands(ctx)
	if err := s.Bot.SetCommands(ctx, api, perUser, cmds); err != nil {
		s.Log.Info("setMyCommands", "err", err)
	}
	if s.Users == nil {
		return
	}
	chats, err := s.Chats(ctx)
	if err != nil {
		return
	}
	if err := s.Bot.ChatMenus(ctx, s.Users, s.MayChoose(ctx), api, chats, cmds); err != nil {
		s.Log.Info("set the admins' menus", "err", err)
	}
}
