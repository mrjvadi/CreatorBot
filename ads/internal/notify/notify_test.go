package notify

import (
	"context"
	"errors"
	"strings"
	"testing"

	adsv1 "github.com/mrjvadi/platform-contracts/ads/v1"
	"github.com/mrjvadi/platform-sdk-go/botkit"
	"github.com/mrjvadi/platform-sdk-go/tg"
)

type fake struct {
	chat int64
	text string
	kb   *tg.InlineKeyboardMarkup
	err  error
}

func (f *fake) SendScreen(_ context.Context, chat int64, sc botkit.Screen, markup any) (tg.Message, error) {
	f.chat, f.text = chat, sc.HTML()
	f.kb, _ = markup.(*tg.InlineKeyboardMarkup)
	return tg.Message{}, f.err
}

// html is a decision's text, "" when there is none.
func html(c adsv1.Campaign, bot string) string {
	p, _ := Message(c, bot)
	if p == nil {
		return ""
	}
	return p.HTML()
}

func TestRejectionEscapesAndPoints(t *testing.T) {
	f := &fake{}
	n := New(f, "@my_ads_bot", nil)
	n.Decided(context.Background(), adsv1.Campaign{Advertiser: "user:42", State: adsv1.StateRejected, Title: "<b>x</b>", Note: "a & <i>",
		Refunded: adsv1.Money{Asset: "TON", Minor: 5}})
	if f.chat != 42 {
		t.Fatal(f.chat)
	}
	if !strings.HasPrefix(f.text, "<b>🔴 کمپین رد شد</b>") || !strings.Contains(f.text, "برگشته به کیف پول: <b>0.000000005 TON</b>") {
		t.Errorf("shape: %q", f.text)
	}
	if f.kb == nil || len(f.kb.InlineKeyboard) != 1 || len(f.kb.InlineKeyboard[0]) != 1 || f.kb.InlineKeyboard[0][0].URL != "https://t.me/my_ads_bot?start=c0" {
		t.Errorf("want exactly one button to the campaign: %+v", f.kb)
	}
	for _, w := range []string{"&lt;b&gt;x&lt;/b&gt;", "a &amp; &lt;i&gt;", "رد شد", "برگشت"} {
		if !strings.Contains(f.text, w) {
			t.Errorf("missing %q in %q", w, f.text)
		}
	}
}

func TestApprovalAndExhausted(t *testing.T) {
	if !strings.Contains(html(adsv1.Campaign{State: adsv1.StateActive, Title: "ک"}, ""), "تأیید شد") {
		t.Fatal("active")
	}
	ex := html(adsv1.Campaign{State: adsv1.StateExhausted, Title: "ک"}, "")
	if !strings.Contains(ex, "بودجه") || strings.Contains(ex, "t.me") {
		t.Fatal(ex)
	}
	p, kb := Message(adsv1.Campaign{ID: 9, State: adsv1.StateExhausted, Title: "ک"}, "my_ads_bot")
	if kb == nil || kb.InlineKeyboard[0][0].URL != "https://t.me/my_ads_bot?start=f9" || kb.InlineKeyboard[0][0].Style != "primary" || !strings.Contains(p.HTML(), "<b>✅ کمپین تأیید شد</b>") {
		t.Fatalf("%q %+v", p.HTML(), kb)
	}
	if _, kb := Message(adsv1.Campaign{ID: 9, State: adsv1.StateActive, Title: "ک"}, ""); kb != nil {
		t.Fatal("no username, no button")
	}
	if html(adsv1.Campaign{State: adsv1.StatePaused}, "x") != "" {
		t.Fatal("paused is not a decision")
	}
}

func TestFailureNeverPanicsOrReturns(t *testing.T) {
	New(&fake{err: errors.New("blocked")}, "", nil).Decided(context.Background(), adsv1.Campaign{Advertiser: "user:1", State: adsv1.StateActive})
	New(nil, "", nil).Decided(context.Background(), adsv1.Campaign{Advertiser: "user:1", State: adsv1.StateActive})
	var nilN *Notifier
	nilN.Decided(context.Background(), adsv1.Campaign{})
	f := &fake{}
	New(f, "", nil).Decided(context.Background(), adsv1.Campaign{Advertiser: "platform", State: adsv1.StateActive})
	if f.text != "" {
		t.Fatal("sent to a non-user")
	}
}
