package sponsorv1

import (
	"fmt"
	"strings"
	"time"
)

// KindView marks a view slot (Slot.Kind): an ad shown to a user once, paid per
// 100 unique views, as opposed to a join slot (Kind "").
const KindView = "view"

// Limits of a view creative; the ads service enforces the same ones when the
// advertiser submits it, and a product refuses a slot that exceeds them.
const (
	MaxViewText    = 1024
	MaxViewButtons = 3
)

// MessageEntity is one formatted span of Text, as Telegram defines it.
// Offset and Length are UTF-16 code units. Only the types an ad needs.
type MessageEntity struct {
	Type   string `json:"type"` // bold, italic, underline, strikethrough, spoiler, code, text_link
	Offset int    `json:"offset"`
	Length int    `json:"length"`
	URL    string `json:"url,omitempty"` // text_link only
}

// Button is one URL button.
type Button struct {
	Text string `json:"text"`
	URL  string `json:"url"`
}

// SafeURL reports whether a button or photo URL may be shown: t.me or https.
func SafeURL(u string) bool {
	return strings.HasPrefix(u, "https://") || strings.HasPrefix(u, "tg://")
}

func (s Slot) validateView() error {
	switch {
	case s.CampaignID <= 0:
		return fmt.Errorf("sponsorv1: view slot has no campaign id")
	case strings.TrimSpace(s.Text) == "" && s.PhotoURL == "":
		return fmt.Errorf("sponsorv1: view slot has neither text nor photo")
	case len([]rune(s.Text)) > MaxViewText:
		return fmt.Errorf("sponsorv1: view slot text is longer than %d", MaxViewText)
	case s.PhotoURL != "" && !strings.HasPrefix(s.PhotoURL, "https://"):
		return fmt.Errorf("sponsorv1: view photo url must be https")
	}
	n := 0
	for _, row := range s.Buttons {
		for _, b := range row {
			n++
			if strings.TrimSpace(b.Text) == "" || !SafeURL(b.URL) {
				return fmt.Errorf("sponsorv1: view button %q has no text or an unsafe url", b.Text)
			}
		}
	}
	if n > MaxViewButtons {
		return fmt.Errorf("sponsorv1: view slot has %d buttons, at most %d", n, MaxViewButtons)
	}
	for _, e := range s.Entities {
		if e.Type == "text_link" && !SafeURL(e.URL) {
			return fmt.Errorf("sponsorv1: view entity link is unsafe")
		}
	}
	return nil
}

// SubjView is where a product reports that it actually sent a view ad to a
// user (publish, no reply). The ads service counts the first report of each
// (campaign, user) on the whole platform and ignores the rest.
const SubjView = "evt.v1.sponsor.view"

// ViewEvent is one sent view ad. MessageID is the ad message in the user's
// chat, for the trail only.
type ViewEvent struct {
	Instance   string    `json:"instance"`
	CampaignID int64     `json:"campaign_id"`
	UserID     int64     `json:"user_id"`
	MessageID  int64     `json:"message_id"`
	At         time.Time `json:"at"`
}

// Validate checks the event names everything.
func (e ViewEvent) Validate() error {
	switch {
	case strings.TrimSpace(e.Instance) == "":
		return fmt.Errorf("sponsorv1: view: instance is required")
	case e.CampaignID <= 0 || e.UserID <= 0:
		return fmt.Errorf("sponsorv1: view: campaign and user are required")
	case e.At.IsZero():
		return fmt.Errorf("sponsorv1: view: at is required")
	}
	return nil
}
