package lang

import (
	"context"
	"errors"
	"time"

	"github.com/mrjvadi/platform-sdk-go/tg"
)

// ChooseWithMenu stores a user's pick and gives their chat its menu. Picking the
// bot's own language is going back to the default: the choice is forgotten and
// the chat's menu removed. api may be nil (no menus).
func (b *Bot) ChooseWithMenu(ctx context.Context, users Users, api Commander, user int64, code string, cmds []Command) error {
	back := code == b.Code(ctx)
	var err error
	if back {
		err = users.SetUserLang(ctx, user, "")
	} else {
		err = b.Choose(ctx, users, user, code)
	}
	if err != nil || api == nil {
		return err
	}
	if back {
		err = api.DeleteMyCommandsLang(ctx, tg.ScopeChat(user), "")
	} else {
		err = b.SetUserCommands(ctx, api, user, code, cmds)
	}
	if err != nil {
		b.o.Log.Info("a user's commands could not be set", "err", err)
	}
	return nil
}

// ChatMenus matches the own menu of each chat to its user's language, when the
// menus are published: set while they chose another than the bot's, removed
// otherwise. on says users choose now.
func (b *Bot) ChatMenus(ctx context.Context, users Users, on bool, api Commander, chats []int64, cmds []Command) error {
	var errs []error
	own := b.Code(ctx)
	for _, chat := range chats {
		if code := b.For(ctx, users, on, chat); code != own {
			errs = append(errs, b.SetUserCommands(ctx, api, chat, code, cmds))
		} else {
			errs = append(errs, api.DeleteMyCommandsLang(ctx, tg.ScopeChat(chat), ""))
		}
	}
	return errors.Join(errs...)
}

// Picker is one button per language a user may choose, the current one marked;
// its callback data is prefix + ":" + code.
func (b *Bot) Picker(ctx context.Context, current, prefix string) [][]tg.InlineKeyboardButton {
	var rows [][]tg.InlineKeyboardButton
	for _, l := range b.Allowed(ctx) {
		name := l.Name
		if l.Code == current {
			name = "✅ " + name
		}
		rows = append(rows, []tg.InlineKeyboardButton{{Text: name, CallbackData: prefix + ":" + l.Code}})
	}
	return rows
}

// Watch publishes the command menus at start and again whenever state, what
// they depend on, changes. It returns when ctx ends.
func Watch(ctx context.Context, every time.Duration, state func(context.Context) string, publish func(context.Context)) {
	published := ""
	for {
		if now := state(ctx); now != published {
			published = now
			publish(ctx)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(every):
		}
	}
}
