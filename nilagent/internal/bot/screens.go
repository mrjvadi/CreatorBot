package bot

import (
	"context"

	"github.com/mrjvadi/platform-sdk-go/botkit"
	"github.com/mrjvadi/platform-sdk-go/botkit/page"
	"github.com/mrjvadi/products/kit/lang"

	"github.com/mrjvadi/nilagent/internal/settings"
)

// examples are the buttons of /start whose tool is switched on.
func (b *Bot) examples(v visit) []string {
	f := v.set.Features
	var out []string
	for _, e := range []struct {
		name string
		on   bool
	}{
		{"news", f.WebSearch}, {"page", f.OpenPage}, {"calc", f.Calculator}, {"remind", f.Reminders && v.private}, {"idea", true},
	} {
		if e.on && len(out) < 4 {
			out = append(out, e.name)
		}
	}
	return out
}

func (b *Bot) start(ctx context.Context, v visit, edit int64) error {
	t := v.words.T
	intro := v.set.Persona.Greeting
	if intro == "" {
		intro = t("start.intro")
	}
	note := t("start.next")
	if v.private && v.set.Features.LearnProfile && v.person.Learning {
		note += "\n" + t("learn.told")
		if _, err := b.c.Store.TellLearning(ctx, v.user.ID); err != nil {
			return err
		}
	}
	sc := page.New("👋", t("start.title", lang.V{"name": v.set.Persona.NameIn(screenLang(v.set, v.person))})).Text(intro).Note(note)
	kb := botkit.NewKb()
	for _, e := range b.examples(v) {
		kb.Pack(botkit.Btn(t("example."+e), "ex:"+e))
	}
	if v.private {
		if v.set.Features.Memory || v.set.Features.LearnProfile {
			kb.Pack(botkit.Btn(t("button.memory"), "mem:0"))
		}
		if v.set.Features.Reminders {
			kb.Pack(botkit.Btn(t("button.reminders"), "rem"))
		}
		kb.Pack(botkit.Btn(t("button.settings"), "set"), botkit.Btn(t("button.help"), "help"))
	}
	return b.show(ctx, v.chat, edit, sc.HTML(), b.keys(ctx, v, "start", kb))
}

func (b *Bot) help(ctx context.Context, v visit, edit int64) error {
	t := v.words.T
	sc := page.New("❓", t("help.title")).Text(t("help.ask"))
	if v.set.Features.Files {
		sc.Text(t("help.file"))
	}
	sc.Text(t("help.commands"))
	if v.set.Groups.Mode != settings.GroupsOff && !b.identity().CanReadAllGroupMessages {
		sc.Text(t("group.privacy"))
	}
	return b.show(ctx, v.chat, edit, sc.HTML(), b.keys(ctx, v, "help", botkit.NewKb().Row(botkit.Btn(t("button.home"), "home"))))
}

// fresh starts a new conversation.
func (b *Bot) fresh(ctx context.Context, v visit) error {
	b.lanes.stop(v.talk())
	b.memo.drop(v.talk())
	if err := b.c.Store.Forget(ctx, v.talk()); err != nil {
		return err
	}
	return b.line(ctx, v, v.words.T("new.done"))
}
