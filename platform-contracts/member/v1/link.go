package memberv1

import (
	"fmt"
	"strings"
	"time"
)

// The member-bot is admin in the advertiser's channel, so it is the one that
// can make and revoke invite links there. They live here, with the other
// subjects only the member-bot serves, rather than in publisher/v1: the
// request is about a channel and a bot, not about a publisher.
const (
	// SubjLinkCreate — query. Make an invite link with a name, to count joins by.
	// producer: ads · consumer: member-bot · timeout: 5s · retry: safe with the same Name
	SubjLinkCreate = "svc.v1.member.link.create"

	// SubjLinkRevoke — query. Revoke a link made by SubjLinkCreate. Safe to repeat.
	// producer: ads · consumer: member-bot · timeout: 5s · retry: safe
	SubjLinkRevoke = "svc.v1.member.link.revoke"
)

// MaxLinkName is Telegram's limit on an invite link's name.
const MaxLinkName = 32

// LinkCreateRequest asks for an invite link into Chat. Name is what Telegram
// reports back on every join through it (invite_link.name). A request with a
// Name that already has a live link returns that link.
type LinkCreateRequest struct {
	Caller string `json:"caller"`
	ChatID int64  `json:"chat_id"`
	Name   string `json:"name"`
	// ExpiresAt, when set, makes Telegram stop accepting the link then.
	ExpiresAt time.Time `json:"expires_at,omitempty"`

	// CreatesJoinRequest asks for a link that does not admit anyone by
	// itself: following it sends a chat_join_request an admin must approve
	// (LAW-ADS-LINK-01, the campaign's one shared link). A member-bot that
	// cannot honour it must refuse the request, never silently make a plain
	// link instead: a plain link admits people the ads service never
	// attributed, and it cannot be told apart afterwards.
	CreatesJoinRequest bool `json:"creates_join_request,omitempty"`
}

// Validate checks the request.
func (r LinkCreateRequest) Validate() error {
	switch {
	case strings.TrimSpace(r.Caller) == "":
		return fmt.Errorf("memberv1: caller is required")
	case r.ChatID == 0:
		return fmt.Errorf("memberv1: chat id is required")
	case strings.TrimSpace(r.Name) == "":
		return fmt.Errorf("memberv1: link name is required")
	case len(r.Name) > MaxLinkName:
		return fmt.Errorf("memberv1: link name is longer than %d bytes", MaxLinkName)
	}
	return nil
}

// LinkReply carries the link.
type LinkReply struct {
	URL string `json:"url"`
	// Bot is the username (without "@") of the pool bot that made the link:
	// the link stops working when that bot loses its right in the chat.
	Bot string `json:"bot,omitempty"`

	// CreatesJoinRequest, when set, confirms whether Telegram made the
	// link as a join-request link. False means a plain link was made
	// instead: the ads service revokes it and shows it to nobody. Absent
	// means the member-bot does not report it and the request's word
	// stands (a member-bot that cannot honour the flag must refuse).
	CreatesJoinRequest *bool `json:"creates_join_request,omitempty"`
}

// DetailRetryAfter is the errors/v1 Details key of a rate-limited link
// request: how many seconds Telegram asked to wait.
const DetailRetryAfter = "retry_after_s"

// ReasonLinkLimit is the errors/v1 reason of a link Telegram refused because
// the chat or the bot has too many: old ones must be revoked first.
const ReasonLinkLimit = "invite_link_limit"

// LinkRevokeRequest revokes the link with this URL (or name) in Chat.
type LinkRevokeRequest struct {
	Caller string `json:"caller"`
	ChatID int64  `json:"chat_id"`
	URL    string `json:"url"`
}

// Validate checks the request.
func (r LinkRevokeRequest) Validate() error {
	switch {
	case strings.TrimSpace(r.Caller) == "":
		return fmt.Errorf("memberv1: caller is required")
	case r.ChatID == 0:
		return fmt.Errorf("memberv1: chat id is required")
	case !strings.HasPrefix(r.URL, "https://t.me/"):
		return fmt.Errorf("memberv1: url must be a Telegram link")
	}
	return nil
}
