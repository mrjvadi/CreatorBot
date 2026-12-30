package botui

import (
	"strings"
	"testing"

	adsv1 "github.com/mrjvadi/platform-contracts/ads/v1"
	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
)

func threeBots() []adsv1.MemberBot {
	return []adsv1.MemberBot{
		{Username: "m1_bot", AddURL: "https://t.me/m1_bot?startchannel&admin=invite_users"},
		{Username: "m2_bot", AddURL: "https://t.me/m2_bot?startchannel&admin=invite_users"},
		{Username: "m3_bot", AddURL: "https://t.me/m3_bot?startchannel&admin=invite_users"},
	}
}

func seedUncovered(h *harness) {
	seed(h, "user:1001", adsv1.Campaign{ID: 5, Title: "کانال من", State: adsv1.StateActive, Readiness: adsv1.ReadinessNeeds, Budget: money(5_000_000_000)})
	h.ads.readiness = map[int64]adsv1.Readiness{5: {ID: 5, State: adsv1.ReadinessNeeds, Bots: threeBots()}}
}

func TestAnUncoveredCampaignPageNamesTheThreeBotsAsUrlButtonsAndOffersARecheck(t *testing.T) {
	t0 = t
	h := start(t)
	seedUncovered(h)
	h.press(alice, "c:5")
	d := h.wait(alice, 1)
	has(t, d, "1. یکی از ربات‌های زیر را بزنید.", "ادمین کنید", "دعوت کاربران", "3.")
	for _, b := range []string{"m1_bot", "m2_bot", "m3_bot"} {
		if u := button(t, d, "@"+b); !strings.HasPrefix(u, "https://t.me/"+b+"?startchannel") {
			t.Fatalf("%s button is %q, want its add url", b, u)
		}
	}
	if got := button(t, d, "بررسی دوباره"); got != "rc:5" {
		t.Fatalf("recheck button = %q", got)
	}
}

func TestACoveredCampaignPageCarriesNoWarning(t *testing.T) {
	t0 = t
	h := start(t)
	seed(h, "user:1001", adsv1.Campaign{ID: 5, Title: "ک", State: adsv1.StateActive, Readiness: adsv1.ReadinessCovered})
	h.press(alice, "c:5")
	d := h.wait(alice, 1)
	if strings.Contains(d.Text, "ادمین کنید") || strings.Contains(d.Kb, "rc:5") {
		t.Fatalf("a covered campaign shows the warning: %s", d.Text)
	}
}

func TestARejectedCampaignIsNeverAskedAboutTheMemberBot(t *testing.T) {
	t0 = t
	h := start(t)
	seed(h, "user:1001", adsv1.Campaign{ID: 5, Title: "ک", State: adsv1.StateRejected, Readiness: adsv1.ReadinessNeeds})
	h.press(alice, "c:5")
	d := h.wait(alice, 1)
	if strings.Contains(d.Text, "ادمین کنید") {
		t.Fatalf("a rejected campaign shows the warning: %s", d.Text)
	}
}

func TestRecheckSkipsTheCacheAndAnnouncesActivationOnceCovered(t *testing.T) {
	t0 = t
	h := start(t)
	seedUncovered(h)
	h.press(alice, "rc:5")
	h.wait(alice, 2) // the toast, then the page
	d := h.tg.texts(alice)[1]
	if h.ads.rechecks != 1 {
		t.Fatalf("recheck asked the service %d times with recheck, want 1", h.ads.rechecks)
	}
	has(t, d, "ادمین کنید")
	// The channel gets covered; the next recheck shows a clean page.
	h.ads.mu.Lock()
	h.ads.readiness[5] = adsv1.Readiness{ID: 5, State: adsv1.ReadinessCovered}
	h.ads.mu.Unlock()
	h.press(alice, "rc:5")
	h.wait(alice, 4)
	if tt := h.tg.texts(alice); !strings.Contains(tt[2].Text, "کمپین فعال شد") {
		t.Fatalf("no activation toast: %v", tt[2])
	}
	d = h.tg.texts(alice)[3]
	if strings.Contains(d.Text, "ادمین کنید") || strings.Contains(d.Kb, "rc:5") {
		t.Fatalf("still warning after being covered: %s", d.Text)
	}
}

func TestWhenTheServiceCannotAnswerThePageStillShowsTheWarning(t *testing.T) {
	t0 = t
	h := start(t)
	seedUncovered(h)
	h.ads.readyErr = errorsv1.New(errorsv1.CodeUnavailable, "down")
	h.press(alice, "c:5")
	d := h.wait(alice, 1)
	has(t, d, "ادمین کنید", "در دسترس نیست")
	button(t, d, "بررسی دوباره")
}

func TestAnotherUsersCampaignCannotBeRechecked(t *testing.T) {
	t0 = t
	h := start(t)
	seedUncovered(h)
	h.press(bob, "rc:5")
	has(t, h.wait(bob, 1), "پیدا نشد")
	if h.ads.rechecks != 0 {
		t.Fatal("a stranger's recheck reached the service")
	}
}
