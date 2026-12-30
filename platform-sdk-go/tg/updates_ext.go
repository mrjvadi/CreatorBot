package tg

// Update kinds for getUpdates' allowed_updates. chat_member and
// message_reaction are never delivered unless named, and only where the bot is
// an admin (BOTAPI_FACTS.md).
const (
	UpdateMessage         = "message"
	UpdateCallbackQuery   = "callback_query"
	UpdateInlineQuery     = "inline_query"
	UpdateMyChatMember    = "my_chat_member"
	UpdateChannelPost     = "channel_post"
	UpdateChatMember      = "chat_member"
	UpdateMessageReaction = "message_reaction"
	UpdateChatJoinRequest = "chat_join_request"
	UpdateStoppedMessage  = "stopped_message_generation"
)

// DefaultUpdates is what GetUpdates asks for.
var DefaultUpdates = []string{UpdateMessage, UpdateCallbackQuery, UpdateInlineQuery}

// ReactionType is one reaction: an emoji or a custom emoji.
type ReactionType struct {
	Type          string `json:"type"` // "emoji" or "custom_emoji"
	Emoji         string `json:"emoji,omitempty"`
	CustomEmojiID string `json:"custom_emoji_id,omitempty"`
}

// MessageReactionUpdated is a change of one user's reactions on a message.
type MessageReactionUpdated struct {
	Chat        Chat           `json:"chat"`
	MessageID   int64          `json:"message_id"`
	User        *User          `json:"user,omitempty"`
	Date        int64          `json:"date"`
	OldReaction []ReactionType `json:"old_reaction"`
	NewReaction []ReactionType `json:"new_reaction"`
}
