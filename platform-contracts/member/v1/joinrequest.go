package memberv1

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// One shared join-request link per campaign (LAW-ADS-LINK-01). The link
// proves campaign/chat only, never the origin bot: origin is proven by the
// signed click intent (sponsor/v1 JoinIntent) the ads service matched before
// the request. The member-bot therefore never decides money itself: it asks
// ads, and approves or declines only what ads decided. No decision, a failed
// decision or an invalid one leaves the request pending — never approved,
// never declined, never paid.
const (
	// SubjJoinDecide — query. A chat_join_request arrived through a shared
	// campaign link: approve, decline, or leave pending?
	// producer: member-bot · consumer: ads · timeout: 5s · retry: safe
	// (the same request decided twice consumes attribution at most once)
	SubjJoinDecide = "svc.v1.member.join.decide"
)

// SharedLinkPrefix names the link the system creates for a campaign:
// "ads:<campaign_id>", one for every origin bot and every user.
const SharedLinkPrefix = "ads:"

// SharedLinkName is the system-created shared link's name for a campaign.
func SharedLinkName(campaign int64) string {
	return SharedLinkPrefix + strconv.FormatInt(campaign, 10)
}

// ParseSharedLinkName reads a system shared link name. An advertiser-supplied
// link has no such name and is matched by its exact URL instead.
func ParseSharedLinkName(name string) (campaign int64, ok bool) {
	rest, found := strings.CutPrefix(name, SharedLinkPrefix)
	if !found {
		return 0, false
	}
	campaign, err := strconv.ParseInt(rest, 10, 64)
	return campaign, err == nil && campaign > 0
}

// JoinDecideRequest is one chat_join_request as Telegram reported it. The
// link fields are copied exactly: ads matches a system link by name and an
// advertiser link by URL, and refuses anything that is not a join-request
// link of that chat.
type JoinDecideRequest struct {
	// Bot is the member-bot that received the request (its Telegram id, as text).
	Bot        string `json:"bot"`
	ChatID     int64  `json:"chat_id"`
	UserID     int64  `json:"user_id"`
	UserChatID int64  `json:"user_chat_id,omitempty"`
	// LinkURL and LinkName are the invite link the request came through.
	LinkURL  string `json:"link_url"`
	LinkName string `json:"link_name,omitempty"`
	// CreatesJoinRequest, IsPrimary, LinkExpiresAt and LinkMemberLimit are
	// Telegram's own words about that link. A paid campaign link must create
	// join requests, not be primary, and carry no expiry and no member limit.
	CreatesJoinRequest bool      `json:"creates_join_request"`
	IsPrimary          bool      `json:"is_primary,omitempty"`
	LinkExpiresAt      time.Time `json:"link_expires_at,omitempty"`
	LinkMemberLimit    int       `json:"link_member_limit,omitempty"`
	// RequestedAt is Telegram's date of the request.
	RequestedAt time.Time `json:"requested_at"`
}

// Validate checks the request is one ads may decide on. A request that fails
// is not a campaign request at all: the member-bot leaves it untouched.
func (r JoinDecideRequest) Validate() error {
	switch {
	case strings.TrimSpace(r.Bot) == "":
		return fmt.Errorf("memberv1: join decide: bot is required")
	case r.ChatID == 0 || r.UserID == 0:
		return fmt.Errorf("memberv1: join decide: chat and user are required")
	case !strings.HasPrefix(r.LinkURL, "https://t.me/"):
		return fmt.Errorf("memberv1: join decide: link url must be a Telegram link")
	case !r.CreatesJoinRequest:
		return fmt.Errorf("memberv1: join decide: link does not create join requests")
	case r.IsPrimary:
		return fmt.Errorf("memberv1: join decide: a primary link is never a campaign link")
	case r.RequestedAt.IsZero():
		return fmt.Errorf("memberv1: join decide: requested_at is required")
	}
	return nil
}

// JoinAction is what the member-bot does with one request.
type JoinAction string

const (
	// JoinApprove: a valid intent matched; approve the request.
	JoinApprove JoinAction = "approve"
	// JoinDecline: ads refused this request (for example the attribution was
	// already consumed for this campaign, chat and user).
	JoinDecline JoinAction = "decline"
	// JoinPending: no valid intent, or ads cannot tell yet. The request stays
	// for the advertiser; it earns nothing and is not auto-approved or declined.
	JoinPending JoinAction = "pending"
)

// JoinDecision is ads' answer. Approve is valid only with the campaign and
// the attribution it consumed; anything else the member-bot treats as pending.
type JoinDecision struct {
	Action        JoinAction `json:"action"`
	CampaignID    int64      `json:"campaign_id,omitempty"`
	AttributionID string     `json:"attribution_id,omitempty"`
	// Reason is a short machine word for logs (no_intent, intent_expired,
	// intent_user_mismatch, already_counted, prior_member, ...).
	Reason string `json:"reason,omitempty"`
}

// Validate checks the decision may be acted on.
func (d JoinDecision) Validate() error {
	switch d.Action {
	case JoinApprove:
		if d.CampaignID <= 0 || strings.TrimSpace(d.AttributionID) == "" {
			return fmt.Errorf("memberv1: join decision: approve needs campaign and attribution")
		}
	case JoinDecline, JoinPending:
	default:
		return fmt.Errorf("memberv1: join decision: unknown action %q", d.Action)
	}
	return nil
}
