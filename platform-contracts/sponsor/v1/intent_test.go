package sponsorv1

import (
	"testing"
	"time"
)

func TestJoinIntentMatchesOnlyItsOwnUserCampaignAndWindow(t *testing.T) {
	clicked := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	intent := JoinIntent{Instance: "inst-a", CampaignID: 7, ChatID: -100, UserID: 42,
		Nonce: "0123456789abcdef", ClickedAt: clicked}
	if err := intent.Validate(); err != nil {
		t.Fatal(err)
	}
	if !intent.Matches(7, -100, 42, clicked.Add(9*time.Minute)) {
		t.Fatal("the clicker's own request inside 10 minutes must match")
	}
	// Negative: another user (a click in another bot), another campaign or
	// chat, an expired intent, and a click after the request match nothing.
	for name, m := range map[string]bool{
		"other user":     intent.Matches(7, -100, 43, clicked.Add(time.Minute)),
		"other campaign": intent.Matches(8, -100, 42, clicked.Add(time.Minute)),
		"other chat":     intent.Matches(7, -200, 42, clicked.Add(time.Minute)),
		"expired":        intent.Matches(7, -100, 42, clicked.Add(JoinIntentTTL+time.Second)),
		"after request":  intent.Matches(7, -100, 42, clicked.Add(-time.Second)),
	} {
		if m {
			t.Fatalf("%s must not match", name)
		}
	}
}

func TestSharedLinkSlotNeedsItsCampaign(t *testing.T) {
	slot := Slot{ChatID: -100, JoinURL: "https://t.me/+shared", Title: "S", SharedLink: true}
	if err := slot.Validate(); err == nil {
		t.Fatal("a shared-link slot without a campaign must be refused")
	}
	slot.CampaignID = 7
	if err := slot.Validate(); err != nil {
		t.Fatal(err)
	}
}
