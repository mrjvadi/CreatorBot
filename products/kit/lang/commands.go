package lang

import (
	"context"
	"errors"

	"github.com/mrjvadi/platform-sdk-go/tg"
)

// Command is one entry of the command menu; Key is its description's message.
type Command struct{ Name, Key string }

// Commander is the Bot API calls; *tg.Client implements it.
type Commander interface {
	SetMyCommandsLang(ctx context.Context, scope tg.BotCommandScope, languageCode string, cmds []tg.BotCommand) error
	DeleteMyCommandsLang(ctx context.Context, scope tg.BotCommandScope, languageCode string) error
}

// Menu is cmds with their descriptions in code.
func (b *Bundle) Menu(code string, cmds []Command) []tg.BotCommand {
	p := b.Printer(code)
	out := make([]tg.BotCommand, len(cmds))
	for i, c := range cmds {
		out[i] = tg.BotCommand{Command: c.Name, Description: p.T(c.Key)}
	}
	return out
}

// SetCommands sets the default menu in the bot's language. Telegram picks a
// menu by the language of the user's app, so while users do not choose
// (perUser nil) every per-language menu is removed and all see the bot's
// language; while they do, each allowed language gets its own menu. Call it at
// start and whenever the language, the allowed list or the feature changes.
func (b *Bot) SetCommands(ctx context.Context, api Commander, perUser []Lang, cmds []Command) error {
	scope := tg.ScopeDefault()
	errs := []error{api.SetMyCommandsLang(ctx, scope, "", b.Bundle.Menu(b.Code(ctx), cmds))}
	wanted := map[string]bool{}
	for _, l := range perUser {
		wanted[l.Code] = true
	}
	for _, l := range b.Bundle.Languages() {
		if len(l.Code) != 2 {
			continue // Telegram takes ISO 639-1 codes only
		}
		if wanted[l.Code] {
			errs = append(errs, api.SetMyCommandsLang(ctx, scope, l.Code, b.Bundle.Menu(l.Code, cmds)))
		} else {
			errs = append(errs, api.DeleteMyCommandsLang(ctx, scope, l.Code))
		}
	}
	return errors.Join(errs...)
}

// SetUserCommands gives one private chat the menu of the language its user
// chose; a chat's menu wins over every default one.
func (b *Bot) SetUserCommands(ctx context.Context, api Commander, user int64, code string, cmds []Command) error {
	return api.SetMyCommandsLang(ctx, tg.ScopeChat(user), "", b.Bundle.Menu(code, cmds))
}
