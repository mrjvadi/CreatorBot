package memberv1

import (
	"fmt"
	"net/url"
	"strings"
	"time"
)

// MaxSuggest is the most bots one SuggestRequest may ask for.
const MaxSuggest = 5

// DefaultSuggest is how many bots a SuggestRequest with N == 0 gets.
const DefaultSuggest = 3

// AddURL is the link that opens Telegram's "add this bot as an administrator
// of one of your channels" dialog, with only the invite right pre-selected —
// the one right the member-bot needs to count joins. username has no "@".
func AddURL(username string) string {
	return "https://t.me/" + url.PathEscape(strings.TrimPrefix(username, "@")) + "?startchannel&admin=invite_users"
}

// StandingRequest asks whether the member-bot pool covers one chat.
type StandingRequest struct {
	Caller string `json:"caller"`
	ChatID int64  `json:"chat_id"`
}

// Validate checks the request.
func (r StandingRequest) Validate() error {
	switch {
	case strings.TrimSpace(r.Caller) == "":
		return fmt.Errorf("memberv1: caller is required")
	case r.ChatID == 0:
		return fmt.Errorf("memberv1: chat id is required")
	}
	return nil
}

// BotStanding is one pool bot's standing in the asked chat.
type BotStanding struct {
	Username  string `json:"username"` // without "@"
	Admin     bool   `json:"admin"`
	CanInvite bool   `json:"can_invite"`
}

// StandingReply says whether the chat is covered.
type StandingReply struct {
	// Covered is true when at least one pool bot is an administrator of the
	// chat with the invite right. An unhealthy bot never counts.
	Covered bool          `json:"covered"`
	Bots    []BotStanding `json:"bots"`
}

// SuggestRequest asks for the least loaded pool bots.
type SuggestRequest struct {
	Caller string `json:"caller"`
	// N is how many bots; 0 means DefaultSuggest, at most MaxSuggest.
	N int `json:"n"`
}

// Validate checks the request.
func (r SuggestRequest) Validate() error {
	switch {
	case strings.TrimSpace(r.Caller) == "":
		return fmt.Errorf("memberv1: caller is required")
	case r.N < 0 || r.N > MaxSuggest:
		return fmt.Errorf("memberv1: n must be between 0 and %d", MaxSuggest)
	}
	return nil
}

// Count is N with its default applied.
func (r SuggestRequest) Count() int {
	if r.N == 0 {
		return DefaultSuggest
	}
	return r.N
}

// Suggestion is one bot an advertiser can be asked to add.
type Suggestion struct {
	Username      string `json:"username"`
	Chats         int    `json:"chats"`
	ChecksPerHour int    `json:"checks_per_hour"`
	// AddURL is AddURL(Username).
	AddURL string `json:"add_url"`
}

// SuggestReply lists suggestions, least loaded first. Only healthy bots are
// listed, so it may be shorter than asked for, or empty.
type SuggestReply struct {
	Bots []Suggestion `json:"bots"`
}

// StandingChanged is the event published when a chat's coverage flips.
type StandingChanged struct {
	ChatID  int64     `json:"chat_id"`
	Covered bool      `json:"covered"`
	At      time.Time `json:"at"`
	// RemovedBy is who took the last bot's rights away, when Telegram said so.
	// Optional: the event is not signed, and a reader may ignore it.
	RemovedBy     int64  `json:"removed_by,omitempty"`
	RemovedByName string `json:"removed_by_name,omitempty"`
}

// Validate checks the event names everything.
func (e StandingChanged) Validate() error {
	switch {
	case e.ChatID == 0:
		return fmt.Errorf("memberv1: standing changed: chat id is required")
	case e.At.IsZero():
		return fmt.Errorf("memberv1: standing changed: at is required")
	}
	return nil
}

// PoolRequest is the operator's query.
type PoolRequest struct {
	Caller string `json:"caller"`
}

// Validate checks the request.
func (r PoolRequest) Validate() error {
	if strings.TrimSpace(r.Caller) == "" {
		return fmt.Errorf("memberv1: caller is required")
	}
	return nil
}

// PoolBot is one row of the operator's pool view. It never carries a token.
type PoolBot struct {
	Username      string `json:"username"`
	Chats         int    `json:"chats"`
	ChecksPerHour int    `json:"checks_per_hour"`
	// Healthy is false while Telegram has not accepted the bot's token.
	Healthy bool `json:"healthy"`

	// ID is Telegram's id of the bot; 0 while getMe has not answered.
	ID int64 `json:"id,omitempty"`
	// Source is SourceEnv or SourcePanel; only panel bots can be changed.
	Source string `json:"source,omitempty"`
	// Suggest is whether advertisers are asked to add this bot.
	Suggest bool `json:"suggest,omitempty"`

	// Roles are RoleMember, RolePoster or both; empty from an older member-bot
	// means member only.
	Roles []string `json:"roles,omitempty"`
	// PostsPerHour and PosterChats are the load of a poster bot.
	PostsPerHour int `json:"posts_per_hour,omitempty"`
	PosterChats  int `json:"poster_chats,omitempty"`
	// Groups and Channels are what a probe found about custom emoji: "yes",
	// "no" or "unknown".
	Groups   string `json:"emoji_groups,omitempty"`
	Channels string `json:"emoji_channels,omitempty"`
	// GroupsIcon and ChannelsIcon are the same for an emoji on a button.
	GroupsIcon   string     `json:"icon_groups,omitempty"`
	ChannelsIcon string     `json:"icon_channels,omitempty"`
	Probed       *time.Time `json:"probed_at,omitempty"`
}

// PoolReply lists every pool bot, healthy or not.
type PoolReply struct {
	Bots []PoolBot `json:"bots"`
	// Manageable is true when this member-bot can add and remove bots (it has
	// its database and its token key).
	Manageable bool `json:"manageable,omitempty"`
	// PosterOn is the platform switch of posting through helpers.
	PosterOn bool `json:"poster_on,omitempty"`
}
