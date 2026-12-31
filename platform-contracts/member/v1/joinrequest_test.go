package memberv1

import (
	"testing"
	"time"
)

func TestSharedLinkNameAndDecisionValidation(t *testing.T) {
	if SharedLinkName(7) != "ads:7" {
		t.Fatal(SharedLinkName(7))
	}
	if c, ok := ParseSharedLinkName("ads:7"); !ok || c != 7 {
		t.Fatalf("%d %v", c, ok)
	}
	for _, bad := range []string{"bot:7:1", "ads:0", "ads:x", "ads:", "welcome"} {
		if _, ok := ParseSharedLinkName(bad); ok {
			t.Fatalf("%q is not a system shared link name", bad)
		}
	}
	req := JoinDecideRequest{Bot: "1", ChatID: -100, UserID: 42, LinkURL: "https://t.me/+adv",
		LinkName: "welcome", CreatesJoinRequest: true, RequestedAt: time.Unix(1, 0)}
	if err := req.Validate(); err != nil { // an advertiser link is matched by URL
		t.Fatal(err)
	}
	req.IsPrimary = true
	if err := req.Validate(); err == nil {
		t.Fatal("a primary link must be refused")
	}
	if err := (JoinDecision{Action: JoinApprove, CampaignID: 7}).Validate(); err == nil {
		t.Fatal("approve without attribution must be refused")
	}
	if err := (JoinDecision{Action: JoinPending, Reason: "no_intent"}).Validate(); err != nil {
		t.Fatal(err)
	}
}
