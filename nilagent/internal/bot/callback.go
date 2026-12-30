package bot

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/mrjvadi/platform-sdk-go/tg"
	"github.com/mrjvadi/products/kit/lang"

	"github.com/mrjvadi/nilagent/internal/store"
)

// callback routes one button press. Every press is answered at once.
func (b *Bot) callback(base, ctx context.Context, q *tg.CallbackQuery) error {
	// The buttons of answers and wishes say their own notice.
	quiet := !own(q.Data)
	if quiet {
		b.toast(ctx, q, "")
	}
	// A press never starts a stranger's line again: it is admitted like a
	// message.
	v, ok, err := b.pressVisit(ctx, q)
	if err != nil || !ok {
		return err
	}
	if handled, err := b.answerPress(base, ctx, v, q); handled {
		return err
	}
	name, arg, _ := strings.Cut(q.Data, ":")
	edit := q.Message.MessageID
	switch name {
	case "stop", "jstop", "cb":
		return b.halt(ctx, v, q, name)
	case "wh", "wp", "wt", "wcancel":
		return b.wishPress(ctx, v, q)
	case "op", "opy", "opn":
		return b.managePress(base, ctx, v, edit, name, arg)
	case "retry":
		return b.retry(base, ctx, v)
	case "ex":
		return b.example(base, ctx, v, arg)
	case "again":
		id, _ := strconv.ParseInt(arg, 10, 64)
		return b.again(base, ctx, v, id)
	case "rqok", "rqdel":
		return b.keptPress(ctx, v, edit, name, arg)
	}
	if v.group != nil {
		return b.groupPressed(ctx, v, edit, name, arg)
	}
	return b.screenPress(ctx, v, edit, name, arg)
}

// halt takes the presses that end here: it stops the person's own run, or with
// "jstop" their own files, and "cb" is an operator's own button.
func (b *Bot) halt(ctx context.Context, v visit, q *tg.CallbackQuery, name string) error {
	switch name {
	case "cb":
		return b.ownPress(ctx, v, q)
	case "jstop":
		b.moving.stop(store.Talk{User: v.user.ID})
	default:
		b.lanes.stop(v.talk())
	}
	return nil
}

// groupPressed takes the buttons a group has.
func (b *Bot) groupPressed(ctx context.Context, v visit, edit int64, name, arg string) error {
	switch name {
	case "g":
		return b.groupPress(ctx, v, edit, arg)
	case "ok", "no":
		return b.confirmed(ctx, v, edit, arg, name == "ok")
	}
	return nil
}

// own reports a button that answers its press itself.
func own(data string) bool {
	name, _, _ := strings.Cut(data, ":")
	return slices.Contains([]string{"more", "less", "fresh", "nx", "wh", "wp", "wt", "wcancel"}, name)
}

// pressVisit admits whoever pressed, as a message of theirs would be.
func (b *Bot) pressVisit(ctx context.Context, q *tg.CallbackQuery) (visit, bool, error) {
	switch chat := q.Message.Chat; {
	case isGroup(chat.Type):
		v, ok, err := b.groupVisit(ctx, q.From, chat)
		v.reply = q.Message.MessageID
		return v, ok, err
	case chat.Type == "private":
		return b.admit(ctx, q.From, chat, "")
	}
	return visit{}, false, nil
}

func (b *Bot) example(base, ctx context.Context, v visit, name string) error {
	if !slices.Contains(b.examples(v), name) {
		return nil
	}
	return b.submit(base, ctx, v, request{text: v.words.T("example." + name + ".ask")})
}

func (b *Bot) screenPress(ctx context.Context, v visit, edit int64, name, arg string) error {
	n, _ := strconv.Atoi(arg)
	switch name {
	case "home":
		return b.start(ctx, v, edit)
	case "help":
		return b.help(ctx, v, edit)
	case "set":
		return b.settingsScreen(ctx, v, edit)
	case "len", "lng":
		return b.choose(ctx, v, edit, name, arg)
	case "mem":
		return b.memoryScreen(ctx, v, edit, n)
	case "fdel", "fedit":
		return b.factPress(ctx, v, edit, name, arg)
	case "learn":
		return b.setLearning(ctx, v, edit, arg == "on")
	case "brief":
		return b.briefPress(ctx, v, edit, arg)
	case "mdel":
		return b.deleteMemory(ctx, v, edit, arg)
	case "mclear":
		return b.confirmClear(ctx, v, edit)
	case "mclear!":
		return b.clearMemory(ctx, v, edit)
	case "ok", "no":
		return b.confirmed(ctx, v, edit, arg, name == "ok")
	}
	return b.reminderPress(ctx, v, edit, name, n)
}

func (b *Bot) reminderPress(ctx context.Context, v visit, edit int64, name string, n int) error {
	switch name {
	case "rq":
		return b.requestScreen(ctx, v, edit, false)
	case "rqx":
		return b.dropRequest(ctx, v, edit, strconv.Itoa(n), false)
	case "rem":
		return b.remindersScreen(ctx, v, edit)
	case "rdel":
		if err := b.c.Store.CancelReminder(ctx, v.user.ID, int64(n)); err != nil && !errors.Is(err, store.ErrNotFound) {
			return err
		}
		return b.remindersScreen(ctx, v, edit)
	}
	return nil
}

func (b *Bot) deleteMemory(ctx context.Context, v visit, edit int64, arg string) error {
	idText, fromText, _ := strings.Cut(arg, ":")
	id, err := strconv.ParseInt(idText, 10, 64)
	if err != nil || id <= 0 {
		return nil //nolint:nilerr // a forged button does nothing
	}
	from, _ := strconv.Atoi(fromText)
	if err := b.c.Store.ForgetMemory(ctx, v.user.ID, id); err != nil && !errors.Is(err, store.ErrNotFound) {
		return err
	}
	return b.memoryScreen(ctx, v, edit, from)
}

func (b *Bot) clearMemory(ctx context.Context, v visit, edit int64) error {
	talk := v.talk()
	b.lanes.stop(talk)
	b.memo.drop(talk)
	b.side.erased(v.user.ID)
	if err := errors.Join(b.c.Store.ForgetMemory(ctx, v.user.ID, 0), b.c.Store.ForgetFact(ctx, v.user.ID, 0), b.c.Store.Forget(ctx, talk)); err != nil {
		return err
	}
	return b.show(ctx, v.chat, edit, escape(v.words.T("memory.cleared", lang.V{})), nil)
}

func (b *Bot) choose(ctx context.Context, v visit, edit int64, what, value string) error {
	speak, length := v.person.Lang, v.person.Length
	switch {
	case what == "len" && slices.Contains([]string{"short", "normal", "long"}, value):
		length = strings.TrimPrefix(value, "normal")
	case what == "lng" && slices.Contains([]string{"auto", "fa", "en"}, value):
		speak = strings.TrimPrefix(value, "auto")
	default:
		return nil
	}
	if err := b.c.Store.Choose(ctx, v.user.ID, speak, length); err != nil {
		return err
	}
	v.person.Lang, v.person.Length = speak, length
	v.words = b.c.Words.Printer(screenLang(v.set, v.person))
	return b.settingsScreen(ctx, v, edit)
}
