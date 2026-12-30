package watch

import (
	"context"
	"errors"
	"strings"

	publisherv1 "github.com/mrjvadi/platform-contracts/publisher/v1"
	"github.com/mrjvadi/platform-sdk-go/tg"

	"github.com/mrjvadi/groupwatch/internal/store"
)

// seenChange classifies the bot's own standing change; "" means nothing to tell.
func seenChange(old, now tg.ChatMember) string {
	switch {
	case isAdmin(now) && !isAdmin(old):
		return publisherv1.SeenAdded
	case isAdmin(now):
		if old.CanDeleteMessages != now.CanDeleteMessages {
			return publisherv1.SeenRights
		}
		return ""
	case isAdmin(old) && present(now):
		return publisherv1.SeenRights // demoted: it cannot see messages any more
	case isAdmin(old) || present(old):
		if !present(now) {
			return publisherv1.SeenRemoved
		}
	}
	return ""
}

// MyChatMember handles the bot's own standing in a chat. Only groups count:
// channels and private chats are ignored.
func (w *Watcher) MyChatMember(ctx context.Context, u *tg.ChatMemberUpdated) error {
	if !isGroup(u.Chat) {
		return nil
	}
	change := seenChange(u.OldChatMember, u.NewChatMember)
	if change == "" {
		return nil
	}
	if change == publisherv1.SeenRemoved {
		return w.remove(ctx, u.Chat.ID, u.Chat.Title, u.Chat.Username, u.From.ID)
	}
	members := w.memberCount(ctx, u.Chat.ID)
	c := store.Chat{
		ID: u.Chat.ID, Title: u.Chat.Title, Username: u.Chat.Username, Members: members,
		CanPost: isAdmin(u.NewChatMember), CanDelete: isAdmin(u.NewChatMember) && u.NewChatMember.CanDeleteMessages,
	}
	if change == publisherv1.SeenAdded {
		c.Owner = u.From.ID
	}
	if err := w.Store.UpsertChat(ctx, c); err != nil {
		return err
	}
	stored, err := w.Store.Chat(ctx, c.ID)
	if err != nil {
		return err
	}
	w.setChat(stored)
	return w.seen(ctx, stored, change, u.From.ID)
}

func (w *Watcher) remove(ctx context.Context, id int64, title, username string, by int64) error {
	if !w.Tracked(id) {
		return nil
	}
	if err := w.Store.Deactivate(ctx, id); err != nil {
		return err
	}
	w.dropChat(id)
	w.mu.Lock()
	delete(w.segs, id)
	w.mu.Unlock()
	return w.seen(ctx, store.Chat{ID: id, Title: title, Username: username}, publisherv1.SeenRemoved, by)
}

func (w *Watcher) seen(ctx context.Context, c store.Chat, change string, by int64) error {
	ev := publisherv1.ChatSeen{
		BotKind: publisherv1.BotGroup, Bot: w.Bot, ChatID: c.ID, Kind: publisherv1.KindGroup,
		Title: c.Title, Username: c.Username, Members: c.Members, Change: change, AddedBy: by,
		CanPost: c.CanPost, CanDelete: c.CanDelete, At: w.Now(),
	}
	if err := ev.Validate(); err != nil {
		return err
	}
	return w.Bus.Publish(ctx, publisherv1.SubjChatSeen, ev)
}

func (w *Watcher) memberCount(ctx context.Context, chat int64) int {
	n, err := w.TG.GetChatMemberCount(ctx, chat)
	if err != nil {
		w.Log.Warn("member count failed", "chat", chat, "err", err)
		return 0
	}
	return n
}

// gone reports an API error that means the bot is no longer in the chat.
func gone(err error) bool {
	var api *tg.APIError
	if !errors.As(err, &api) {
		return false
	}
	return api.Code == 403 || (api.Code == 400 && (strings.Contains(api.Description, "chat not found") || strings.Contains(api.Description, "kicked")))
}

// SampleMembers publishes a member-count sample for every chat. A chat the bot
// has silently lost is reported removed.
func (w *Watcher) SampleMembers(ctx context.Context) {
	for _, c := range w.trackedChats() {
		n, err := w.TG.GetChatMemberCount(ctx, c.ID)
		switch {
		case err != nil && gone(err):
			if err := w.remove(ctx, c.ID, c.Title, c.Username, 0); err != nil {
				w.Log.Warn("remove failed", "chat", c.ID, "err", err)
			}
			continue
		case err != nil:
			w.Log.Warn("member count failed", "chat", c.ID, "err", err)
			continue
		}
		if err := w.Store.SetMembers(ctx, c.ID, n); err != nil {
			w.Log.Warn("store members failed", "chat", c.ID, "err", err)
			continue
		}
		c.Members = n
		w.setChat(c)
		ev := publisherv1.ChatMembers{BotKind: publisherv1.BotGroup, Bot: w.Bot, ChatID: c.ID, Members: n, At: w.Now()}
		if err := w.Bus.Publish(ctx, publisherv1.SubjChatMembers, ev); err != nil {
			w.Log.Warn("publish members failed", "chat", c.ID, "err", err)
		}
	}
}
