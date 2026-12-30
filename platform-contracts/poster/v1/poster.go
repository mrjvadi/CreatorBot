// Package posterv1 is how a rented product asks a platform helper bot to post
// for its customer, when the customer's own bot cannot send what was asked
// (custom emoji need an owner with Premium, or in channels a Fragment
// username).
//
// The helper bots belong to the platform's member-bot pool. A product never
// sees a token. Every request carries a per-instance key the service issued
// against proof the panel signed, and the service alone decides who the owner
// is and whether they administer the chat.
package posterv1

import (
	"fmt"
	"strings"
	"time"
)

// Subjects. All are served by the member-bot in its queue group, and asked by
// products only.
const (
	// SubjEnroll — command. Exchange a panel-signed identity for this
	// instance's key. A new key replaces the old one. retry: safe
	SubjEnroll = "svc.v1.poster.enroll"
	// SubjStatus — query. Is posting through a helper possible now? retry: safe
	SubjStatus = "svc.v1.poster.status"
	// SubjSuggest — query. Which helper is it best to add, and what can it do.
	SubjSuggest = "svc.v1.poster.suggest"
	// SubjChats — query. Chats the owner added a helper to.
	SubjChats = "svc.v1.poster.chats"
	// SubjStanding — query. Which helpers are in one chat, and may the owner post there.
	SubjStanding = "svc.v1.poster.standing"
	// SubjMedia — command. One chunk of a file a later post refers to. retry: safe
	SubjMedia = "svc.v1.poster.media"
	// SubjPost — command. Post in a chat. retry: safe with the same RequestID
	SubjPost = "svc.v1.poster.post"
	// SubjEdit — command. Change one of the instance's own posts.
	SubjEdit = "svc.v1.poster.edit"
	// SubjDelete — command. Delete one of the instance's own posts. retry: safe
	SubjDelete = "svc.v1.poster.delete"
	// SubjPin — command. Pin one of the instance's own posts. retry: safe
	SubjPin = "svc.v1.poster.pin"
	// SubjSend — command. Send content to the signed-in person, or answer
	// with the link that makes it possible. retry: safe with the same RequestID
	SubjSend = "svc.v1.poster.send"
)

// Limits.
const (
	// MaxMediaSize is the largest file a helper takes (what a bot may download).
	MaxMediaSize = 20 << 20
	// ChunkSize is the largest chunk of a file in one request.
	ChunkSize = 256 << 10
	// MaxText and MaxCaption are Telegram's limits in UTF-16 units.
	MaxText, MaxCaption = 4096, 1024
	// MaxRows, MaxRowButtons and MaxButtonText bound a keyboard.
	MaxRows, MaxRowButtons, MaxButtonText = 8, 3, 64
	// CodeTTL is how long a start link works.
	CodeTTL = 15 * time.Minute
	// MaxRequestID bounds an idempotency key.
	MaxRequestID = 96
)

// Capability is what a probe found a bot able to do with custom emoji. Telegram
// drops them silently, so "unknown" must never be shown as "can".
type Capability string

// The values.
const (
	Yes     Capability = "yes"
	No      Capability = "no"
	Unknown Capability = "unknown"
)

// Target is the kind of chat a post goes to.
type Target string

// The targets. A private chat follows the group rule.
const (
	Channel Target = "channel"
	Group   Target = "group"
)

// Emoji says what happened to the custom emoji of a post.
type Emoji string

// The outcomes.
const (
	EmojiKept    Emoji = "kept"
	EmojiDropped Emoji = "dropped"
	EmojiNone    Emoji = "none"
)

// Reasons an errors/v1 refusal carries.
const (
	ReasonOff          = "poster_off"
	ReasonBadKey       = "poster_bad_key"
	ReasonNotRunning   = "poster_instance_stopped"
	ReasonNotAdmin     = "poster_owner_not_admin"
	ReasonNoHelper     = "poster_no_helper"
	ReasonNotInChat    = "poster_helper_not_in_chat"
	ReasonNotYours     = "poster_not_your_post"
	ReasonRateLimited  = "poster_rate_limited"
	ReasonBusy         = "poster_busy"
	ReasonUncertain    = "poster_uncertain"
	ReasonMediaMissing = "poster_media_missing"
	ReasonBadIdentity  = "poster_bad_identity"
	ReasonRefused      = "poster_telegram_refused"
)

// DetailRetryAfter is the errors/v1 detail of a rate limit: seconds to wait.
const DetailRetryAfter = "retry_after_s"

// Auth proves which instance asks.
type Auth struct {
	Instance string `json:"instance"`
	Key      string `json:"key"`
}

// Validate checks both are present.
func (a Auth) Validate() error {
	if strings.TrimSpace(a.Instance) == "" || a.Key == "" {
		return fmt.Errorf("posterv1: instance and key are required")
	}
	return nil
}

// EnrollRequest carries the identity token the panel signed for this instance.
type EnrollRequest struct {
	Instance string `json:"instance"`
	Identity string `json:"identity"`
}

// Validate checks both are present.
func (r EnrollRequest) Validate() error {
	if strings.TrimSpace(r.Instance) == "" || r.Identity == "" || len(r.Identity) > 2048 {
		return fmt.Errorf("posterv1: instance and identity are required")
	}
	return nil
}

// EnrollReply is the new key; it is shown once.
type EnrollReply struct {
	Key string `json:"key"`
}

// StatusRequest asks whether the feature is usable.
type StatusRequest struct{ Auth }

// StatusReply says so. With Available false the feature is not shown at all.
type StatusReply struct {
	Available bool `json:"available"`
}

// SuggestRequest asks for helpers for a target.
type SuggestRequest struct {
	Auth
	Target      Target `json:"target"`
	CustomEmoji bool   `json:"custom_emoji"`
}

// Validate checks the request.
func (r SuggestRequest) Validate() error {
	if r.Target != Channel && r.Target != Group {
		return fmt.Errorf("posterv1: target is channel or group")
	}
	return r.Auth.Validate()
}

// Helper is a bot the customer can add.
type Helper struct {
	Username string `json:"username"`
	// Capability is what was found for custom emoji in this target's text,
	// Icon for a custom emoji on a button.
	Capability   Capability `json:"capability"`
	Icon         Capability `json:"icon_capability"`
	PostsPerHour int        `json:"posts_per_hour"`
	// AddURL opens Telegram's add-to-chat dialog with only the needed rights.
	AddURL string `json:"add_url"`
}

// SuggestReply lists helpers, the best first.
type SuggestReply struct {
	Helpers []Helper `json:"helpers"`
}

// ChatsRequest asks for the owner's chats.
type ChatsRequest struct{ Auth }

// Chat is a place a helper may post for this owner.
type Chat struct {
	ID       int64    `json:"chat_id"`
	Type     string   `json:"type"`
	Title    string   `json:"title"`
	Username string   `json:"username,omitempty"`
	Helpers  []string `json:"helpers"`
}

// ChatsReply lists them.
type ChatsReply struct {
	Chats []Chat `json:"chats"`
}

// StandingRequest asks about one chat.
type StandingRequest struct {
	Auth
	ChatID int64 `json:"chat_id"`
}

// Validate checks the request.
func (r StandingRequest) Validate() error {
	if r.ChatID >= 0 {
		return fmt.Errorf("posterv1: a chat id is required")
	}
	return r.Auth.Validate()
}

// Present is a helper that is in the chat.
type Present struct {
	Username string `json:"username"`
	CanPost  bool   `json:"can_post"`
	// Capability and Icon are for this chat's kind: text and button icons.
	Capability Capability `json:"capability"`
	Icon       Capability `json:"icon_capability"`
}

// StandingReply answers it. OwnerAdmin false means nothing can be posted.
type StandingReply struct {
	OwnerAdmin bool      `json:"owner_admin"`
	Type       string    `json:"type,omitempty"`
	Helpers    []Present `json:"helpers"`
}
