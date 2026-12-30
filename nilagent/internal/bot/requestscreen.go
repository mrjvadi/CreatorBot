package bot

import (
	"context"
	"errors"
	"strconv"

	"github.com/mrjvadi/platform-sdk-go/botkit"
	"github.com/mrjvadi/platform-sdk-go/botkit/page"
	"github.com/mrjvadi/products/kit/lang"

	"github.com/mrjvadi/nilagent/internal/requests"
	"github.com/mrjvadi/nilagent/internal/store"
)

// shownRunes keeps twenty requests within one message.
const shownRunes = 100

// describe says one request in the reader's language.
func describe(v visit, r requests.Request) string {
	t := v.words.T
	what := lang.V{"what": clipRunes(r.Action, shownRunes), "trigger": clipRunes(r.Trigger, shownRunes)}
	switch r.Kind {
	case requests.Reply:
		if r.Fields.Direction {
			return t("request.direction", what)
		}
	case requests.React:
		if r.Fields.On == requests.OnReply {
			return t("request.react.reply", what)
		}
	case requests.Style:
		what["what"] = styleWords(v, r)
	}
	return t("request."+string(r.Kind), what)
}

func styleWords(v visit, r requests.Request) string {
	f, out := r.Fields, []string{}
	add := func(on bool, key string) {
		if on {
			out = append(out, v.words.T("style."+key))
		}
	}
	add(f.Length != "", "length."+f.Length)
	add(f.Tone != "", "tone."+f.Tone)
	add(f.Emoji != "", "emoji."+f.Emoji)
	add(f.Rich != nil && *f.Rich, "rich.on")
	add(f.Rich != nil && !*f.Rich, "rich.off")
	add(f.Language != "", "language."+f.Language)
	if r.Action != "" {
		out = append(out, clipRunes(r.Action, shownRunes))
	}
	text := ""
	for i, part := range out {
		if i > 0 {
			text += v.words.T("style.join")
		}
		text += part
	}
	return text
}

// acknowledge says in one line what was kept, with a way to take it back.
func (b *Bot) acknowledge(ctx context.Context, v visit, set requests.Set, kept []requests.Request) {
	for _, r := range kept {
		name := set.Effect().Name
		if r.Kind == requests.CallMe {
			name = r.Action
		}
		key := "request.kept"
		if name != "" {
			key = "request.kept.named"
		}
		if r.Chat != 0 {
			key, name = "request.kept.group", ""
		}
		id := strconv.FormatInt(r.ID, 10)
		kb := botkit.NewKb().Pack(botkit.Btn(v.words.T("request.ok"), "rqok:"+id), botkit.Btn(v.words.T("request.drop"), "rqdel:"+id))
		text := v.words.T(key, lang.V{"name": name, "what": describe(v, r)})
		if _, err := b.sendReply(ctx, v, escape(text), b.keys(ctx, v, "kept", kb)); err != nil {
			b.c.Log.Info("send", "err", err)
		}
	}
}

// keptPress is one button under the line of a kept request.
func (b *Bot) keptPress(ctx context.Context, v visit, edit int64, name, arg string) error {
	id, _ := strconv.ParseInt(arg, 10, 64)
	r, ok, err := b.ownRequest(ctx, v, id)
	if err != nil || !ok {
		return err // somebody else's button does nothing
	}
	if name == "rqok" {
		return b.show(ctx, v.chat, edit, escape(v.words.T("request.stays", lang.V{"what": describe(v, r)})), nil)
	}
	if err := b.c.Store.DeleteRequest(ctx, r.Chat, r.User, r.ID); err != nil && !errors.Is(err, store.ErrNotFound) {
		return err
	}
	return b.show(ctx, v.chat, edit, escape(v.words.T("request.removed")), nil)
}

// requestScreen lists the person's own requests, or the group's, each with a
// button that removes it. The caller has checked who may see the group's.
func (b *Bot) requestScreen(ctx context.Context, v visit, edit int64, group bool) error {
	t := v.words.T
	chat, user, title, del, back, screen := int64(0), v.user.ID, "requests.title", "rqx:", "set", "requests"
	if group {
		chat, user, title, del, back, screen = v.chat, 0, "requests.group", "g:rqx:", "g:home", "grouprequests"
	}
	list, err := b.c.Store.Requests(ctx, chat, user)
	if err != nil {
		return err
	}
	sc := page.New("⚙️", t(title))
	if !v.set.Features.Requests || group && !v.set.Features.GroupRequests {
		sc.Text(t("requests.off"))
	}
	if len(list) == 0 {
		sc.Text(t("requests.empty"))
	}
	kb := botkit.NewKb()
	items := []page.Item{}
	buttons := botkit.NewKb()
	for i, r := range list {
		items = append(items, page.Item{Name: strconv.Itoa(i+1) + ". " + describe(v, r)})
		buttons.Pack(botkit.Btn(t("requests.delete", lang.V{"n": i + 1}), del+strconv.FormatInt(r.ID, 10)))
	}
	if m := buttons.Markup(); m != nil {
		for _, row := range m.InlineKeyboard {
			kb.Row(row...)
		}
	}
	kb.Row(botkit.Btn(t("button.back"), back))
	return b.show(ctx, v.chat, edit, sc.List(items...).HTML(), b.keys(ctx, v, screen, kb))
}

// dropRequest is the delete button of the list.
func (b *Bot) dropRequest(ctx context.Context, v visit, edit int64, arg string, group bool) error {
	id, _ := strconv.ParseInt(arg, 10, 64)
	chat, user := int64(0), v.user.ID
	if group {
		chat, user = v.chat, 0
	}
	if err := b.c.Store.DeleteRequest(ctx, chat, user, id); err != nil && !errors.Is(err, store.ErrNotFound) {
		return err
	}
	return b.requestScreen(ctx, v, edit, group)
}
