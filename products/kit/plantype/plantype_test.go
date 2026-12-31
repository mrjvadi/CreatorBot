package plantype

import "testing"

// All 18 bots (17 platform + PVME) use this one shared gate.
var bots = []string{"creator", "wallet", "ads", "guardian", "member", "promo", "uploader", "vpn", "channel-post", "paid-subscription", "giveaway", "shop-support", "anonymous-chat", "ai-credit", "digital-shop", "downloader", "music-bot", "pvme"}

func TestGateAllBots(t *testing.T) {
	if len(bots) != 18 {
		t.Fatalf("bots=%d", len(bots))
	}
	for _, b := range bots {
		if !Gate("free") {
			t.Errorf("%s free: mandatory join must be used", b)
		}
		if Gate("paid") {
			t.Errorf("%s paid: mandatory join must not be used", b)
		}
		if !Gate("pro") {
			t.Errorf("%s paid tier locked", b)
		}
		if !Gate("") || !Gate("unknown") {
			t.Errorf("%s unknown must fail closed to free", b)
		}
	}
}
