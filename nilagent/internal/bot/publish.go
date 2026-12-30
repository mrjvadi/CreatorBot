package bot

import (
	"context"

	"github.com/mrjvadi/platform-sdk-go/tg"
)

// publish sets the command menu and the descriptions in both languages; the
// descriptions only when they changed, as Telegram limits how often.
func (b *Bot) publish(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, quickTimeout)
	defer cancel()
	// "" is the menu of every language without one of its own: Persian.
	for _, l := range []struct{ code, words string }{{"", "fa"}, {"en", "en"}} {
		t := b.c.Words.Printer(l.words).T
		var cmds []tg.BotCommand
		for _, c := range []string{"start", "new", "memory", "reminders", "settings"} {
			cmds = append(cmds, tg.BotCommand{Command: c, Description: t("command." + c)})
		}
		if err := b.c.TG.SetMyCommandsLang(ctx, tg.ScopeDefault(), l.code, cmds); err != nil {
			b.c.Log.Info("setMyCommands", "err", err)
		}
		group := []tg.BotCommand{}
		for _, c := range []string{"help", "nil", "stop", "new"} {
			group = append(group, tg.BotCommand{Command: c, Description: t("command." + c)})
		}
		if err := b.c.TG.SetMyCommandsLang(ctx, tg.BotCommandScope{Type: "all_group_chats"}, l.code, group); err != nil {
			b.c.Log.Info("setMyCommands", "err", err)
		}
		b.describe(ctx, l.code, t("profile.description"), t("profile.short"))
	}
}

func (b *Bot) describe(ctx context.Context, code, long, short string) {
	if got, err := b.c.TG.GetMyDescription(ctx, code); err == nil && got != long {
		if err := b.c.TG.SetMyDescription(ctx, code, long); err != nil {
			b.c.Log.Info("setMyDescription", "err", err)
		}
	}
	if got, err := b.c.TG.GetMyShortDescription(ctx, code); err == nil && got != short {
		if err := b.c.TG.SetMyShortDescription(ctx, code, short); err != nil {
			b.c.Log.Info("setMyShortDescription", "err", err)
		}
	}
}
