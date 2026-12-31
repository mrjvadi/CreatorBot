// Package publisherv1 is how people who own a Telegram channel or group but no
// bot earn from the platform's join campaigns, and how the platform watches
// the quality of those chats.
//
// Two kinds of bot sit in a publisher's chat: a pool member-bot (channels) and
// the group watcher (groups). Both do the same three things for the ads
// service: tell it which chats they are in (SubjChatSeen, SubjChatMembers),
// post and remove an ad when asked (PostSubject, UnpostSubject, AskSubject),
// and report what happened (SubjPostDone, SubjAskAnswer). A member-bot that
// is admin in the advertiser's channel also reports every join and leave that
// came through a publisher's link (SubjJoin). The group watcher adds a daily
// activity report (SubjGroupActivity).
//
// The ads service decides everything else: who may post, when, for how long,
// what a join is worth.
package publisherv1

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	linkv1 "github.com/mrjvadi/platform-contracts/link/v1"
	sponsorv1 "github.com/mrjvadi/platform-contracts/sponsor/v1"
)

// Events (publish, no reply). Best-effort: a missed one is repaired by the
// next sample or by the ads service's own periodic checks.
const (
	// SubjChatSeen — a bot was added to, removed from or had its rights changed
	// in a chat. producer: member-bot, groupwatch · consumer: ads (queue).
	SubjChatSeen = "evt.v1.publisher.chat.seen"
	// SubjChatMembers — a member-count sample. producer: member-bot, groupwatch · consumer: ads.
	SubjChatMembers = "evt.v1.publisher.chat.members"
	// SubjPostDone — an ad was posted into, or removed from, a chat. producer: member-bot, groupwatch · consumer: ads.
	SubjPostDone = "evt.v1.publisher.post.done"
	// SubjJoin — a user joined or left an advertiser channel through a link named pub:<campaign>:<chat>.
	// producer: member-bot (admin in the advertiser channel) · consumer: ads.
	SubjJoin = "evt.v1.publisher.join"
	// SubjGroupActivity — the group watcher's daily activity report. producer: groupwatch · consumer: ads.
	SubjGroupActivity = "evt.v1.publisher.group.activity"
	// SubjAskAnswer — the owner's answer to an approval asked in private chat.
	// producer: member-bot, groupwatch · consumer: ads.
	SubjAskAnswer = "evt.v1.publisher.ask.answer"
)

// Bot kinds: which service a chat's bot is. A kind is a subject segment, so a
// request meant for a pool member-bot is never delivered to the group watcher.
const (
	BotMember = "member"
	BotGroup  = "group"
)

// Request verbs and queues.
const (
	verbPost   = "post"
	verbUnpost = "unpost"
	verbAsk    = "ask"

	// QueueGroupWatch is the group watcher's queue group. The member-bot uses memberv1.SubjQueue.
	QueueGroupWatch = "groupwatch-workers"
)

// PostSubject — query. Post an ad into a chat; reply PostReply.
// producer: ads · consumer: the bot named · timeout: 15s · retry: unsafe without the same Key.
func PostSubject(kind, bot string) string { return requestSubject(kind, bot, verbPost) }

// UnpostSubject — query. Remove a posted ad; reply UnpostReply. Safe to retry.
func UnpostSubject(kind, bot string) string { return requestSubject(kind, bot, verbUnpost) }

// AskSubject — query. Ask the chat's owner, in private chat, whether an ad
// may be posted; reply AskReply. The answer arrives later as SubjAskAnswer.
func AskSubject(kind, bot string) string { return requestSubject(kind, bot, verbAsk) }

// PostPattern, UnpostPattern and AskPattern are what a service of one kind
// subscribes to, for all of its bots.
func PostPattern(kind string) string   { return requestSubject(kind, "*", verbPost) }
func UnpostPattern(kind string) string { return requestSubject(kind, "*", verbUnpost) }
func AskPattern(kind string) string    { return requestSubject(kind, "*", verbAsk) }

func requestSubject(kind, bot, verb string) string {
	return "svc.v1.publisher." + kind + "." + bot + "." + verb
}

// ValidBot reports whether a kind and bot id can be subject tokens.
func ValidBot(kind, bot string) error {
	if kind != BotMember && kind != BotGroup {
		return fmt.Errorf("publisherv1: unknown bot kind %q", kind)
	}
	if bot == "" || strings.ContainsAny(bot, ". *>\t\n") {
		return fmt.Errorf("publisherv1: bot id %q cannot be a subject token", bot)
	}
	return nil
}

// Money is an amount on the wire (minor units of Asset).
type Money struct {
	Asset string `json:"asset"`
	Minor int64  `json:"minor"`
}

// ── the chat ───────────────────────────────────────────────────────────────

// Kinds of chat.
const (
	KindChannel = "channel"
	KindGroup   = "group"
)

// States of a chat. A channel starts in StateReview (operator decides), a group
// in StateMeasuring (seven silent days, then automatic).
const (
	StateMeasuring  = "measuring"
	StateReview     = "review"
	StateActive     = "active"
	StateDisabled   = "disabled"
	StateBanned     = "banned"
	StateSuspicious = "suspicious"
)

// Approval modes: Manual asks the owner in private chat before every post.
const (
	ApprovalManual = "manual"
	ApprovalAuto   = "auto"
)

// Minimum sizes below which a chat is not accepted.
const (
	MinChannelMembers = 1000
	MinGroupMembers   = 200
)

// MaxDailyCap bounds ad posts per chat per day, whoever sets it.
const MaxDailyCap = 50

// Chat is one channel or group of a publisher, as the operator sees it.
type Chat struct {
	ID       int64  `json:"id"`
	Kind     string `json:"kind"`
	Title    string `json:"title"`
	Username string `json:"username,omitempty"`
	// Owner is the Telegram id of the person who added the bot; they are paid.
	Owner   int64  `json:"owner"`
	Members int    `json:"members"`
	State   string `json:"state"`

	// Rate is a channel's fixed price (minor units per 1000 joins), set by the
	// operator at review. Tier names a group's score tier, whose rate applies.
	Rate Money  `json:"rate"`
	Tier string `json:"tier,omitempty"`

	// Score (0..100) and Q (0..1) are the verification result. Never shown to the owner.
	Score int     `json:"score"`
	Q     float64 `json:"q"`

	Approval string `json:"approval"`
	// Windows, when empty, mean all day. Tehran time (products/kit/schedule).
	Windows  []linkv1.Window `json:"windows,omitempty"`
	DailyCap int             `json:"daily_cap"`

	// Bot is "<kind>/<id>" of the bot that serves the chat: see SplitBot.
	Bot string `json:"bot"`
}

// SplitBot parses Chat.Bot.
func SplitBot(s string) (kind, bot string, err error) {
	kind, bot, ok := strings.Cut(s, "/")
	if !ok {
		return "", "", fmt.Errorf("publisherv1: bot %q is not <kind>/<id>", s)
	}
	if err := ValidBot(kind, bot); err != nil {
		return "", "", err
	}
	return kind, bot, nil
}

// JoinBot builds Chat.Bot.
func JoinBot(kind, bot string) string { return kind + "/" + bot }

// ValidKind, ValidState and ValidApproval check the closed sets.
func ValidKind(s string) bool { return s == KindChannel || s == KindGroup }
func ValidState(s string) bool {
	switch s {
	case StateMeasuring, StateReview, StateActive, StateDisabled, StateBanned, StateSuspicious:
		return true
	}
	return false
}
func ValidApproval(s string) bool { return s == ApprovalManual || s == ApprovalAuto }

// ValidateWindows checks a window list; an empty list is valid (all day).
func ValidateWindows(ws []linkv1.Window) error {
	if len(ws) > 14 {
		return fmt.Errorf("publisherv1: at most 14 windows")
	}
	for i, w := range ws {
		if err := w.Validate(); err != nil {
			return fmt.Errorf("publisherv1: window %d: %w", i, err)
		}
	}
	return nil
}

// Validate checks a chat as the ads service stores it.
func (c Chat) Validate() error {
	switch {
	case c.ID == 0:
		return fmt.Errorf("publisherv1: chat id is required")
	case !ValidKind(c.Kind):
		return fmt.Errorf("publisherv1: unknown chat kind %q", c.Kind)
	case !ValidState(c.State):
		return fmt.Errorf("publisherv1: unknown chat state %q", c.State)
	case c.Owner <= 0:
		return fmt.Errorf("publisherv1: chat owner is required")
	case c.Members < 0:
		return fmt.Errorf("publisherv1: members cannot be negative")
	case c.Rate.Minor < 0:
		return fmt.Errorf("publisherv1: rate cannot be negative")
	case c.Score < 0 || c.Score > 100:
		return fmt.Errorf("publisherv1: score must be 0..100")
	case c.Q < 0 || c.Q > 1:
		return fmt.Errorf("publisherv1: q must be 0..1")
	case !ValidApproval(c.Approval):
		return fmt.Errorf("publisherv1: unknown approval mode %q", c.Approval)
	case c.DailyCap < 0 || c.DailyCap > MaxDailyCap:
		return fmt.Errorf("publisherv1: daily cap must be 0..%d", MaxDailyCap)
	}
	if c.Bot != "" {
		if _, _, err := SplitBot(c.Bot); err != nil {
			return err
		}
	}
	return ValidateWindows(c.Windows)
}

// ── events ─────────────────────────────────────────────────────────────────

// Chat-seen change kinds.
const (
	SeenAdded   = "added"
	SeenRemoved = "removed"
	SeenRights  = "rights"
)

// ChatSeen: a bot's standing in a chat changed.
type ChatSeen struct {
	BotKind string `json:"bot_kind"`
	Bot     string `json:"bot"`
	ChatID  int64  `json:"chat_id"`
	Kind    string `json:"kind"`
	Title   string `json:"title"`
	// Username is the chat's public name, "" if private.
	Username string `json:"username,omitempty"`
	Members  int    `json:"members"`
	// Change is SeenAdded, SeenRemoved or SeenRights.
	Change string `json:"change"`
	// AddedBy is the Telegram id of whoever made the change; the chat's owner
	// when they are the one who added the bot.
	AddedBy int64 `json:"added_by,omitempty"`
	// What the bot may do there now.
	CanPost   bool      `json:"can_post"`
	CanDelete bool      `json:"can_delete"`
	At        time.Time `json:"at"`
}

// Validate checks the event.
func (e ChatSeen) Validate() error {
	if err := ValidBot(e.BotKind, e.Bot); err != nil {
		return err
	}
	switch {
	case e.ChatID == 0:
		return fmt.Errorf("publisherv1: chat id is required")
	case !ValidKind(e.Kind):
		return fmt.Errorf("publisherv1: unknown chat kind %q", e.Kind)
	case e.Change != SeenAdded && e.Change != SeenRemoved && e.Change != SeenRights:
		return fmt.Errorf("publisherv1: unknown change %q", e.Change)
	case e.Members < 0:
		return fmt.Errorf("publisherv1: members cannot be negative")
	case e.At.IsZero():
		return fmt.Errorf("publisherv1: time is required")
	}
	return nil
}

// ChatMembers: a member-count sample.
type ChatMembers struct {
	BotKind string    `json:"bot_kind"`
	Bot     string    `json:"bot"`
	ChatID  int64     `json:"chat_id"`
	Members int       `json:"members"`
	At      time.Time `json:"at"`
}

// Validate checks the sample.
func (e ChatMembers) Validate() error {
	if err := ValidBot(e.BotKind, e.Bot); err != nil {
		return err
	}
	switch {
	case e.ChatID == 0:
		return fmt.Errorf("publisherv1: chat id is required")
	case e.Members < 0:
		return fmt.Errorf("publisherv1: members cannot be negative")
	case e.At.IsZero():
		return fmt.Errorf("publisherv1: time is required")
	}
	return nil
}

// PostDone: an ad appeared in, or was taken out of, a chat.
type PostDone struct {
	BotKind   string `json:"bot_kind"`
	Bot       string `json:"bot"`
	Campaign  int64  `json:"campaign"`
	ChatID    int64  `json:"chat_id"`
	MessageID int    `json:"message_id"`
	// Removed is true when the ad was taken out; At is then the removal time.
	Removed bool      `json:"removed,omitempty"`
	Reason  string    `json:"reason,omitempty"` // e.g. expired, owner_deleted, rights_lost
	At      time.Time `json:"at"`
}

// Validate checks the event.
func (e PostDone) Validate() error {
	if err := ValidBot(e.BotKind, e.Bot); err != nil {
		return err
	}
	switch {
	case e.Campaign <= 0:
		return fmt.Errorf("publisherv1: campaign is required")
	case e.ChatID == 0:
		return fmt.Errorf("publisherv1: chat id is required")
	case e.MessageID <= 0:
		return fmt.Errorf("publisherv1: message id is required")
	case e.At.IsZero():
		return fmt.Errorf("publisherv1: time is required")
	}
	return nil
}

// LinkPrefix starts the name of every invite link made for a publisher post.
const LinkPrefix = "pub:"

// LinkName is the invite link's name: pub:<campaign>:<chat>.
func LinkName(campaign, chat int64) string {
	return LinkPrefix + strconv.FormatInt(campaign, 10) + ":" + strconv.FormatInt(chat, 10)
}

// SharedLinkPrefix starts the name of a campaign's one shared join-request
// link: "ads:<campaign>". Every bot shows this same link; which bot brought
// the person is known from the signed click intent, not from the link.
const SharedLinkPrefix = "ads:"

// SharedLinkName names a campaign's shared link.
func SharedLinkName(campaign int64) string {
	return SharedLinkPrefix + strconv.FormatInt(campaign, 10)
}

// IsSharedLink reports whether name is a campaign's shared link.
func IsSharedLink(name string) bool { return strings.HasPrefix(name, SharedLinkPrefix) }

// ParseLinkName reads a link name made by LinkName, BotLinkName or
// SharedLinkName. For a bot link the second number is the ads service's id
// of the link, not a chat; a shared link carries no second number and chat
// comes back 0.
func ParseLinkName(name string) (campaign, chat int64, err error) {
	if rest, ok := strings.CutPrefix(name, SharedLinkPrefix); ok {
		campaign, err = strconv.ParseInt(rest, 10, 64)
		if err != nil || campaign <= 0 {
			return 0, 0, fmt.Errorf("publisherv1: link %q has bad ids", name)
		}
		return campaign, 0, nil
	}
	rest, ok := strings.CutPrefix(name, LinkPrefix)
	bot := false
	if !ok {
		rest, bot = strings.CutPrefix(name, BotLinkPrefix)
		ok = bot
	}
	if !ok {
		return 0, 0, fmt.Errorf("publisherv1: link %q is not one of the platform's links", name)
	}
	a, b, ok := strings.Cut(rest, ":")
	if !ok {
		return 0, 0, fmt.Errorf("publisherv1: link %q is not <prefix><campaign>:<id>", name)
	}
	campaign, err1 := strconv.ParseInt(a, 10, 64)
	chat, err2 := strconv.ParseInt(b, 10, 64)
	if err1 != nil || err2 != nil || campaign <= 0 || chat == 0 || (bot && chat < 0) {
		return 0, 0, fmt.Errorf("publisherv1: link %q has bad ids", name)
	}
	return campaign, chat, nil
}

// BotLinkPrefix starts the name of a link made for one bot showing a
// campaign: "bot:<campaign>:<link>". Its joins travel as Join, with Chat
// holding the link's id.
const BotLinkPrefix = "bot:"

// BotLinkName names a campaign's link for one bot.
func BotLinkName(campaign, link int64) string {
	return BotLinkPrefix + strconv.FormatInt(campaign, 10) + ":" + strconv.FormatInt(link, 10)
}

// IsBotLink reports whether name is a bot's link.
func IsBotLink(name string) bool { return strings.HasPrefix(name, BotLinkPrefix) }

// Join: a user joined or left an advertiser channel through a publisher's
// link, a bot's old per-bot link, or a campaign's one shared link.
type Join struct {
	Bot string `json:"bot"` // the reporting member-bot
	// AdvertiserChat is the channel joined; Campaign and Chat come from the link name.
	AdvertiserChat int64 `json:"advertiser_chat"`
	Campaign       int64 `json:"campaign"`
	Chat           int64 `json:"chat"` // the publisher's chat that showed the link
	User           int64 `json:"user"`
	// Link is the invite link's name (LinkName, BotLinkName or
	// SharedLinkName). An advertiser's own shared link has no name the
	// platform chose: Link is then whatever Telegram reports (often "")
	// and LinkURL carries the link itself, from which the ads service
	// finds the campaign.
	Link    string `json:"link"`
	LinkURL string `json:"link_url,omitempty"`
	// Left is true for a leave; At is Telegram's time of the change.
	Left bool      `json:"left,omitempty"`
	At   time.Time `json:"at"`

	// What Telegram showed about the account, for the verification score.
	IsBot       bool `json:"is_bot,omitempty"`
	HasUsername bool `json:"has_username,omitempty"`
	IsPremium   bool `json:"is_premium,omitempty"`
}

// Validate checks the event, including that the ids agree with the link name.
func (e Join) Validate() error {
	switch {
	case e.Bot == "":
		return fmt.Errorf("publisherv1: bot is required")
	case e.User == 0:
		return fmt.Errorf("publisherv1: user is required")
	case e.AdvertiserChat == 0:
		return fmt.Errorf("publisherv1: advertiser chat is required")
	case e.At.IsZero():
		return fmt.Errorf("publisherv1: time is required")
	case e.LinkURL != "" && !strings.HasPrefix(e.LinkURL, "https://t.me/"):
		return fmt.Errorf("publisherv1: link url must be a Telegram link")
	}
	// An advertiser's own shared link is identified by its URL alone; the
	// campaign is the ads service's to resolve, so it may be left 0.
	if e.LinkURL != "" && !IsBotLink(e.Link) && !strings.HasPrefix(e.Link, LinkPrefix) {
		if IsSharedLink(e.Link) {
			c, _, err := ParseLinkName(e.Link)
			if err != nil {
				return err
			}
			if e.Campaign != 0 && c != e.Campaign {
				return fmt.Errorf("publisherv1: link %q disagrees with campaign %d", e.Link, e.Campaign)
			}
		}
		return nil
	}
	c, ch, err := ParseLinkName(e.Link)
	switch {
	case err != nil:
		return err
	case c != e.Campaign || ch != e.Chat:
		return fmt.Errorf("publisherv1: link %q disagrees with campaign %d chat %d", e.Link, e.Campaign, e.Chat)
	}
	return nil
}

// ── requests: ads → bots ───────────────────────────────────────────────────

// MaxPostHours bounds how long an ad stays up.
const MaxPostHours = 168

// PostRequest asks a bot to publish an ad. Key makes it idempotent: a retried
// request with the same Key returns the first message id.
type PostRequest struct {
	Key      string `json:"key"`
	Campaign int64  `json:"campaign"`
	ChatID   int64  `json:"chat_id"`
	// Link is the invite link for this post (https://t.me/+…), the only
	// destination the button may open.
	Link       string                    `json:"link"`
	Title      string                    `json:"title"`
	Text       string                    `json:"text,omitempty"`
	Entities   []sponsorv1.MessageEntity `json:"entities,omitempty"`
	PhotoURL   string                    `json:"photo_url,omitempty"`
	ButtonText string                    `json:"button_text,omitempty"`
	ExpiresAt  time.Time                 `json:"expires_at"`
}

// Validate checks the request is one a bot may carry out.
func (r PostRequest) Validate() error {
	switch {
	case r.Key == "":
		return fmt.Errorf("publisherv1: key is required")
	case r.Campaign <= 0:
		return fmt.Errorf("publisherv1: campaign is required")
	case r.ChatID == 0:
		return fmt.Errorf("publisherv1: chat id is required")
	case !strings.HasPrefix(r.Link, "https://t.me/"):
		// A button that opens anything else is a phishing button.
		return fmt.Errorf("publisherv1: link must be a Telegram link")
	case strings.TrimSpace(r.Title) == "" && strings.TrimSpace(r.Text) == "":
		return fmt.Errorf("publisherv1: an ad needs a title or text")
	case r.PhotoURL != "" && !strings.HasPrefix(r.PhotoURL, "https://"):
		return fmt.Errorf("publisherv1: photo url must be https")
	case r.ExpiresAt.IsZero():
		return fmt.Errorf("publisherv1: expiry is required")
	}
	return nil
}

// PostReply: where the ad is.
type PostReply struct {
	MessageID int `json:"message_id"`
}

// UnpostRequest asks a bot to delete a posted ad.
type UnpostRequest struct {
	Campaign  int64  `json:"campaign"`
	ChatID    int64  `json:"chat_id"`
	MessageID int    `json:"message_id"`
	Reason    string `json:"reason,omitempty"`
}

// Validate checks the request.
func (r UnpostRequest) Validate() error {
	switch {
	case r.Campaign <= 0:
		return fmt.Errorf("publisherv1: campaign is required")
	case r.ChatID == 0:
		return fmt.Errorf("publisherv1: chat id is required")
	case r.MessageID <= 0:
		return fmt.Errorf("publisherv1: message id is required")
	}
	return nil
}

// UnpostReply: Removed is true when the message is gone (also when it already was).
type UnpostReply struct {
	Removed bool `json:"removed"`
}

// Answers to an ask.
const (
	AnswerYes     = "yes"
	AnswerNo      = "no"
	AnswerExpired = "expired" // no answer within the ask's lifetime: skip
)

// AskTimeout is how long an owner has to answer before the post is skipped.
const AskTimeout = 2 * time.Hour

// AskRequest asks the owner, in private chat, whether to post. AskID is the
// ads service's id for it; the answer carries it back.
type AskRequest struct {
	AskID    string `json:"ask_id"`
	Campaign int64  `json:"campaign"`
	ChatID   int64  `json:"chat_id"`
	Owner    int64  `json:"owner"`
	// ChatTitle and the ad's Title/Text are shown in the preview.
	ChatTitle string    `json:"chat_title"`
	Title     string    `json:"title"`
	Text      string    `json:"text,omitempty"`
	PhotoURL  string    `json:"photo_url,omitempty"`
	ExpiresAt time.Time `json:"expires_at"` // when the ask lapses (now + AskTimeout)
}

// Validate checks the request.
func (r AskRequest) Validate() error {
	switch {
	case r.AskID == "":
		return fmt.Errorf("publisherv1: ask id is required")
	case r.Campaign <= 0:
		return fmt.Errorf("publisherv1: campaign is required")
	case r.ChatID == 0:
		return fmt.Errorf("publisherv1: chat id is required")
	case r.Owner <= 0:
		return fmt.Errorf("publisherv1: owner is required")
	case strings.TrimSpace(r.Title) == "" && strings.TrimSpace(r.Text) == "":
		return fmt.Errorf("publisherv1: an ad needs a title or text")
	case r.ExpiresAt.IsZero():
		return fmt.Errorf("publisherv1: expiry is required")
	}
	return nil
}

// Reasons an ask could not be delivered.
const (
	ReasonNotStarted = "owner_not_started" // the owner never pressed /start; they cannot be written to
	ReasonBlocked    = "owner_blocked"
)

// AskReply: whether the preview reached the owner.
type AskReply struct {
	Delivered bool   `json:"delivered"`
	Reason    string `json:"reason,omitempty"`
}

// AskAnswer is the event carrying the owner's decision.
type AskAnswer struct {
	BotKind  string    `json:"bot_kind"`
	Bot      string    `json:"bot"`
	AskID    string    `json:"ask_id"`
	Campaign int64     `json:"campaign"`
	ChatID   int64     `json:"chat_id"`
	Owner    int64     `json:"owner"`
	Answer   string    `json:"answer"`
	At       time.Time `json:"at"`
}

// Validate checks the event.
func (e AskAnswer) Validate() error {
	if err := ValidBot(e.BotKind, e.Bot); err != nil {
		return err
	}
	switch {
	case e.AskID == "":
		return fmt.Errorf("publisherv1: ask id is required")
	case e.Answer != AnswerYes && e.Answer != AnswerNo && e.Answer != AnswerExpired:
		return fmt.Errorf("publisherv1: unknown answer %q", e.Answer)
	case e.At.IsZero():
		return fmt.Errorf("publisherv1: time is required")
	}
	return nil
}

// ── group activity ─────────────────────────────────────────────────────────

// Reason keys of a group's report (spec §3). Shared with the verification view.
const (
	ReasonActiveRatio  = "active_ratio"
	ReasonContent      = "content"
	ReasonConversation = "conversation"
	ReasonSpread       = "spread"
	ReasonMembers      = "members"
	ReasonCrossGroup   = "cross_group"
)

// Factor is one weighted part of a group's score: Points are 0..100, Weight
// the share it has in the total (the weights sum to 1 across a report).
type Factor struct {
	Key    string  `json:"key"`
	Points int     `json:"points"`
	Weight float64 `json:"weight"`
	// Reason is a short machine key for why the factor lost points, "" when it lost none.
	Reason string `json:"reason,omitempty"`
}

// GroupActivity is the daily report. It carries counts and ratios, never text.
type GroupActivity struct {
	Bot    string `json:"bot"`
	ChatID int64  `json:"chat_id"`
	// Day is the Tehran calendar day, YYYY-MM-DD, covered by the 7-day window ending then.
	Day     string `json:"day"`
	Members int    `json:"members"`

	Messages          int `json:"messages"`
	Senders7d         int `json:"senders_7d"`
	UsefulWords       int `json:"useful_words"`
	MessagesWithLinks int `json:"messages_with_links"`

	// Shares are 0..1.
	DuplicateShare float64 `json:"duplicate_share"`
	ReplyShare     float64 `json:"reply_share"`
	StickerShare   float64 `json:"sticker_only_share"`
	ForwardShare   float64 `json:"forward_share"`
	SenderGini     float64 `json:"sender_gini"`
	BotShare       float64 `json:"bot_share"`
	DeletedShare   float64 `json:"deleted_share"`
	SilentJoiners  float64 `json:"silent_joiner_share"`

	Factors []Factor `json:"factors"`
	// Score is the weighted total, 0..100.
	Score int `json:"score"`
	// Reasons are the keys of the factors that cost points (Factor.Reason, deduplicated).
	Reasons []string `json:"reasons,omitempty"`
}

func share(name string, v float64) error {
	if v < 0 || v > 1 {
		return fmt.Errorf("publisherv1: %s must be 0..1", name)
	}
	return nil
}

// Validate checks the report.
func (r GroupActivity) Validate() error {
	if r.Bot == "" {
		return fmt.Errorf("publisherv1: bot is required")
	}
	if r.ChatID == 0 {
		return fmt.Errorf("publisherv1: chat id is required")
	}
	if _, err := time.Parse("2006-01-02", r.Day); err != nil {
		return fmt.Errorf("publisherv1: day must be YYYY-MM-DD")
	}
	if r.Members < 0 || r.Messages < 0 || r.Senders7d < 0 || r.UsefulWords < 0 || r.MessagesWithLinks < 0 {
		return fmt.Errorf("publisherv1: counts cannot be negative")
	}
	if r.Score < 0 || r.Score > 100 {
		return fmt.Errorf("publisherv1: score must be 0..100")
	}
	for _, s := range []struct {
		n string
		v float64
	}{{"duplicate_share", r.DuplicateShare}, {"reply_share", r.ReplyShare}, {"sticker_only_share", r.StickerShare},
		{"forward_share", r.ForwardShare}, {"sender_gini", r.SenderGini}, {"bot_share", r.BotShare},
		{"deleted_share", r.DeletedShare}, {"silent_joiner_share", r.SilentJoiners}} {
		if err := share(s.n, s.v); err != nil {
			return err
		}
	}
	var sum float64
	for _, f := range r.Factors {
		if f.Key == "" || f.Points < 0 || f.Points > 100 || f.Weight < 0 || f.Weight > 1 {
			return fmt.Errorf("publisherv1: bad factor %q", f.Key)
		}
		sum += f.Weight
	}
	if len(r.Factors) > 0 && (sum < 0.999 || sum > 1.001) {
		return fmt.Errorf("publisherv1: factor weights must sum to 1")
	}
	return nil
}
