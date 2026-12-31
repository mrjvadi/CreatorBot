package service_test

// The negative side of LAW-ADS-LINK-01: a request nobody clicked for, a
// click from a bot not showing the campaign, another person's click, an
// expired or forged intent, a leaked or foreign link — none of them is
// approved and none of them pays. And the advertiser's own link: inactive
// until a real join request proves it, then the same intent rules.

import (
	"context"
	"testing"
	"time"

	adsv1 "github.com/mrjvadi/platform-contracts/ads/v1"
	memberv1 "github.com/mrjvadi/platform-contracts/member/v1"
	publisherv1 "github.com/mrjvadi/platform-contracts/publisher/v1"
	sponsorv1 "github.com/mrjvadi/platform-contracts/sponsor/v1"
)

func sharedRig(t *testing.T) (*rig, *linkMaker, adsv1.Campaign, string) {
	t.Helper()
	r, l, c := newLinks(t)
	r.svc.MakeLinks(context.Background())
	if r.url(t, "inst_paid") == "" {
		t.Fatal("shared link not active")
	}
	return r, l, c, publisherv1.SharedLinkName(c.ID)
}

// A request with no click behind it — leaked link, organic join, a click
// in another bot for another user — stays pending and pays nobody. The
// latest valid click wins when two bots were clicked.
func TestARequestWithoutAValidIntentIsPendingAndPaysNobody(t *testing.T) {
	r, _, c, name := sharedRig(t)
	ctx := context.Background()
	at := r.now

	// No click at all.
	if d := r.decide(t, name, 1, at); d.Action != memberv1.JoinPending || d.Reason != "no_intent" {
		t.Fatalf("no click: %+v", d)
	}
	// Another person's click does not attribute this user.
	if err := r.click(t, "inst_paid", c.ID, 2, at); err != nil {
		t.Fatal(err)
	}
	if d := r.decide(t, name, 3, at.Add(time.Minute)); d.Action != memberv1.JoinPending {
		t.Fatalf("another user: %+v", d)
	}
	// An expired click: clicked 11 minutes before the request.
	if err := r.click(t, "inst_paid", c.ID, 4, at); err != nil {
		t.Fatal(err)
	}
	r.now = at.Add(11 * time.Minute)
	if d := r.decide(t, name, 4, at.Add(11*time.Minute)); d.Action != memberv1.JoinPending || d.Reason != "no_intent" {
		t.Fatalf("expired: %+v", d)
	}
	// A foreign link and a link for another chat.
	for _, e := range []memberv1.JoinDecideRequest{
		{Bot: "42", ChatID: linkChat, UserID: 5, LinkURL: "https://t.me/+foreign", CreatesJoinRequest: true, RequestedAt: r.now},
		{Bot: "42", ChatID: -999, UserID: 5, LinkURL: r.url(t, "inst_paid"), LinkName: name, CreatesJoinRequest: true, RequestedAt: r.now},
		{Bot: "42", ChatID: linkChat, UserID: 5, LinkURL: "https://t.me/+foreign", LinkName: name, CreatesJoinRequest: true, RequestedAt: r.now},
	} {
		d, err := r.svc.JoinDecide(ctx, e)
		if err != nil || d.Action != memberv1.JoinPending {
			t.Fatalf("forged %+v: %+v %v", e, d, err)
		}
	}
	if n := r.count(t, joinedRows); n != 0 {
		t.Fatalf("unattributed requests counted %d", n)
	}

	// Two clicks, two bots: the latest valid click wins, the other is void.
	if err := r.click(t, "inst_paid", c.ID, 6, r.now); err != nil {
		t.Fatal(err)
	}
	r.now = r.now.Add(time.Minute)
	if err := r.click(t, "inst_free", c.ID, 6, r.now); err != nil {
		t.Fatal(err)
	}
	if d := r.decide(t, name, 6, r.now.Add(time.Minute)); d.Action != memberv1.JoinApprove {
		t.Fatalf("last click: %+v", d)
	}
	if n := r.count(t, joinedRows+` and user_id = 6 and instance = 'inst_free'`); n != 1 {
		t.Fatal("the latest click did not win")
	}
	if n := r.count(t, `select count(*) from join_intents where user_id = 6 and voided_at is not null`); n != 1 {
		t.Fatalf("losing intent not voided: %d", n)
	}
}

// A click from a bot that is not showing the campaign records nothing, a
// replayed nonce with different facts is a forgery, and an intent row
// without ads' signature never approves.
func TestForgedClicksAndIntentsPayNobody(t *testing.T) {
	r, _, c, name := sharedRig(t)
	ctx := context.Background()
	at := r.now

	// A bot that is not showing this campaign: its users' clicks are not
	// this campaign's, however real the bot is.
	err := r.svc.JoinIntent(ctx, sponsorv1.JoinIntent{Instance: "inst_free", CampaignID: c.ID, ChatID: linkChat,
		UserID: 1, Nonce: "nonce-other-bot-1", ClickedAt: at})
	if err == nil {
		t.Fatal("a click from a bot not showing the campaign recorded")
	}
	// A bot creator does not know at all.
	err = r.svc.JoinIntent(ctx, sponsorv1.JoinIntent{Instance: "inst_stranger", CampaignID: c.ID, ChatID: linkChat,
		UserID: 1, Nonce: "nonce-stranger-1", ClickedAt: at})
	if err == nil {
		t.Fatal("a stranger bot recorded a click")
	}
	// Wrong chat for the campaign.
	err = r.svc.JoinIntent(ctx, sponsorv1.JoinIntent{Instance: "inst_paid", CampaignID: c.ID, ChatID: -999,
		UserID: 1, Nonce: "nonce-wrong-chat", ClickedAt: at})
	if err == nil {
		t.Fatal("a click for another chat recorded")
	}
	// Expired and future clicks.
	for _, clicked := range []time.Time{at.Add(-11 * time.Minute), at.Add(5 * time.Minute)} {
		err = r.svc.JoinIntent(ctx, sponsorv1.JoinIntent{Instance: "inst_paid", CampaignID: c.ID, ChatID: linkChat,
			UserID: 1, Nonce: "nonce-time-" + clicked.Format("150405"), ClickedAt: clicked})
		if err == nil {
			t.Fatalf("click at %v recorded", clicked)
		}
	}
	// One nonce, two different users: the second is a forgery.
	click := sponsorv1.JoinIntent{Instance: "inst_paid", CampaignID: c.ID, ChatID: linkChat,
		UserID: 7, Nonce: "nonce-replayed-1", ClickedAt: at}
	r.url(t, "inst_paid")
	if err := r.svc.JoinIntent(ctx, click); err != nil {
		t.Fatal(err)
	}
	if err := r.svc.JoinIntent(ctx, click); err != nil {
		t.Fatalf("the same click replayed: %v", err)
	}
	click.UserID = 8
	if err := r.svc.JoinIntent(ctx, click); err == nil {
		t.Fatal("a nonce replayed for another user recorded")
	}
	// An intent row written straight to the database, unsigned.
	if _, err := r.store.Pool().Exec(ctx, `
		insert into join_intents (campaign_id, chat_id, instance, kind, user_id, nonce, issued_at, expires_at)
		values ($1, $2, 'inst_paid', 'granted', 9, 'nonce-forged-row', $3, $4)`,
		c.ID, linkChat, at, at.Add(10*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if d := r.decide(t, name, 9, at.Add(time.Minute)); d.Action != memberv1.JoinPending || d.Reason != "intent_forged" {
		t.Fatalf("forged intent: %+v", d)
	}
	if n := r.count(t, joinedRows); n != 0 {
		t.Fatalf("forgeries counted %d", n)
	}
}

// The advertiser's own link: registered, shown to nobody, and only a real
// join request through it in the campaign's chat activates it. That
// proving request pays nobody; clicks after it follow the same rules.
func TestAnAdvertiserLinkIsInactiveUntilProvedByAJoinRequest(t *testing.T) {
	r, l, c := newLinks(t)
	ctx := context.Background()
	advURL := "https://t.me/+advertiser_own"
	if _, err := r.svc.SetCampaignLink(ctx, adsv1.SetCampaignLink{Caller: r.hub, ID: c.ID, JoinURL: advURL}); err != nil {
		t.Fatal(err)
	}
	// A public username link is refused outright.
	if _, err := r.svc.SetCampaignLink(ctx, adsv1.SetCampaignLink{Caller: r.hub, ID: c.ID, JoinURL: "https://t.me/publicname"}); err == nil {
		t.Fatal("a public link was registered")
	}
	r.svc.MakeLinks(ctx)
	if l.calls() != 0 {
		t.Fatalf("a system link was made over the advertiser's: %d", l.calls())
	}
	if u := r.url(t, "inst_paid"); u != "" {
		t.Fatalf("unproved advertiser link shown: %q", u)
	}
	if v := r.listed(t, c.ID); v.LinkState != adsv1.LinkStateAwaitingTest || v.LinkSource != adsv1.LinkSourceAdvertiser || v.JoinURL != advURL {
		t.Fatalf("%+v", v)
	}
	// A click before the proof records nothing.
	if err := r.click(t, "inst_paid", c.ID, 1, r.now); err == nil {
		t.Fatal("a click on an unproved link recorded")
	}
	// A request through it in another chat proves nothing.
	d, err := r.svc.JoinDecide(ctx, memberv1.JoinDecideRequest{Bot: "42", ChatID: -999, UserID: 1,
		LinkURL: advURL, CreatesJoinRequest: true, RequestedAt: r.now})
	if err != nil || d.Action != memberv1.JoinPending || d.Reason != "chat_mismatch" {
		t.Fatalf("wrong chat proof: %+v %v", d, err)
	}
	if u := r.url(t, "inst_paid"); u != "" {
		t.Fatalf("proved by the wrong chat: %q", u)
	}
	// The real proving request: activates, pays nobody, stays pending.
	d, err = r.svc.JoinDecide(ctx, memberv1.JoinDecideRequest{Bot: "42", ChatID: linkChat, UserID: 1,
		LinkURL: advURL, CreatesJoinRequest: true, RequestedAt: r.now})
	if err != nil || d.Action != memberv1.JoinPending || d.Reason != "link_verified" {
		t.Fatalf("proving request: %+v %v", d, err)
	}
	if u := r.url(t, "inst_paid"); u != advURL {
		t.Fatalf("proved link not shown: %q", u)
	}
	if n := r.count(t, joinedRows); n != 0 {
		t.Fatalf("the proving request counted %d", n)
	}
	// Now the same rules: click, request, approved, counted once.
	at := r.now.Add(time.Minute)
	if err := r.click(t, "inst_paid", c.ID, 2, at); err != nil {
		t.Fatal(err)
	}
	d, err = r.svc.JoinDecide(ctx, memberv1.JoinDecideRequest{Bot: "42", ChatID: linkChat, UserID: 2,
		LinkURL: advURL, CreatesJoinRequest: true, RequestedAt: at.Add(time.Minute)})
	if err != nil || d.Action != memberv1.JoinApprove {
		t.Fatalf("attributed request: %+v %v", d, err)
	}
	if n := r.count(t, joinedRows+` and user_id = 2 and instance = 'inst_paid'`); n != 1 {
		t.Fatal("advertiser-link join not counted to the click's bot")
	}
	// The same link cannot be registered to another campaign.
	other, err := r.svc.SaveCampaign(ctx, adsv1.SaveCampaign{Caller: r.hub, Campaign: adsv1.Campaign{
		ChatID: -600, Title: "Other", PricePer100: adsv1.Money{Asset: "TON", Minor: 1000}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.svc.SetCampaignLink(ctx, adsv1.SetCampaignLink{Caller: r.hub, ID: other.ID, JoinURL: advURL}); err == nil {
		t.Fatal("one link registered to two campaigns")
	}
	// Back to a system link: the advertiser's is dropped, never revoked by
	// the platform, and the system makes its own.
	if _, err := r.svc.SetCampaignLink(ctx, adsv1.SetCampaignLink{Caller: r.hub, ID: c.ID}); err != nil {
		t.Fatal(err)
	}
	r.svc.MakeLinks(ctx)
	r.svc.MaintainLinks(ctx)
	if u := r.url(t, "inst_paid"); u == "" || u == advURL {
		t.Fatalf("system link not shown: %q", u)
	}
	for _, revoked := range l.revoked {
		if revoked == advURL {
			t.Fatal("the platform revoked the advertiser's link")
		}
	}
}

// A system link Telegram did not make as a join-request link is revoked
// and never shown.
func TestAPlainSystemLinkIsRevokedAndNeverShown(t *testing.T) {
	r, l, c := newLinks(t)
	ctx := context.Background()
	plain := &plainLinkMaker{linkMaker: l}
	r.svc.SetPublisher(plain)
	r.svc.MakeLinks(ctx)
	if u := r.url(t, "inst_paid"); u != "" {
		t.Fatalf("plain link shown: %q", u)
	}
	if len(l.revoked) != 1 {
		t.Fatalf("plain link not revoked: %v", l.revoked)
	}
	if v := r.listed(t, c.ID); v.LinkState != adsv1.LinkStateFailed {
		t.Fatalf("%+v", v)
	}
}

type plainLinkMaker struct{ *linkMaker }

func (p *plainLinkMaker) LinkCreate(ctx context.Context, chat int64, name string, exp time.Time, _ bool) (memberv1.LinkReply, error) {
	rep, err := p.linkMaker.LinkCreate(ctx, chat, name, exp, false)
	return rep, err
}

// A future-dated (forged) request consumes nothing and records nothing:
// the real request at its real time still approves on the same intent. A
// request exactly at the intent's expiry is still inside the 10 minutes.
func TestAFutureDatedRequestConsumesNothingAndExpiryBoundaryApproves(t *testing.T) {
	r, _, c, name := sharedRig(t)
	ctx := context.Background()
	at := r.now
	if err := r.click(t, "inst_paid", c.ID, 1, at); err != nil {
		t.Fatal(err)
	}
	url := r.url(t, "inst_paid")
	if _, err := r.svc.JoinDecide(ctx, memberv1.JoinDecideRequest{Bot: "42", ChatID: linkChat, UserID: 1,
		LinkURL: url, LinkName: name, CreatesJoinRequest: true, RequestedAt: at.Add(time.Hour)}); err == nil {
		t.Fatal("a future-dated request was decided")
	}
	if n := r.count(t, `select count(*) from join_intents where user_id = 1 and consumed_at is not null`); n != 0 {
		t.Fatal("the forged request consumed the intent")
	}
	r.now = at.Add(10 * time.Minute)
	if d := r.decide(t, name, 1, at.Add(10*time.Minute)); d.Action != memberv1.JoinApprove {
		t.Fatalf("request at the expiry boundary: %+v", d)
	}
	if n := r.count(t, joinedRows+` and user_id = 1`); n != 1 {
		t.Fatalf("counted %d", n)
	}
}

// A retry after the intent was consumed and counted but the decision row
// was lost (crash in between) replays the approval and counts once; it is
// neither declined as a duplicate nor left pending.
func TestARetryAfterALostDecisionRowReplaysApprovalOnce(t *testing.T) {
	r, _, c, name := sharedRig(t)
	ctx := context.Background()
	at := r.now
	if err := r.click(t, "inst_paid", c.ID, 1, at); err != nil {
		t.Fatal(err)
	}
	if d := r.decide(t, name, 1, at.Add(time.Minute)); d.Action != memberv1.JoinApprove {
		t.Fatalf("first decision: %+v", d)
	}
	if _, err := r.store.Pool().Exec(ctx, `delete from join_requests where user_id = 1`); err != nil {
		t.Fatal(err)
	}
	d := r.decide(t, name, 1, at.Add(time.Minute))
	if d.Action != memberv1.JoinApprove || d.AttributionID == "" {
		t.Fatalf("retry decision: %+v", d)
	}
	if n := r.count(t, joinedRows+` and user_id = 1`); n != 1 {
		t.Fatalf("counted %d, want once", n)
	}
}
