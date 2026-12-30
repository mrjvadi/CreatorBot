package bot

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/mrjvadi/platform-sdk-go/botkit"
	"github.com/mrjvadi/platform-sdk-go/botkit/page"
	"github.com/mrjvadi/platform-sdk-go/tg"
	"github.com/mrjvadi/products/kit/lang"

	"github.com/mrjvadi/nilagent/internal/profile"
	"github.com/mrjvadi/nilagent/internal/store"
)

// known is one line of the memory screen: a fact Nil learned or a memory the
// person asked for.
type known struct {
	text    string
	id      int64
	learned bool
}

func (b *Bot) knownList(ctx context.Context, v visit) ([]known, error) {
	facts, err := b.c.Store.Facts(ctx, v.user.ID, b.c.Now())
	if err != nil {
		return nil, err
	}
	memories, err := b.c.Store.Memories(ctx, v.user.ID)
	if err != nil {
		return nil, err
	}
	out := []known{}
	for _, f := range facts {
		out = append(out, known{v.words.T("kind."+f.Kind) + ": " + f.Value, f.ID, true})
	}
	for _, m := range memories {
		out = append(out, known{m.Content, m.ID, false})
	}
	return out, nil
}

// memoryScreen is everything kept about the person: they can see it, put it
// right, delete it and stop the learning. It is only ever shown in private.
func (b *Bot) memoryScreen(ctx context.Context, v visit, edit int64, from int) error {
	t := v.words.T
	b.memo.change(v.talk(), b.c.Now(), func(k *kept) { k.editing = 0 })
	home := botkit.Btn(t("button.home"), "home")
	sc := page.New("📌", t("memory.title"))
	if !v.set.Features.Memory && !v.set.Features.LearnProfile {
		return b.show(ctx, v.chat, edit, sc.Text(t("memory.off")).HTML(), b.keys(ctx, v, "memory", botkit.NewKb().Row(home)))
	}
	list, err := b.knownList(ctx, v)
	if err != nil {
		return err
	}
	kb := botkit.NewKb()
	items := []page.Item{}
	from = max(0, min(from, (max(len(list), 1)-1)/perPage*perPage))
	for i, k := range list[from:min(from+perPage, len(list))] {
		n := from + i + 1
		items = append(items, page.Item{Name: strconv.Itoa(n), Facts: []string{k.text}})
		kb.Pack(knownButtons(v, k, n, from)...)
	}
	if len(list) == 0 {
		sc.Text(t("memory.empty"))
	} else {
		sc.List(items...)
	}
	pager(kb, v, "mem:", from, len(list))
	if v.set.Features.LearnProfile {
		learningRow(v, sc, kb)
	}
	if len(list) > 0 {
		kb.Row(botkit.Btn(t("memory.clear"), "mclear"))
	}
	kb.Row(home)
	return b.show(ctx, v.chat, edit, sc.HTML(), b.keys(ctx, v, "memory", kb))
}

func learningRow(v visit, sc *page.Page, kb *botkit.Kb) {
	state, press := "memory.learning.on", botkit.Btn(v.words.T("memory.pause"), "learn:off")
	if !v.person.Learning {
		state, press = "memory.learning.off", botkit.Btn(v.words.T("memory.resume"), "learn:on")
	}
	sc.Note(v.words.T(state))
	kb.Row(press)
}

func knownButtons(v visit, k known, n, from int) []tg.InlineKeyboardButton {
	tail := itoa(k.id) + ":" + strconv.Itoa(from)
	remove := v.words.T("memory.delete", lang.V{"n": n})
	if !k.learned {
		return []tg.InlineKeyboardButton{botkit.Btn(remove, "mdel:"+tail)}
	}
	return []tg.InlineKeyboardButton{botkit.Btn(remove, "fdel:"+tail), botkit.Btn(v.words.T("memory.edit", lang.V{"n": n}), "fedit:"+tail)}
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

// factPress deletes a learned fact, or asks for its right value.
func (b *Bot) factPress(ctx context.Context, v visit, edit int64, name, arg string) error {
	idText, fromText, _ := strings.Cut(arg, ":")
	id, err := strconv.ParseInt(idText, 10, 64)
	if err != nil || id <= 0 {
		return nil //nolint:nilerr // a forged button does nothing
	}
	from, _ := strconv.Atoi(fromText)
	if name == "fdel" {
		if err := b.c.Store.ForgetFact(ctx, v.user.ID, id); err != nil && !errors.Is(err, store.ErrNotFound) {
			return err
		}
		return b.memoryScreen(ctx, v, edit, from)
	}
	b.memo.change(v.talk(), b.c.Now(), func(k *kept) { k.editing = id })
	kb := botkit.NewKb().Row(botkit.Btn(v.words.T("confirm.no"), "mem:0"))
	return b.show(ctx, v.chat, edit, escape(v.words.T("memory.editing")), b.keys(ctx, v, "correcting", kb))
}

// correct takes the person's next message as the right value of the fact they
// chose to change, and reports whether there was one.
func (b *Bot) correct(ctx context.Context, v visit, text string) (bool, error) {
	id := b.memo.get(v.talk(), b.c.Now()).editing
	if id == 0 || !v.private {
		return false, nil
	}
	b.memo.change(v.talk(), b.c.Now(), func(k *kept) { k.editing = 0 })
	facts, err := b.c.Store.Facts(ctx, v.user.ID, b.c.Now())
	if err != nil {
		return true, err
	}
	i := slices.IndexFunc(facts, func(f profile.Fact) bool { return f.ID == id })
	value := strings.TrimSpace(text)
	if i < 0 || !profile.Allowed(facts[i].Kind, value) {
		return true, b.line(ctx, v, v.words.T("memory.rejected"))
	}
	if err := b.c.Store.CorrectFact(ctx, v.user.ID, id, value, b.c.Now()); err != nil {
		return true, err
	}
	return true, b.memoryScreen(ctx, v, 0, 0)
}

func (b *Bot) setLearning(ctx context.Context, v visit, edit int64, on bool) error {
	if err := b.c.Store.SetLearning(ctx, v.user.ID, on); err != nil {
		return err
	}
	v.person.Learning = on
	return b.memoryScreen(ctx, v, edit, 0)
}

// whatIsKnown answers "what do you know about me": the screen in private, a way
// there in a group, where nothing of it is said.
func (b *Bot) whatIsKnown(ctx context.Context, v visit) error {
	if v.private {
		return b.memoryScreen(ctx, v, 0, 0)
	}
	kb := botkit.NewKb().Row(botkit.URLBtn(v.words.T("know.button"), "https://t.me/"+b.identity().Username+"?start=memory"))
	_, err := b.sendReply(ctx, v, escape(v.words.T("know.group")), b.keys(ctx, v, "know", kb))
	return err
}

// briefPress switches the daily brief: "off" or the hour.
func (b *Bot) briefPress(ctx context.Context, v visit, edit int64, arg string) error {
	on, hour := false, v.person.BriefHour
	if arg != "off" {
		h, err := strconv.Atoi(arg)
		if err != nil || !slices.Contains(briefHours(), h) {
			return nil //nolint:nilerr // a forged button does nothing
		}
		on, hour = true, h
	}
	if err := b.c.Store.SetBrief(ctx, v.user.ID, on, hour); err != nil {
		return err
	}
	v.person.BriefOn, v.person.BriefHour = on, hour
	return b.settingsScreen(ctx, v, edit)
}

func briefHours() []int { return []int{8, 12, 18, 21} }

// briefOffered reports whether the daily brief can be switched on.
func (b *Bot) briefOffered(v visit) bool {
	return v.private && v.set.Features.DailyBrief && v.set.Features.News && b.c.Tools.News != nil
}
