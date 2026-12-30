package service_test

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/png"
	"testing"
	"time"

	adsv1 "github.com/mrjvadi/platform-contracts/ads/v1"
	sponsorv1 "github.com/mrjvadi/platform-contracts/sponsor/v1"
)

// View campaigns: an ad shown once per person, paid per 100 unique views.

func pngOf(t *testing.T) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewNRGBA(image.Rect(0, 0, 16, 16))); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// viewCampaign proposes, funds and has an operator approve a view campaign.
func (r *rig) viewCampaign(t *testing.T, adv, key string, price100, budget int64, photo []byte) adsv1.Campaign {
	t.Helper()
	ctx := context.Background()
	c, err := r.svc.CreateCampaign(ctx, adsv1.CreateCampaign{Caller: r.hub, User: adv, Title: "Banner " + key, Kind: adsv1.KindView,
		Creative:    &adsv1.Creative{Text: "hello <b>", Buttons: [][]sponsorv1.Button{{{Text: "Open", URL: "https://t.me/shop"}}}},
		Photo:       photo,
		PricePer100: adsv1.Money{Asset: "TON", Minor: price100}, Key: key})
	if err != nil {
		t.Fatal(err)
	}
	if budget > 0 {
		if _, err := r.svc.FundCampaign(ctx, adsv1.FundCampaign{Caller: r.hub, User: adv, ID: c.ID, Amount: adsv1.Money{Asset: "TON", Minor: budget}, Key: "fund-" + key}); err != nil {
			t.Fatal(err)
		}
	}
	if c, err = r.svc.DecideCampaign(ctx, adsv1.DecideCampaign{Caller: r.hub, ID: c.ID, Approve: true, By: "user:1"}); err != nil {
		t.Fatal(err)
	}
	return c
}

func (r *rig) view(t *testing.T, instance string, campaign, user int64) bool {
	t.Helper()
	counted, err := r.svc.View(context.Background(), sponsorv1.ViewEvent{Instance: instance, CampaignID: campaign, UserID: user, MessageID: 1, At: r.now})
	if err != nil {
		t.Fatal(err)
	}
	return counted
}

func (r *rig) settleViews(t *testing.T) adsv1.SettleReply {
	t.Helper()
	rep, err := r.svc.Settle(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return rep
}

func TestTheSameUserSeeingAnAdTwiceIsOnePaidView(t *testing.T) {
	r := setup(t)
	c := r.viewCampaign(t, "user:50", "k", 100_000, 1_000_000, nil) // 1000 per view
	r.slots(t, "inst_paid", 0)
	if !r.view(t, "inst_paid", c.ID, 1) {
		t.Fatal("the first view must count")
	}
	for i := 0; i < 3; i++ {
		if r.view(t, "inst_paid", c.ID, 1) {
			t.Fatal("the same user again must not count")
		}
	}
	r.view(t, "inst_paid", c.ID, 2)
	rep := r.settleViews(t)
	if gross := rep.PaidMinor + rep.FeeMinor; gross != 2000 {
		t.Fatalf("two unique views are worth 2000, paid %d", gross)
	}
	if again := r.settleViews(t); again.Settlements != 0 {
		t.Fatalf("a second pass paid again: %+v", again)
	}
	r.now = r.now.Add(25 * time.Hour)
	r.view(t, "inst_paid", c.ID, 1) // still the same person, a day later
	r.view(t, "inst_paid", c.ID, 3)
	rep = r.settleViews(t)
	if gross := rep.PaidMinor + rep.FeeMinor; gross != 1000 {
		t.Fatalf("only the one new person is paid the next day, got %d", gross)
	}
}

func TestTwoBotsShowingTheSameUserTheFirstWins(t *testing.T) {
	r := setup(t)
	c := r.viewCampaign(t, "user:50", "k", 100_000, 1_000_000, nil)
	r.slots(t, "inst_paid", 0)
	r.slots(t, "inst_free", 0)
	if !r.view(t, "inst_paid", c.ID, 9) {
		t.Fatal("first report counts")
	}
	if r.view(t, "inst_free", c.ID, 9) {
		t.Fatal("the second bot's report of the same person must be ignored")
	}
	r.settleViews(t)
	if r.wallet.paidTo("user:7") == 0 || r.wallet.paidTo("user:8") != 0 {
		t.Fatalf("renter of the first bot %d, of the second %d", r.wallet.paidTo("user:7"), r.wallet.paidTo("user:8"))
	}
}

func TestAViewForACampaignThatIsNotRunningIsNotCounted(t *testing.T) {
	r := setup(t)
	ctx := context.Background()
	pending, err := r.svc.CreateCampaign(ctx, adsv1.CreateCampaign{Caller: r.hub, User: "user:50", Title: "t", Kind: adsv1.KindView,
		Creative: &adsv1.Creative{Text: "x"}, PricePer100: adsv1.Money{Asset: "TON", Minor: 100}, Key: "p"})
	if err != nil {
		t.Fatal(err)
	}
	r.slots(t, "inst_paid", 0)
	if r.view(t, "inst_paid", pending.ID, 1) || r.view(t, "inst_paid", 99999, 1) {
		t.Fatal("pending and unknown campaigns count nothing")
	}
}

func TestABotPastItsPerMinuteCapHasTheExcessFlaggedAndUnpaidAndAnotherBotCanTakeThePerson(t *testing.T) {
	r := setup(t)
	c := r.viewCampaign(t, "user:50", "k", 100_000, 10_000_000, nil)
	r.slots(t, "inst_paid", 0)
	r.slots(t, "inst_free", 0)
	const cap = 120
	for u := int64(1); u <= cap+5; u++ {
		r.view(t, "inst_paid", c.ID, u)
	}
	rep := r.settleViews(t)
	if gross := rep.PaidMinor + rep.FeeMinor; gross != cap*1000 {
		t.Fatalf("only the %d views under the cap are paid, got %d", cap, gross)
	}
	// A flagged person is not lost: an honest report from another bot counts.
	if !r.view(t, "inst_free", c.ID, cap+2) {
		t.Fatal("a person flagged on a flooding bot must be countable by another bot")
	}
}

func TestOneUserSeeingTooManyAdsOnOneBotInADayIsCapped(t *testing.T) {
	r := setup(t)
	r.slots(t, "inst_paid", 0)
	var counted int
	for i := 0; i < 22; i++ {
		c := r.viewCampaign(t, "user:50", fmt.Sprintf("k%d", i), 100_000, 100_000, nil)
		r.view(t, "inst_paid", c.ID, 5)
	}
	rep := r.settleViews(t)
	counted = int((rep.PaidMinor + rep.FeeMinor) / 1000)
	if counted != 20 {
		t.Fatalf("a person is paid for at most 20 ads a day on one bot, got %d", counted)
	}
}

func TestViewsNeverPayMoreThanTheBudgetAndFundingPaysTheRest(t *testing.T) {
	r := setup(t)
	ctx := context.Background()
	c := r.viewCampaign(t, "user:50", "k", 100_000, 2_500, nil) // 1000 per view, budget for 2.5 views
	r.slots(t, "inst_paid", 0)
	for u := int64(1); u <= 10; u++ {
		r.view(t, "inst_paid", c.ID, u)
	}
	rep := r.settleViews(t)
	if gross := rep.PaidMinor + rep.FeeMinor; gross != 2_500 {
		t.Fatalf("the budget is the ceiling: paid %d of 2500", gross)
	}
	got, _ := r.svc.MyCampaigns(ctx, adsv1.ForUser{Caller: r.hub, User: "user:50"})
	if got.Items[0].State != adsv1.StateExhausted || got.Items[0].Spent.Minor != 2_500 || got.Items[0].Views != 10 {
		t.Fatalf("campaign: %+v", got.Items[0])
	}
	if s := r.slots(t, "inst_paid", 0); len(s.Slots) != 0 {
		t.Fatalf("an exhausted campaign is still offered: %+v", s.Slots)
	}
	r.now = r.now.Add(25 * time.Hour)
	if again := r.settleViews(t); again.Settlements != 0 {
		t.Fatalf("an exhausted campaign paid more: %+v", again)
	}
	if _, err := r.svc.FundCampaign(ctx, adsv1.FundCampaign{Caller: r.hub, User: "user:50", ID: c.ID, Amount: adsv1.Money{Asset: "TON", Minor: 100_000}, Key: "more"}); err != nil {
		t.Fatal(err)
	}
	r.now = r.now.Add(25 * time.Hour)
	rep = r.settleViews(t)
	if gross := rep.PaidMinor + rep.FeeMinor; gross != 7_500 {
		t.Fatalf("the ten views are worth 10000 in all, 2500 was paid, got %d more", gross)
	}
}

func TestPricePer100IsFlooredOverTheWholeCountForViews(t *testing.T) {
	r := setup(t)
	c := r.viewCampaign(t, "user:50", "k", 1, 1_000, nil) // 1 minor per 100 views
	r.slots(t, "inst_paid", 0)
	for u := int64(1); u <= 99; u++ {
		r.view(t, "inst_paid", c.ID, u)
	}
	if rep := r.settleViews(t); rep.Settlements != 0 {
		t.Fatalf("99 views at 1 per 100 earn nothing: %+v", rep)
	}
	r.view(t, "inst_paid", c.ID, 100)
	r.view(t, "inst_paid", c.ID, 101)
	r.now = r.now.Add(25 * time.Hour)
	rep := r.settleViews(t)
	if gross := rep.PaidMinor + rep.FeeMinor; gross != 1 {
		t.Fatalf("101 views earn floor(101/100) = 1, got %d", gross)
	}
}

func TestAViewAdIsOfferedSignedAfterApprovalWithItsPublicPhoto(t *testing.T) {
	r := setup(t)
	ctx := context.Background()
	c, err := r.svc.CreateCampaign(ctx, adsv1.CreateCampaign{Caller: r.hub, User: "user:50", Title: "t", Kind: adsv1.KindView,
		Creative: &adsv1.Creative{Text: "hello"}, Photo: pngOf(t), PricePer100: adsv1.Money{Asset: "TON", Minor: 100}, Key: "p"})
	if err != nil {
		t.Fatal(err)
	}
	if c.Creative == nil || len(c.Creative.PhotoSHA) != 64 {
		t.Fatalf("the photo's hash must come back: %+v", c.Creative)
	}
	if s := r.slots(t, "inst_paid", 0); len(s.Slots) != 0 {
		t.Fatalf("a pending campaign is offered: %+v", s.Slots)
	}
	if _, err := r.svc.FundCampaign(ctx, adsv1.FundCampaign{Caller: r.hub, User: "user:50", ID: c.ID, Amount: adsv1.Money{Asset: "TON", Minor: 5000}, Key: "f"}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.svc.DecideCampaign(ctx, adsv1.DecideCampaign{Caller: r.hub, ID: c.ID, Approve: true, By: "user:1"}); err != nil {
		t.Fatal(err)
	}
	s := r.slots(t, "inst_paid", 0) // r.slots verifies the signature
	if len(s.Slots) != 1 || s.Slots[0].Kind != sponsorv1.KindView || s.Slots[0].CampaignID != c.ID ||
		s.Slots[0].PhotoURL != "https://panel.example/m/ads/"+c.Creative.PhotoSHA+".jpg" {
		t.Fatalf("slots: %+v", s.Slots)
	}
	img, err := r.svc.CreativeGet(ctx, adsv1.CreativeGet{Caller: r.product, SHA: c.Creative.PhotoSHA})
	if err != nil || img.ContentType != "image/jpeg" || len(img.Bytes) == 0 {
		t.Fatalf("creative: %v %+v", err, img.ContentType)
	}
	if _, err := r.svc.CreativeGet(ctx, adsv1.CreativeGet{Caller: r.product, SHA: "../etc/passwd"}); err == nil {
		t.Fatal("a non-hash id must be refused")
	}
}

func TestOnlyTonCampaignsAndOnlyAdvertisersMayProposeViews(t *testing.T) {
	r := setup(t)
	ctx := context.Background()
	if _, err := r.svc.CreateCampaign(ctx, adsv1.CreateCampaign{Caller: r.hub, User: "user:50", Title: "t", Kind: adsv1.KindView,
		Creative: &adsv1.Creative{Text: "x"}, PricePer100: adsv1.Money{Asset: "CREDIT", Minor: 100}, Key: "c"}); err == nil {
		t.Fatal("a non-TON price was accepted")
	}
	if _, err := r.svc.CreateCampaign(ctx, adsv1.CreateCampaign{Caller: r.hub, User: "user:50", Title: "t", Kind: adsv1.KindView,
		Creative: &adsv1.Creative{Text: "x"}, Photo: []byte("not an image"), PricePer100: adsv1.Money{Asset: "TON", Minor: 100}, Key: "g"}); err == nil {
		t.Fatal("garbage photo accepted")
	}
	if _, err := r.svc.SaveCampaign(ctx, adsv1.SaveCampaign{Caller: r.hub, Campaign: adsv1.Campaign{Kind: adsv1.KindView, Title: "t",
		Creative: &adsv1.Creative{Text: "x"}, PricePer100: adsv1.Money{Asset: "TON", Minor: 100}}}); err == nil {
		t.Fatal("an operator-created view campaign must go through an advertiser")
	}
}
