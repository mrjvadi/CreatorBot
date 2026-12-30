package botui

import (
	"context"
	"strings"
	"testing"

	adsv1 "github.com/mrjvadi/platform-contracts/ads/v1"
	pbotv1 "github.com/mrjvadi/platform-contracts/pbot/v1"
	"github.com/mrjvadi/platform-sdk-go/botkit/pbot"
)

func TestEveryRouteHasASwitchOrAReason(t *testing.T) {
	r := (&UI{}).Router()
	for _, p := range pbot.Uncovered(pbotv1.Ads, r, flows, Switches) {
		t.Error(p)
	}
}

func (h *harness) switchAllOff() {
	h.off.Store(true)
	h.ui.cfg.Switches.Refresh(context.Background())
}

func TestEverySwitchOffClosesNewSpendButNotStopping(t *testing.T) {
	h := start(t)
	seed(h, "user:1001", adsv1.Campaign{ID: 5, Title: "ک", State: adsv1.StateActive})
	seed(h, "user:1001", adsv1.Campaign{ID: 6, Title: "د", State: adsv1.StatePaused})
	h.switchAllOff()

	n := 0
	next := func(press string) sent {
		h.press(alice, press)
		n++
		return h.wait(alice, n)
	}
	// stopping: the pause and delete pages open, with nothing that spends
	got := next("c:5")
	for _, gone := range []string{`"fd:5"`, `"rp:5"`} {
		if strings.Contains(got.Kb, gone) {
			t.Errorf("campaign page still offers %s: %s", gone, got.Kb)
		}
	}
	has(t, next("ps:5"), "توقف کمپین")
	has(t, next("dl:5"), "حذف کمپین")
	h.say(alice, "/new")
	n++
	has(t, h.wait(alice, n), pbot.TextStopped)
	h.say(alice, "/start f5")
	n++
	has(t, h.wait(alice, n), pbot.TextStopped)
	// resume shares the pause button
	for _, data := range []string{"fd:5", "nw", "rp:5", "ps:6"} {
		has(t, next(data), pbot.TextStopped)
	}
	if len(h.ads.creates)+len(h.ads.funds) != 0 {
		t.Fatal("a closed route reached adsd")
	}
}

func TestARetryOfAConfirmedTopUpGoesThroughWhenSwitchedOff(t *testing.T) {
	h := start(t)
	seed(h, "user:1001", adsv1.Campaign{ID: 5, Title: "ک", State: adsv1.StateActive})
	h.ads.fundErr = timeoutErr()
	h.press(alice, "fd:5")
	h.wait(alice, 1)
	h.say(alice, "1")
	h.press(alice, button(t, h.wait(alice, 2), "✅ شارژ"))
	again := button(t, h.wait(alice, 3), "تأیید دوباره")
	h.ads.mu.Lock()
	h.ads.fundErr = nil
	h.ads.mu.Unlock()
	h.switchAllOff()
	h.press(alice, again)
	h.wait(alice, 4)
	h.ads.mu.Lock()
	defer h.ads.mu.Unlock()
	if len(h.ads.funds) != 2 || h.ads.funds[0].Key != h.ads.funds[1].Key {
		t.Fatalf("%+v", h.ads.funds)
	}
}
