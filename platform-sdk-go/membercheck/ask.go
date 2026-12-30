package membercheck

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/mrjvadi/platform-sdk-go/tg"
)

// ask spends one token of the global Telegram budget and calls getChatMember.
func (c *Checker) ask(k key) Answer {
	now := c.now()
	if c.paused(now) || !c.tgBkt.allow(now) {
		// Queueing would only hand the caller a late answer after its own deadline.
		return c.unknown(now)
	}
	ctx, cancel := context.WithTimeout(context.Background(), c.cfg.TelegramTimeout)
	defer cancel()
	cm, err := c.tg.GetChatMember(ctx, k.chat, k.user)
	at := c.now()
	if err != nil {
		return c.fromError(k, err, at)
	}
	status, ok := MapStatus(cm)
	if !ok {
		c.log.Warn("telegram sent a member status this package does not know", "chat", k.chat, "status", cm.Status)
		return c.unknown(at)
	}
	return c.remember(k, status, at, at)
}

// remember caches a verified answer and returns it.
func (c *Checker) remember(k key, s Status, checkedAt, now time.Time) Answer {
	ttl := c.cfg.NonMemberTTL
	if s.InChat() {
		ttl = c.cfg.MemberTTL
	}
	c.cache.put(entry{key: k, status: s, checkedAt: checkedAt, expires: now.Add(ttl)})
	return answerOf(s, checkedAt)
}

// The Bot API documents none of these texts, so they are matched as lowercase
// substrings.
func notFoundTexts() []string { return []string{"user not found", "participant_id_invalid"} }

func lostTexts() []string {
	return []string{
		"bot is not a member", "bot was kicked", "chat not found",
		"member list is inaccessible", "chat_admin_required",
	}
}

func hasAny(s string, subs []string) bool {
	for _, sub := range subs {
		if strings.Contains(s, sub) {
			return true
		}
	}
	return false
}

// fromError turns a Telegram failure into an answer. Only Telegram's own
// "no such user" is an Out; every other failure is Unknown.
func (c *Checker) fromError(k key, err error, at time.Time) Answer {
	var api *tg.APIError
	if !errors.As(err, &api) {
		// Network, timeout, cancellation: Telegram said nothing.
		c.log.Warn("getChatMember failed", "chat", k.chat, "err", err)
		return c.unknown(at)
	}
	desc := strings.ToLower(api.Description)
	switch {
	case api.Code == 429:
		c.pause(api.RetryAfter, at)
		c.log.Warn("telegram rate limit, pausing all calls", "retry_after", api.RetryAfter.String())
		return c.unknown(at)
	case hasAny(desc, notFoundTexts()):
		return c.remember(k, StatusLeft, at, at)
	case hasAny(desc, lostTexts()):
		c.standing.set(k.chat, false, at.Add(c.cfg.LostTTL), c.cfg.CacheMax, at)
		c.log.Warn("bot cannot see this chat", "chat", k.chat, "code", api.Code, "description", api.Description)
		return c.unknown(at)
	}
	c.log.Warn("getChatMember refused", "chat", k.chat, "code", api.Code, "description", api.Description)
	return c.unknown(at)
}

// pause stops every Telegram call for d. A 429 without retry_after still
// means "stop".
func (c *Checker) pause(d time.Duration, now time.Time) {
	if d < time.Second {
		d = time.Second
	}
	c.pauseMu.Lock()
	defer c.pauseMu.Unlock()
	if until := now.Add(d); until.After(c.pausedUntil) {
		c.pausedUntil = until
	}
}

func (c *Checker) paused(now time.Time) bool {
	c.pauseMu.Lock()
	defer c.pauseMu.Unlock()
	return now.Before(c.pausedUntil)
}
