package bot

import (
	"context"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/mrjvadi/platform-sdk-go/tg"
	"github.com/mrjvadi/products/kit/lang"
	"github.com/mrjvadi/products/kit/updateloop"

	"github.com/mrjvadi/nilagent/internal/calls"
	"github.com/mrjvadi/nilagent/internal/settings"
	"github.com/mrjvadi/nilagent/internal/store"
)

func isGroup(chatType string) bool { return chatType == "group" || chatType == "supergroup" }

// sender is who wrote a group message: a member, an anonymous administrator (the
// group itself) or a channel.
func sender(m *tg.Message) (tg.User, bool) {
	if c := m.SenderChat; c != nil {
		return tg.User{ID: c.ID, FirstName: c.Title, Username: c.Username}, true
	}
	if m.From == nil || m.From.IsBot {
		return tg.User{}, false
	}
	return *m.From, true
}

// names are what a group may call the agent.
func names(set settings.Settings, g settings.Group) []string {
	return slices.Concat([]string{settings.NameFA, settings.NameEN, "neel", set.Persona.Name}, g.Aliases)
}

// calledBy reports whether a group message is for the agent: its @username, a
// reply to it, or its name. rest is the text without the @username.
func (b *Bot) calledBy(m *tg.Message, set settings.Settings, g store.Group) (rest string, called bool) {
	me := b.identity()
	text := messageText(m)
	if me.Username != "" {
		if without, found := cutMention(text, me.Username); found {
			return without, true
		}
	}
	r := m.ReplyToMessage
	if r != nil && r.From != nil && r.From.ID == me.ID {
		return text, true
	}
	// A forwarded message is somebody else's call, not the forwarder's.
	return text, m.ForwardOrigin == nil && calls.Called(text, names(set, g.Settings))
}

func cutMention(text, username string) (string, bool) {
	want := "@" + strings.ToLower(username)
	words := strings.Fields(text)
	kept := words[:0]
	found := false
	for _, w := range words {
		if strings.ToLower(strings.TrimRight(w, ".,:!?،؟")) == want {
			found = true
			continue
		}
		kept = append(kept, w)
	}
	if !found {
		return text, false
	}
	return strings.Join(kept, " "), true
}

// groupVisit looks at the group of a message; ok is false where the agent does
// not speak.
func (b *Bot) groupVisit(ctx context.Context, from tg.User, chat tg.Chat) (visit, bool, error) {
	set, err := b.c.Settings(ctx)
	if err != nil || !set.Active || set.Groups.Mode == settings.GroupsOff {
		return visit{}, false, err
	}
	g, err := b.c.Store.SeeGroup(ctx, chat.ID, chat.Title, chat.Username, b.today(), b.c.Now())
	if err != nil || !set.Answers(g.ID, g.State) {
		return visit{}, false, err
	}
	v := visit{set: set.In(g.Settings), user: from, chat: chat.ID, admin: b.admin(from.ID), group: &g}
	// Anonymous administrators and channels have no person behind them.
	if from.ID > 0 {
		v.person, err = b.c.Store.Seen(ctx, from.ID, strings.TrimSpace(from.FirstName), from.Username, b.c.Now())
		if err != nil || v.person.Blocked && !v.admin {
			return v, false, err
		}
	}
	v.words = b.c.Words.Printer(screenLang(v.set, store.Person{}))
	return v, true, nil
}

// groupMessage answers calls and records received human text in the operator inbox.
func (b *Bot) groupMessage(base, ctx context.Context, m *tg.Message) error {
	if m.MigrateToChatID != 0 {
		b.overheard.drop(m.Chat.ID)
		return b.c.Store.MoveGroup(ctx, m.Chat.ID, m.MigrateToChatID)
	}
	from, ok := sender(m)
	// A linked channel's posts arrive by themselves; nobody called.
	if !ok || m.IsAutomaticForward {
		return nil
	}
	command := updateloop.Command(messageText(m))
	if command != "" && !forUs(messageText(m), b.identity().Username) {
		return nil
	}
	v, ok, err := b.groupVisit(ctx, from, m.Chat)
	if err != nil || !ok {
		return err
	}
	v.reply = m.MessageID
	if command != "" {
		return b.groupCommand(ctx, v, m, command)
	}
	text, called := b.calledBy(m, v.set, *v.group)
	if !called {
		if m.SenderChat == nil && m.From != nil && !m.From.IsBot && m.From.ID > 0 && strings.TrimSpace(m.Text) != "" {
			if err := b.c.Store.AddMuseAmbient(ctx, v.talk(), b.c.Leaks.MuseText(m.Text), b.c.Now()); err != nil {
				return err
			}
		}
		if v.group.Settings.Context {
			b.overheard.add(v.chat, from.FirstName, messageText(m), b.c.Now())
		}
		return nil
	}
	if done, err := b.notHere(ctx, v, m); done || err != nil {
		return err
	}
	return b.question(base, ctx, v, m, strings.TrimSpace(text))
}

// membership follows the agent being added to or removed from a group, and
// tells the owner about a new one once.
func (b *Bot) membership(ctx context.Context, u *tg.ChatMemberUpdated) error {
	if !isGroup(u.Chat.Type) {
		return nil
	}
	switch u.NewChatMember.Status {
	case "left", "kicked":
		b.overheard.drop(u.Chat.ID)
		return b.c.Store.LeftGroup(ctx, u.Chat.ID)
	}
	if _, err := b.c.Store.SeeGroup(ctx, u.Chat.ID, u.Chat.Title, u.Chat.Username, b.today(), b.c.Now()); err != nil {
		return err
	}
	first, err := b.c.Store.ToldOwner(ctx, u.Chat.ID)
	if err != nil || !first {
		return err
	}
	set, err := b.c.Settings(ctx)
	if err != nil {
		return err
	}
	words := b.c.Words.Printer(screenLang(set, store.Person{}))
	for _, admin := range b.c.Admins {
		b.tell(ctx, admin, words.T("group.joined", lang.V{"title": short(u.Chat.Title, 60)}))
	}
	return nil
}

// tooLong is a message over what is read.
func tooLong(text string) bool { return utf8.RuneCountInString(text) > maxMessage }
