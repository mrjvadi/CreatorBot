package bot

import (
	"context"
	"strings"

	"github.com/mrjvadi/platform-sdk-go/tg"
	"github.com/mrjvadi/products/kit/lang"

	"github.com/mrjvadi/nilagent/internal/settings"
	"github.com/mrjvadi/nilagent/internal/store"
)

// visit is one person writing or pressing, admitted.
type visit struct {
	set    settings.Settings
	person store.Person
	words  lang.Printer
	user   tg.User
	chat   int64
	// private is the person's own chat with the bot.
	private bool
	admin   bool
	// group is set for a group chat, and reply is the message being answered
	// there.
	group *store.Group
	reply int64
}

// talk is this person's conversation in this chat.
func (v visit) talk() store.Talk { return store.Talk{Chat: v.chat, User: v.user.ID} }

func (b *Bot) today() string { return b.c.Now().In(b.c.Zone).Format("2006-01-02") }

// screenLang is the language of the bot's own words for a person: what they
// chose, else the persona's, else Persian.
func screenLang(set settings.Settings, p store.Person) string {
	for _, code := range []string{p.Lang, set.Persona.Language} {
		if code == "fa" || code == "en" {
			return code
		}
	}
	return lang.Default
}

// admit decides whether from, in their private chat, is answered. A stranger gets one short
// line a day in private and nothing else; a switched-off bot answers only an
// admin's /start, to say so.
func (b *Bot) admit(ctx context.Context, from tg.User, chat tg.Chat, command string) (visit, bool, error) {
	set, err := b.c.Settings(ctx)
	if err != nil {
		return visit{}, false, err
	}
	v := visit{set: set, user: from, chat: chat.ID, private: true, admin: b.admin(from.ID)}
	if !set.Active && (!v.admin || command != "start") {
		return v, false, nil
	}
	v.person, err = b.c.Store.Seen(ctx, from.ID, strings.TrimSpace(from.FirstName), from.Username, b.c.Now())
	if err != nil {
		return v, false, err
	}
	v.words = b.c.Words.Printer(screenLang(set, v.person))
	switch {
	case !set.Active:
		return v, false, b.say(ctx, v.chat, v.words.T("off.admin"))
	case set.Access.Admits(settings.Who{Admin: v.admin, Allowed: v.person.Allowed, Blocked: v.person.Blocked}):
		return v, true, nil
	}
	return v, false, b.turnAway(ctx, v)
}

// turnAway gives a stranger their one line of the day.
func (b *Bot) turnAway(ctx context.Context, v visit) error {
	tell, err := b.c.Store.TellStranger(ctx, v.user.ID, b.today())
	if err != nil || !tell {
		return err
	}
	return b.say(ctx, v.chat, v.words.T("stranger"))
}
