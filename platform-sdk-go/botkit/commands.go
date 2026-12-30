package botkit

import (
	"context"

	"github.com/mrjvadi/platform-sdk-go/tg"
)

// StandardCommands are the three commands every platform bot registers
// (style guide §7): start, help, cancel.
func StandardCommands() []tg.BotCommand {
	return []tg.BotCommand{
		{Command: "start", Description: "منوی اصلی"},
		{Command: "help", Description: "راهنما"},
		{Command: "cancel", Description: "لغو کار فعلی"},
	}
}

// SetCommands registers the command menu with Telegram: start, help, cancel,
// then extra (the bot's own parameterless commands). Call it once at startup,
// before or after Run; a failure is returned, not fatal.
func (b *Bot) SetCommands(ctx context.Context, extra ...tg.BotCommand) error {
	return b.cfg.Client.SetMyCommands(ctx, append(StandardCommands(), extra...))
}

// SetCommandsForChat registers a command menu for one chat only (Bot API scope
// "chat"): start, help, cancel, then extra. Use it to give admins a longer menu
// in their own private chat while everyone else keeps the default one from
// SetCommands. A failure is returned, not fatal.
func (b *Bot) SetCommandsForChat(ctx context.Context, chatID int64, extra ...tg.BotCommand) error {
	return b.cfg.Client.SetMyCommandsForChat(ctx, chatID, append(StandardCommands(), extra...))
}

// DeleteCommandsForChat removes that chat's own menu; it falls back to the
// default one. Call it when an admin is removed.
func (b *Bot) DeleteCommandsForChat(ctx context.Context, chatID int64) error {
	return b.cfg.Client.DeleteMyCommandsForChat(ctx, chatID)
}
