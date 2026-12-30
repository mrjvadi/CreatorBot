package membercheck

import (
	"sync"
	"time"

	"github.com/mrjvadi/platform-sdk-go/tg"
)

// chatState is what is known about the bot's own standing in a chat.
type chatState struct {
	admin bool
	// canInvite is the administrator right to create invite links, which the
	// ads system needs to count joins. Only meaningful with admin.
	canInvite bool
	// until bounds a belief that came from an error; zero means "until told
	// otherwise" (a my_chat_member update).
	until time.Time
}

type standing struct {
	mu    sync.Mutex
	chats map[int64]chatState
}

func (s *standing) knownNotAdmin(chat int64, now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, ok := s.chats[chat]
	if !ok {
		return false
	}
	if !st.until.IsZero() && !now.Before(st.until) {
		delete(s.chats, chat) // the belief lapsed: ask Telegram again
		return false
	}
	return !st.admin
}

func (s *standing) set(chat int64, admin bool, until time.Time, max int, now time.Time) {
	s.setRights(chat, admin, false, until, max, now)
}

func (s *standing) setRights(chat int64, admin, canInvite bool, until time.Time, max int, now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.chats) >= max {
		for id, st := range s.chats {
			if !st.until.IsZero() && !now.Before(st.until) {
				delete(s.chats, id)
			}
		}
	}
	s.chats[chat] = chatState{admin: admin, canInvite: admin && canInvite, until: until}
}

// markAdmin records that the bot administers the chat without learning its
// rights: an invite right already known is kept.
func (s *standing) markAdmin(chat int64, max int, now time.Time) {
	s.mu.Lock()
	prev, ok := s.chats[chat]
	s.mu.Unlock()
	s.setRights(chat, true, ok && prev.admin && prev.canInvite, time.Time{}, max, now)
}

// get returns what is believed about the chat; known is false when nothing is
// or the belief has lapsed.
func (s *standing) get(chat int64, now time.Time) (st chatState, known bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, ok := s.chats[chat]
	if !ok || (!st.until.IsZero() && !now.Before(st.until)) {
		return chatState{}, false
	}
	return st, true
}

func (s *standing) countInviteAdmin(now time.Time) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, st := range s.chats {
		if st.admin && st.canInvite && (st.until.IsZero() || now.Before(st.until)) {
			n++
		}
	}
	return n
}

// Standing is the bot's own rights in a chat, as far as they are known.
type Standing struct {
	// Known is false when nothing has been learned yet (or the belief lapsed).
	Known     bool
	Admin     bool
	CanInvite bool
}

// StandingIn reports what the checker believes about the bot's rights in a chat.
func (c *Checker) StandingIn(chat int64) Standing {
	st, known := c.standing.get(chat, c.now())
	return Standing{Known: known, Admin: st.admin, CanInvite: st.canInvite}
}

// InviteChats is how many chats the bot administers with the invite right.
func (c *Checker) InviteChats() int { return c.standing.countInviteAdmin(c.now()) }

// LearnOwn records the bot's own ChatMember (from getChatMember on itself), the
// way a my_chat_member update would. It is how a restart, which loses the
// in-memory map and is not replayed by Telegram, relearns a chat.
func (c *Checker) LearnOwn(chat int64, own tg.ChatMember) {
	c.recordOwn(chat, own)
}

func (c *Checker) recordOwn(chat int64, own tg.ChatMember) {
	admin := own.Status == "administrator" || own.Status == "creator"
	// A creator holds every right, though Telegram does not list them.
	invite := own.Status == "creator" || own.CanInviteUsers
	c.standing.setRights(chat, admin, invite, time.Time{}, c.cfg.CacheMax, c.now())
}

// OnMyChatMember records the bot's own standing in a chat. Administrator and
// creator are admin; anything else is not, because only an admin can see a
// channel's member list.
func (c *Checker) OnMyChatMember(u tg.ChatMemberUpdated) {
	if u.Chat.Type == "private" {
		return // a user blocking the bot says nothing about any channel
	}
	c.recordOwn(u.Chat.ID, u.NewChatMember)
	c.log.Info("bot standing changed", "chat", u.Chat.ID, "status", u.NewChatMember.Status)
}

// OnChatMember replaces the cached answer for (chat, user): Telegram said so
// itself, which beats any cache. CheckedAt is the update's own date, and an
// update older than what is cached is dropped, because updates can arrive late.
func (c *Checker) OnChatMember(u tg.ChatMemberUpdated) {
	status, ok := MapStatus(u.NewChatMember)
	if !ok || u.NewChatMember.User.ID == 0 {
		return
	}
	k := key{u.Chat.ID, u.NewChatMember.User.ID}
	at := time.Unix(u.Date, 0)
	now := c.now()
	if e, ok := c.cache.get(k, now); ok && e.checkedAt.After(at) {
		return
	}
	c.remember(k, status, at, now)
	// Telegram sends chat_member only for chats the bot administers.
	c.standing.markAdmin(u.Chat.ID, c.cfg.CacheMax, now)
}

// IsKnownNotAdmin reports whether the bot has been told, and still believes,
// that it cannot see into the chat. For diagnostics and the owner's health line.
func (c *Checker) IsKnownNotAdmin(chat int64) bool {
	return c.standing.knownNotAdmin(chat, c.now())
}
