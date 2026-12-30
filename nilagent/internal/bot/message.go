package bot

import (
	"context"
	"strings"

	"github.com/mrjvadi/platform-sdk-go/botkit"
	"github.com/mrjvadi/platform-sdk-go/tg"
	"github.com/mrjvadi/products/kit/updateloop"
)

func escape(s string) string { return botkit.Esc(s) }

// message routes one message of a person.
func (b *Bot) message(base, ctx context.Context, m *tg.Message) error {
	text := messageText(m)
	command := updateloop.Command(text)
	if command != "" && !forUs(text, b.identity().Username) {
		return nil
	}
	v, ok, err := b.admit(ctx, *m.From, m.Chat, command)
	if err != nil || !ok {
		return err
	}
	if command == "start" && strings.HasSuffix(strings.TrimSpace(text), " memory") {
		command = "memory"
	}
	if command == "start" {
		_, payload, _ := strings.Cut(strings.TrimSpace(text), " ")
		if done, err := b.started(ctx, v, payload); done || err != nil {
			return err
		}
	}
	if command != "" {
		b.memo.change(v.talk(), b.c.Now(), func(k *kept) { k.editing = 0 })
		return b.command(ctx, v, command)
	}
	if done, err := b.taken(base, ctx, v, m, text); done || err != nil {
		return err
	}
	return b.question(base, ctx, v, m, strings.TrimSpace(text))
}

// taken is a message that is no question: a correction being waited for, or an
// owner's management.
func (b *Bot) taken(base, ctx context.Context, v visit, m *tg.Message, text string) (bool, error) {
	if done, err := b.correct(ctx, v, text); done || err != nil {
		return done, err
	}
	return b.manage(base, ctx, v, m)
}

// forUs refuses a "/word@another" command.
func forUs(text, username string) bool {
	first, _, _ := strings.Cut(strings.TrimSpace(text), " ")
	_, at, has := strings.Cut(first, "@")
	return !has || strings.EqualFold(at, username)
}

func (b *Bot) command(ctx context.Context, v visit, command string) error {
	switch command {
	case "start":
		return b.start(ctx, v, 0)
	case "ops":
		return b.manageMenu(ctx, v)
	case "new":
		return b.fresh(ctx, v)
	case "stop":
		b.lanes.stop(v.talk())
		return nil
	case "memory":
		return private(v, func() error { return b.memoryScreen(ctx, v, 0, 0) })
	case "reminders":
		return private(v, func() error { return b.remindersScreen(ctx, v, 0) })
	case "settings":
		return private(v, func() error { return b.settingsScreen(ctx, v, 0) })
	}
	return b.help(ctx, v, 0)
}

// private runs f in a person's own chat only: the screens show their data.
func private(v visit, f func() error) error {
	if !v.private {
		return nil
	}
	return f()
}

func messageText(m *tg.Message) string {
	if m.Text != "" {
		return m.Text
	}
	return m.Caption
}
