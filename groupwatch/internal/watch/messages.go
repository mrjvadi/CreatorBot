package watch

import (
	"context"
	"time"

	"github.com/mrjvadi/platform-sdk-go/tg"

	"github.com/mrjvadi/groupwatch/internal/features"
	"github.com/mrjvadi/groupwatch/internal/report"
	"github.com/mrjvadi/groupwatch/internal/store"
)

// Message handles a message in a group. It reads the text once, to extract
// numbers, and keeps nothing of it. It never replies or reacts.
func (w *Watcher) Message(ctx context.Context, m *tg.Message) error {
	if !isGroup(m.Chat) || !w.Tracked(m.Chat.ID) {
		return nil
	}
	if isService(m) {
		return w.service(ctx, m)
	}
	if !measurable(m) {
		return nil
	}
	if m.From.IsBot {
		return w.recordUser(ctx, m.Chat.ID, *m.From, nil)
	}
	if err := w.recordUser(ctx, m.Chat.ID, *m.From, nil); err != nil {
		return err
	}
	at := time.Unix(m.Date, 0).In(report.Tehran())
	f := features.Extract(toRaw(m, at))
	seg, err := w.segmentFor(ctx, m.Chat.ID, at.Format(store.DayLayout))
	if err != nil {
		return err
	}
	seg.add(f)
	return nil
}

// measurable reports whether a message is a person saying something: not an
// anonymous admin or a linked-channel post, and not a pin, title, poll or
// location, which have no words to measure.
func measurable(m *tg.Message) bool {
	if m.From == nil || m.SenderChat != nil || m.IsAutomaticForward {
		return false
	}
	return m.Text != "" || m.Caption != "" || m.Sticker != nil || hasMedia(m)
}

func toRaw(m *tg.Message, at time.Time) features.Message {
	text, ents := m.Text, m.Entities
	if text == "" {
		text, ents = m.Caption, m.CaptionEntities
	}
	raw := features.Message{
		Sender: m.From.ID, At: at, IsForward: m.ForwardOrigin != nil,
		HasURL: hasURLEntity(ents), Sticker: m.Sticker != nil, Media: hasMedia(m), Text: text,
	}
	if r := m.ReplyToMessage; r != nil && r.From != nil {
		raw.ReplyToUser = r.From.ID
	}
	return raw
}

func hasURLEntity(ents []tg.MessageEntity) bool {
	for _, e := range ents {
		if e.Type == "url" || e.Type == "text_link" {
			return true
		}
	}
	return false
}

func hasMedia(m *tg.Message) bool {
	return len(m.Photo) > 0 || m.Video != nil || m.Audio != nil || m.Document != nil ||
		m.Voice != nil || m.Animation != nil || m.VideoNote != nil
}

// recordUser notes an account once per process (and again when it joins).
func (w *Watcher) recordUser(ctx context.Context, chat int64, u tg.User, joinedAt *time.Time) error {
	if u.ID == w.BotID {
		return nil
	}
	key := [2]int64{chat, u.ID}
	w.mu.Lock()
	_, seen := w.known[key]
	if !seen {
		if len(w.known) >= maxKnownUsers {
			w.known = map[[2]int64]struct{}{}
		}
		w.known[key] = struct{}{}
	}
	w.mu.Unlock()
	if seen && joinedAt == nil {
		return nil
	}
	return w.Store.RecordMember(ctx, store.Member{
		ChatID: chat, UserID: u.ID, IsBot: u.IsBot, Deleted: deleted(u), NewID: u.ID >= w.NewIDFloor, JoinedAt: joinedAt,
	})
}

// service handles the join and leave service messages.
func (w *Watcher) service(ctx context.Context, m *tg.Message) error {
	at := time.Unix(m.Date, 0).UTC()
	for _, u := range m.NewChatMembers {
		if err := w.recordUser(ctx, m.Chat.ID, u, &at); err != nil {
			return err
		}
	}
	if m.LeftChatMember != nil && m.LeftChatMember.ID != w.BotID {
		return w.Store.MarkLeft(ctx, m.Chat.ID, m.LeftChatMember.ID, at)
	}
	return nil
}

// ChatMember handles another person's standing changing in a group.
func (w *Watcher) ChatMember(ctx context.Context, u *tg.ChatMemberUpdated) error {
	if !isGroup(u.Chat) || !w.Tracked(u.Chat.ID) || u.NewChatMember.User.ID == w.BotID {
		return nil
	}
	at := time.Unix(u.Date, 0).UTC()
	switch {
	case !present(u.OldChatMember) && present(u.NewChatMember):
		return w.recordUser(ctx, u.Chat.ID, u.NewChatMember.User, &at)
	case present(u.OldChatMember) && !present(u.NewChatMember):
		return w.Store.MarkLeft(ctx, u.Chat.ID, u.NewChatMember.User.ID, at)
	}
	return nil
}
