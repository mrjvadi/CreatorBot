package groupbot

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/mrjvadi/platform-sdk-go/botkit"
	"github.com/mrjvadi/platform-sdk-go/tg"
	"github.com/mrjvadi/products/kit/lang"

	"github.com/mrjvadi/monitor/internal/creator"
	"github.com/mrjvadi/monitor/internal/store"
	"github.com/mrjvadi/monitor/internal/switches"
)

// maxBots is how many bots one answer shows.
const maxBots = 8

func (b *Bot) commands() map[string]func(context.Context, request) error {
	return map[string]func(context.Context, request) error{
		"help": b.help, "start": b.help, "status": b.status, "errors": b.errorList,
		"check": b.check, "bot": b.one, "forget": b.forgetCommand,
	}
}

func (b *Bot) help(ctx context.Context, r request) error {
	return b.say(ctx, r.msg, b.Lang.T("bot.help"), nil)
}

// target is the person /check is about: the one replied to, or the id or
// @username given. ok is false when the answer was already sent.
func (b *Bot) target(ctx context.Context, r request) (int64, bool, error) {
	if reply := r.msg.ReplyToMessage; r.arg == "" && reply != nil {
		if anonymous(reply) || reply.From.IsBot {
			return 0, false, b.say(ctx, r.msg, b.Lang.T("bot.anonymous"), nil)
		}
		return reply.From.ID, true, nil
	}
	if name, is := strings.CutPrefix(r.arg, "@"); is {
		id, err := b.Store.UserByName(ctx, name)
		if errors.Is(err, store.ErrNotFound) {
			return 0, false, b.say(ctx, r.msg, b.Lang.T("bot.unknownuser", lang.V{"name": botkit.Esc(r.arg)}), nil)
		}
		return id, err == nil, err
	}
	id, err := strconv.ParseInt(r.arg, 10, 64)
	if err != nil || id <= 0 {
		return 0, false, b.say(ctx, r.msg, b.Lang.T("bot.usage.check"), nil)
	}
	return id, true, nil
}

func (b *Bot) check(ctx context.Context, r request) error {
	if !r.on.On(switches.Check) {
		return nil
	}
	user, ok, err := b.target(ctx, r)
	if !ok {
		return err
	}
	bots, err := b.Directory.Bots(ctx, user)
	if err != nil {
		b.Log.Warn("creator did not answer", "err", err)
		return b.say(ctx, r.msg, b.Lang.T("bot.nocreator"), nil)
	}
	if len(bots) == 0 {
		return b.say(ctx, r.msg, b.Lang.T("bot.nobots"), nil)
	}
	text := []string{b.Lang.T("bot.owner", lang.V{"user": userValue(user), "count": len(bots)})}
	kb := botkit.NewKb()
	for _, bot := range bots[:min(len(bots), maxBots)] {
		card, err := b.card(ctx, bot)
		if err != nil {
			return err
		}
		text = append(text, card)
		v := lang.V{"name": title(bot)}
		kb.Row(botkit.Btn(b.Lang.T("btn.bot", v), "b:"+bot.ID))
		var tools []tg.InlineKeyboardButton
		if r.on.On(switches.Test) {
			tools = append(tools, botkit.Btn(b.Lang.T("btn.test", v), "t:"+bot.ID))
		}
		if r.on.On(switches.Restart) {
			tools = append(tools, botkit.Btn(b.Lang.T("btn.restart", v), "w:"+bot.ID))
		}
		if len(tools) > 0 {
			kb.Row(tools...)
		}
	}
	if len(bots) > maxBots {
		text = append(text, b.Lang.T("bot.more", lang.V{"count": len(bots) - maxBots}))
	}
	return b.say(ctx, r.msg, strings.Join(text, "\n\n"), kb)
}

// one answers /bot with an id, or with a name creator can search.
func (b *Bot) one(ctx context.Context, r request) error {
	if r.arg == "" {
		return b.say(ctx, r.msg, b.Lang.T("bot.usage.bot"), nil)
	}
	found, err := b.lookup(ctx, r.arg)
	if err != nil {
		b.Log.Warn("creator did not answer", "err", err)
		return b.say(ctx, r.msg, b.Lang.T("bot.nocreator"), nil)
	}
	if len(found) == 0 {
		return b.say(ctx, r.msg, b.Lang.T("bot.notfound"), nil)
	}
	kb := botkit.NewKb()
	cards := make([]string, 0, len(found))
	for _, bot := range found {
		card, err := b.card(ctx, bot)
		if err != nil {
			return err
		}
		cards = append(cards, card)
		kb.Row(botkit.Btn(b.Lang.T("btn.bot", lang.V{"name": title(bot)}), "b:"+bot.ID))
	}
	return b.say(ctx, r.msg, strings.Join(cards, "\n\n"), kb)
}

func (b *Bot) lookup(ctx context.Context, arg string) ([]creator.Bot, error) {
	if strings.HasPrefix(arg, "inst:") || strings.HasPrefix(arg, "inst_") {
		bot, err := b.Directory.Bot(ctx, arg)
		if err != nil {
			return nil, err
		}
		return []creator.Bot{bot}, nil
	}
	found, err := b.Directory.Find(ctx, strings.TrimPrefix(arg, "@"))
	return slices.Clip(found[:min(len(found), maxBots)]), err
}
