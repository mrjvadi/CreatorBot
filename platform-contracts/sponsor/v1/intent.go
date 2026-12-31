package sponsorv1

import (
	"fmt"
	"strings"
	"time"
)

// The shared campaign link (LAW-ADS-LINK-01): one private join-request link
// per campaign/chat for every origin bot and every user, system-created
// (named ads:<campaign_id>) or supplied by the advertiser. The link proves
// campaign/chat only. Origin is proven by this intent: created on the user's
// explicit click in the origin bot, before the join request, and matched by
// ads to the chat_join_request the member-bot reports. Showing the slot
// creates no intent. Intent lives 10 minutes; the latest valid click before
// the request wins; attribution is consumed once per (campaign, chat, user).
const (
	// SubjJoinIntent is where an origin bot reports an explicit click on a
	// shared-link slot (publish, no reply). The bot shows the join link only
	// after this publish succeeds, so a click that was not recorded never
	// sends the user into a request nobody can attribute.
	// producer: any product · consumer: ads
	SubjJoinIntent = "evt.v1.sponsor.join.intent"

	// JoinIntentTTL is how long a click intent may match a join request.
	JoinIntentTTL = 10 * time.Minute
)

// JoinIntent is one explicit click. Instance is the origin instance as the
// product knows it; ads must take the origin from the per-instance
// credential, not from this payload, before real money (LAW-ADS-LINK-01) —
// a payload instance that disagrees with the credential is a forgery.
type JoinIntent struct {
	Instance   string `json:"instance"`
	CampaignID int64  `json:"campaign_id"`
	ChatID     int64  `json:"chat_id"`
	// UserID is the Telegram user from the callback update, never typed input.
	UserID    int64     `json:"user_id"`
	Nonce     string    `json:"nonce"`
	ClickedAt time.Time `json:"clicked_at"`
}

// Validate checks the intent names everything a match needs.
func (e JoinIntent) Validate() error {
	switch {
	case strings.TrimSpace(e.Instance) == "":
		return fmt.Errorf("sponsorv1: join intent: instance is required")
	case e.CampaignID <= 0 || e.ChatID == 0 || e.UserID == 0:
		return fmt.Errorf("sponsorv1: join intent: campaign, chat and user are required")
	case len(e.Nonce) < 16:
		return fmt.Errorf("sponsorv1: join intent: nonce is too short")
	case e.ClickedAt.IsZero():
		return fmt.Errorf("sponsorv1: join intent: clicked_at is required")
	}
	return nil
}

// Matches reports whether this intent may attribute a join request by user
// in chat through campaign's link at requestedAt: same campaign, chat and
// user, clicked before the request and no older than JoinIntentTTL. An
// intent for another user (a click in another bot, or another person's
// click), an expired one and one clicked after the request match nothing.
func (e JoinIntent) Matches(campaign, chat, user int64, requestedAt time.Time) bool {
	if e.Validate() != nil || e.CampaignID != campaign || e.ChatID != chat || e.UserID != user {
		return false
	}
	return !e.ClickedAt.After(requestedAt) && requestedAt.Sub(e.ClickedAt) <= JoinIntentTTL
}
