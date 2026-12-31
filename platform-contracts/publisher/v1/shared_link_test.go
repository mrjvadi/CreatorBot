package publisherv1

import (
	"testing"
	"time"
)

func TestSharedLinkNameParses(t *testing.T) {
	if name := SharedLinkName(7); name != "ads:7" || !IsSharedLink(name) {
		t.Fatalf("%q", name)
	}
	campaign, chat, err := ParseLinkName("ads:7")
	if err != nil || campaign != 7 || chat != 0 {
		t.Fatalf("%d %d %v", campaign, chat, err)
	}
	for _, bad := range []string{"ads:0", "ads:-1", "ads:x", "ads:1:2"} {
		if _, _, err := ParseLinkName(bad); err == nil {
			t.Fatalf("%q parsed", bad)
		}
	}
}

// A join through an advertiser's own link is identified by URL; a name and
// a URL pointing at different campaigns is refused by validation only
// where the ids are on the wire — the ads service resolves the rest.
func TestJoinThroughAnAdvertiserLinkValidatesByURL(t *testing.T) {
	at := time.Date(2026, 9, 22, 8, 0, 0, 0, time.UTC)
	good := Join{Bot: "42", AdvertiserChat: -500, User: 1, LinkURL: "https://t.me/+adv", At: at}
	if err := good.Validate(); err != nil {
		t.Fatal(err)
	}
	good.Link = "ads:7"
	good.Campaign = 8
	if err := good.Validate(); err == nil {
		t.Fatal("name and campaign disagreeing validated")
	}
	good.Campaign = 7
	if err := good.Validate(); err != nil {
		t.Fatal(err)
	}
	good.LinkURL = "https://example.com/+adv"
	if err := good.Validate(); err == nil {
		t.Fatal("a non-Telegram link validated")
	}
}
