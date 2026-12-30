package botui

import (
	"context"
	"strings"
	"testing"

	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
	pbotv1 "github.com/mrjvadi/platform-contracts/pbot/v1"
	"github.com/mrjvadi/platform-sdk-go/botkit/pbot"
)

func TestEveryRouteHasASwitchOrAReason(t *testing.T) {
	r := (&UI{}).Router()
	for _, p := range pbot.Uncovered(pbotv1.Creator, r, flows, Switches) {
		t.Error(p)
	}
}

func (h *harness) switchAllOff() {
	h.off.Store(true)
	h.ui.switches.Refresh(context.Background())
}

func (h *harness) refused() int {
	n := 0
	for _, a := range h.alerts() {
		if strings.Contains(a, pbot.TextStopped) {
			n++
		}
	}
	return n
}

func TestEverySwitchOffClosesSalesAndKeepsOwnThings(t *testing.T) {
	h := newHarness(t)
	addInst(h, anInstance, alice)
	h.buyUpToConfirm(alice)
	confirm := h.mustBtn("و ساخت ربات").Data
	h.switchAllOff()

	for _, data := range []string{"sh:", "pr:x", "bu:plan-basic", confirm, "rn:" + anInstance, "rs:" + anInstance, "pk:"} {
		before := h.refused()
		h.press(alice, data)
		h.settle()
		if h.refused() != before+1 {
			t.Fatal("not refused: " + data)
		}
	}
	if h.be.purchaseCount() != 0 || len(h.be.renewReqs) != 0 {
		t.Fatal("a closed route reached creatord")
	}
	h.say(alice, "/start buy_plan-basic")
	h.settle()
	h.wantText(pbot.TextStopped)
	h.press(alice, "ib:")
	h.settle()
	h.press(alice, "in:"+anInstance)
	h.settle()
	h.wantText("پایان")
	h.press(alice, "ca:"+anInstance)
	h.settle()
	h.wantText("خاموش کردن تمدید خودکار")
}

func TestATokenSentWhileSalesAreClosedIsStillDeleted(t *testing.T) {
	h := newHarness(t)
	h.press(alice, "bu:plan-basic")
	h.settle()
	h.switchAllOff()
	h.say(alice, rentedTok)
	h.settle()
	h.wantText(pbot.TextStopped)
	if len(h.tg.of("deleteMessage")) != 1 {
		t.Fatal("the token message stayed in the chat")
	}
}

func TestARetryOfAConfirmedPaymentGoesThroughWhenSwitchedOff(t *testing.T) {
	h := newHarness(t)
	h.be.purchaseErr = []error{errorsv1.New(errorsv1.CodeDeadlineExceeded, "no reply")}
	h.buyUpToConfirm(alice)
	h.press(alice, h.mustBtn("و ساخت ربات").Data)
	h.settle()
	again := h.mustBtn("تأیید دوباره").Data
	h.switchAllOff()
	h.press(alice, again)
	h.settle()
	if len(h.be.reqs) != 2 || h.be.reqs[0].Key != h.be.reqs[1].Key || h.be.purchaseCount() != 1 {
		t.Fatalf("requests %+v", h.be.reqs)
	}
}
