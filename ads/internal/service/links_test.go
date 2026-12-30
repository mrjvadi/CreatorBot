package service_test

import (
	"context"
	"sync"
	"testing"
	"time"

	adsv1 "github.com/mrjvadi/platform-contracts/ads/v1"
	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
	memberv1 "github.com/mrjvadi/platform-contracts/member/v1"
	publisherv1 "github.com/mrjvadi/platform-contracts/publisher/v1"
)

// linkMaker records the member-bot's link requests; fail answers them with an
// error instead.
type linkMaker struct {
	*fakePub
	mu    sync.Mutex
	names []string
	fail  error
}

func (l *linkMaker) LinkCreate(ctx context.Context, chat int64, name string, exp time.Time) (memberv1.LinkReply, error) {
	l.mu.Lock()
	l.names = append(l.names, name)
	fail := l.fail
	l.mu.Unlock()
	if fail != nil {
		return memberv1.LinkReply{}, fail
	}
	return l.fakePub.LinkCreate(ctx, chat, name, exp)
}

func (l *linkMaker) calls() int       { l.mu.Lock(); defer l.mu.Unlock(); return len(l.names) }
func (l *linkMaker) failWith(e error) { l.mu.Lock(); defer l.mu.Unlock(); l.fail = e }

const linkChat = int64(-500)

// newLinks is a service with one platform campaign made today: no legacy link.
// The two campaigns of setup are paused so the seats are this one's.
func newLinks(t *testing.T) (*rig, *linkMaker, adsv1.Campaign) {
	t.Helper()
	r := setup(t)
	ctx := context.Background()
	if _, err := r.store.Pool().Exec(ctx, `drop trigger test_legacy on campaigns; update campaigns set state = 'paused'`); err != nil {
		t.Fatal(err)
	}
	l := &linkMaker{fakePub: newFakePub()}
	r.svc.SetPublisher(l)
	c, err := r.svc.SaveCampaign(ctx, adsv1.SaveCampaign{Caller: r.hub, Campaign: adsv1.Campaign{ChatID: linkChat, Title: "Linked",
		JoinURL: "https://t.me/+ignored", PricePer100: adsv1.Money{Asset: "TON", Minor: 100000}}})
	if err != nil {
		t.Fatal(err)
	}
	return r, l, c
}

// url is what a paid bot granting two seats shows for the linked campaign.
func (r *rig) url(t *testing.T, instance string) string {
	t.Helper()
	for _, s := range r.slots(t, instance, 2).Slots {
		if s.ChatID == linkChat {
			return s.JoinURL
		}
	}
	return ""
}

// report is the member-bot's word about a join or leave through the link
// named name.
func (r *rig) report(t *testing.T, name string, user int64, left bool, at time.Time) {
	t.Helper()
	campaign, link, err := publisherv1.ParseLinkName(name)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.svc.Join(context.Background(), publisherv1.Join{Bot: "42", AdvertiserChat: linkChat, Campaign: campaign, Chat: link, User: user,
		Link: name, Left: left, At: at, HasUsername: true}); err != nil {
		t.Fatal(err)
	}
}

func (r *rig) count(t *testing.T, query string, args ...any) int {
	t.Helper()
	var n int
	if err := r.store.Pool().QueryRow(context.Background(), query, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func (r *rig) listed(t *testing.T, id int64) adsv1.Campaign {
	t.Helper()
	list, err := r.svc.Campaigns(context.Background(), adsv1.AdminRequest{Caller: r.hub})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range list.Items {
		if c.ID == id {
			return c
		}
	}
	t.Fatalf("no campaign %d", id)
	return adsv1.Campaign{}
}

const joinedRows = `select count(*) from memberships where chat_id = -500 and joined_at is not null`

// Seats never wait for Telegram, a bot shows the campaign only once its own
// link exists, and each bot has one of its own.
func TestEveryBotGetsItsOwnLinkAheadOfTheSlots(t *testing.T) {
	r, l, c := newLinks(t)
	ctx := context.Background()
	if u := r.url(t, "inst_paid"); u != "" || l.calls() != 0 {
		t.Fatalf("shown before the link: %q, %d calls", u, l.calls())
	}
	if v := r.listed(t, c.ID); v.LinkState != adsv1.LinkStatePending || v.JoinURL != "" {
		t.Fatalf("%+v", v)
	}
	r.svc.MakeLinks(ctx)
	paid := r.url(t, "inst_paid")
	if paid == "" || l.calls() != 1 {
		t.Fatalf("%q, %d", paid, l.calls())
	}
	// Not made again for the same pair; another pair gets another link.
	r.url(t, "inst_paid")
	r.url(t, "inst_free")
	r.svc.MakeLinks(ctx)
	r.svc.MakeLinks(ctx)
	if free := r.url(t, "inst_free"); free == "" || free == paid || l.calls() != 2 {
		t.Fatalf("%q %q, %d", free, paid, l.calls())
	}
	if v := r.listed(t, c.ID); v.LinkState != "" {
		t.Fatalf("%q", v.LinkState)
	}
}

func TestOnlyAJoinThroughThePairsLinkPaysAndOnce(t *testing.T) {
	r, l, c := newLinks(t)
	ctx := context.Background()
	r.url(t, "inst_paid")
	r.url(t, "inst_free")
	r.svc.MakeLinks(ctx)
	r.now = r.now.Add(time.Minute)
	r.svc.MakeLinks(ctx)
	if l.calls() != 2 {
		t.Fatalf("%d links", l.calls())
	}
	var paid, free string
	if err := r.store.Pool().QueryRow(ctx, `select 'bot:' || campaign_id || ':' || id from campaign_links where instance = 'inst_paid'`).Scan(&paid); err != nil {
		t.Fatal(err)
	}
	if err := r.store.Pool().QueryRow(ctx, `select 'bot:' || campaign_id || ':' || id from campaign_links where instance = 'inst_free'`).Scan(&free); err != nil {
		t.Fatal(err)
	}
	// The product's own word, long after the links: an old member, or one who
	// came another way. Nothing.
	r.now = r.now.Add(24 * time.Hour)
	r.join(t, "inst_paid", linkChat, 1, true)
	r.join(t, "inst_paid", linkChat, 1, false)
	r.join(t, "inst_paid", linkChat, 1, true)
	if n := r.count(t, joinedRows); n != 0 {
		t.Fatalf("product events counted %d", n)
	}
	// A real join through a bot's link, delivered twice by two pool bots.
	at := r.now
	r.report(t, paid, 2, false, at)
	r.report(t, paid, 2, false, at)
	// The same user through the other bot: already counted.
	r.report(t, free, 2, false, at.Add(time.Minute))
	// The product sees them inside too: still once.
	r.join(t, "inst_free", linkChat, 2, true)
	if n := r.count(t, joinedRows); n != 1 || r.count(t, joinedRows+` and instance = 'inst_paid' and join_exact`) != 1 {
		t.Fatalf("%d rows", n)
	}
	if v := r.listed(t, c.ID); v.Joined != 1 || v.Members != 1 {
		t.Fatalf("shown %d/%d", v.Members, v.Joined)
	}
	// Out of order: the leave first, then the join it followed.
	r.report(t, paid, 3, false, at)
	r.report(t, paid, 3, true, at.Add(2*time.Hour))
	r.report(t, paid, 3, false, at) // late duplicate: does not bring them back
	if r.count(t, joinedRows+` and user_id = 3 and left_at is null`) != 0 {
		t.Fatal("a late duplicate reopened a stay")
	}
	// Settlement: a week later the stayer pays the right bot in full.
	r.now = at.Add(8 * 24 * time.Hour)
	if _, err := r.svc.Settle(ctx); err != nil {
		t.Fatal(err)
	}
	if n := r.count(t, `select count(*) from memberships where paid_minor > 0 and instance <> 'inst_paid'`); n != 0 {
		t.Fatalf("another bot paid: %d", n)
	}
	if n := r.count(t, `select paid_minor from memberships where user_id = 2 and instance = 'inst_paid'`); n == 0 {
		t.Fatal("the link's bot was not paid")
	}
}

func TestARejoinIsAStayOfItsOwnAndStaysAreNeverRemoved(t *testing.T) {
	r, _, _ := newLinks(t)
	ctx := context.Background()
	r.url(t, "inst_paid")
	r.svc.MakeLinks(ctx)
	var name string
	if err := r.store.Pool().QueryRow(ctx, `select 'bot:' || campaign_id || ':' || id from campaign_links`).Scan(&name); err != nil {
		t.Fatal(err)
	}
	at := r.now
	r.report(t, name, 7, false, at)
	r.report(t, name, 7, true, at.Add(time.Hour))
	r.report(t, name, 7, false, at.Add(2*time.Hour))
	r.join(t, "inst_paid", linkChat, 7, false) // at r.now = at: older than the stay, ignored
	r.now = at.Add(3 * time.Hour)
	r.join(t, "inst_paid", linkChat, 7, false) // a check, not a report: approximate
	if n := r.count(t, `select count(*) from membership_stays where user_id = 7 and link <> ''`); n != 2 {
		t.Fatalf("%d stays", n)
	}
	if n := r.count(t, `select count(*) from membership_stays where user_id = 7 and join_exact and left_exact`); n != 1 {
		t.Fatalf("%d exact stays", n)
	}
	if n := r.count(t, `select count(*) from membership_stays where user_id = 7 and left_at is not null and not left_exact`); n != 1 {
		t.Fatalf("%d approximate stays", n)
	}
	if r.count(t, `select count(*) from memberships where user_id = 7`) != 1 {
		t.Fatal("more than one paying row")
	}
	for _, q := range []string{`delete from membership_stays`, `delete from campaigns where chat_id = -500`} {
		if _, err := r.store.Pool().Exec(ctx, q); err == nil {
			t.Fatalf("%s went through", q)
		}
	}
}

func TestALinkFailureIsTriedAgainAndARateLimitIsHonoured(t *testing.T) {
	r, l, c := newLinks(t)
	ctx := context.Background()
	l.failWith(errorsv1.New(errorsv1.CodeResourceExhausted, "slow down").WithDetail(memberv1.DetailRetryAfter, "600"))
	r.url(t, "inst_paid")
	r.url(t, "inst_free")
	r.svc.MakeLinks(ctx)
	r.svc.MakeLinks(ctx) // the chat is held back, the other bot's link too
	if l.calls() != 1 {
		t.Fatalf("%d calls", l.calls())
	}
	if v := r.listed(t, c.ID); v.LinkState != adsv1.LinkStateFailed {
		t.Fatalf("%q", v.LinkState)
	}
	l.failWith(nil)
	r.now = r.now.Add(9 * time.Minute)
	r.svc.MakeLinks(ctx)
	if l.calls() != 1 {
		t.Fatal("asked before Telegram allowed it")
	}
	r.now = r.now.Add(2 * time.Minute)
	r.svc.MakeLinks(ctx)
	if l.calls() != 2 || r.count(t, `select count(*) from campaign_links where url <> ''`) != 1 {
		t.Fatalf("%d calls", l.calls())
	}
}

func TestALinkWhoseBotCannotInviteIsMadeAgainByAnother(t *testing.T) {
	r, l, c := newLinks(t)
	ctx := context.Background()
	r.url(t, "inst_paid")
	r.svc.MakeLinks(ctx)
	old := r.url(t, "inst_paid")
	var name string
	if err := r.store.Pool().QueryRow(ctx, `select 'bot:' || campaign_id || ':' || id from campaign_links`).Scan(&name); err != nil {
		t.Fatal(err)
	}
	r.standing.bots, r.standing.noRight = []string{"other_bot"}, []string{"pool_bot"}
	r.svc.MaintainLinks(ctx)
	r.now = r.now.Add(2 * time.Minute)
	r.svc.MaintainLinks(ctx)
	if u := r.url(t, "inst_paid"); u != "" {
		t.Fatalf("a dead link still shown: %q", u)
	}
	if v := r.listed(t, c.ID); v.LinkState != adsv1.LinkStatePending {
		t.Fatalf("%q", v.LinkState)
	}
	r.svc.MakeLinks(ctx)
	if u := r.url(t, "inst_paid"); u == "" || u == old {
		t.Fatalf("not replaced: %q", u)
	}
	if len(l.revoked) != 1 || l.revoked[0] != old {
		t.Fatalf("revoked %v", l.revoked)
	}
	// A late report through the dropped link still finds its bot.
	r.report(t, name, 9, false, r.now)
	if r.count(t, joinedRows+` and instance = 'inst_paid'`) != 1 {
		t.Fatal("late join lost")
	}
}

func TestEndedCampaignsAndIdleBotsLoseTheirLinks(t *testing.T) {
	r, l, c := newLinks(t)
	ctx := context.Background()
	r.url(t, "inst_paid")
	r.url(t, "inst_free")
	r.svc.MakeLinks(ctx)
	r.now = r.now.Add(time.Minute)
	r.svc.MakeLinks(ctx)
	r.now = r.now.Add(8 * 24 * time.Hour)
	r.url(t, "inst_free") // still asking
	r.svc.MaintainLinks(ctx)
	if len(l.revoked) != 1 {
		t.Fatalf("idle: %v", l.revoked)
	}
	if _, err := r.store.Pool().Exec(ctx, `update campaigns set state = 'deleted' where id = $1`, c.ID); err != nil {
		t.Fatal(err)
	}
	r.svc.MaintainLinks(ctx)
	if len(l.revoked) != 2 || r.count(t, `select count(*) from campaign_links where revoked_at is null`) != 0 {
		t.Fatalf("ended: %v", l.revoked)
	}
}

// A campaign that had a link keeps showing it until the bot's own is made. In
// that window the product's check counts, as before; the member-bot counts
// joins through the new link; nobody is counted twice.
func TestTheLegacyLinkCountsUntilTheBotHasItsOwn(t *testing.T) {
	r, l, c := newLinks(t)
	ctx := context.Background()
	if _, err := r.store.Pool().Exec(ctx, `update campaigns set legacy_url = 'https://t.me/+before' where id = $1`, c.ID); err != nil {
		t.Fatal(err)
	}
	if u := r.url(t, "inst_paid"); u != "https://t.me/+before" {
		t.Fatalf("%q", u)
	}
	r.join(t, "inst_paid", linkChat, 1, true)
	r.svc.MakeLinks(ctx)
	if u := r.url(t, "inst_paid"); u == "https://t.me/+before" || u == "" || l.calls() != 1 {
		t.Fatalf("%q", u)
	}
	// A cached reply may still show the old link for a while.
	r.now = r.now.Add(15 * time.Minute)
	r.join(t, "inst_paid", linkChat, 2, true)
	r.now = r.now.Add(10 * time.Minute)
	r.join(t, "inst_paid", linkChat, 3, true)
	var name string
	if err := r.store.Pool().QueryRow(ctx, `select 'bot:' || campaign_id || ':' || id from campaign_links`).Scan(&name); err != nil {
		t.Fatal(err)
	}
	r.report(t, name, 2, false, r.now)
	r.report(t, name, 4, false, r.now)
	if n := r.count(t, joinedRows); n != 3 || r.count(t, joinedRows+` and user_id = 3`) != 0 {
		t.Fatalf("%d counted", n)
	}
	if v := r.listed(t, c.ID); v.Joined != 3 {
		t.Fatalf("shown %d", v.Joined)
	}
}

// Telegram's cap on links is unknown: a refusal for it revokes the links shown
// longest ago, tells the operator once, and then leaves the chat alone.
func TestTooManyLinksMakesRoomAndNeverLoops(t *testing.T) {
	r, l, c := newLinks(t)
	ctx := context.Background()
	var told []int
	r.svc.OnLinkLimit(func(_ context.Context, _ int64, n int) { told = append(told, n) })
	r.url(t, "inst_free")
	r.svc.MakeLinks(ctx)
	r.now = r.now.Add(2 * time.Hour) // the free bot's link is now idle
	r.url(t, "inst_paid")
	l.failWith(errorsv1.New(errorsv1.CodeResourceExhausted, "full").WithReason(memberv1.ReasonLinkLimit))
	for range 10 {
		r.svc.MakeLinks(ctx)
		r.now = r.now.Add(time.Minute)
		// A new request for the chat is not asked of Telegram either.
		r.url(t, "inst_free")
	}
	if l.calls() != 2 || len(told) != 1 || told[0] != 1 {
		t.Fatalf("%d calls, told %v", l.calls(), told)
	}
	r.svc.MaintainLinks(ctx)
	if n := r.count(t, `select count(*) from campaign_links where instance = 'inst_free' and campaign_id = $1 and dropped_at is not null and revoked_at is not null`, c.ID); n != 1 {
		t.Fatalf("%d revoked", n)
	}
	// An hour later it is tried again.
	l.failWith(nil)
	r.now = r.now.Add(time.Hour)
	r.svc.MakeLinks(ctx)
	if r.url(t, "inst_paid") == "" {
		t.Fatal("never tried again")
	}
}

// A member-bot that missed the confirmation sends an event again: a repeated
// join changes nothing, and an old leave does not end a later rejoin.
func TestRepeatedReportsAreHarmless(t *testing.T) {
	r, name := gapRig(t)
	start := r.now
	r.report(t, name, 1, false, start)
	r.report(t, name, 1, false, start)
	r.report(t, name, 1, true, start.Add(time.Hour))
	r.report(t, name, 1, false, start.Add(2*time.Hour))
	r.report(t, name, 1, true, start.Add(time.Hour))
	if r.count(t, `select count(*) from memberships where user_id = 1 and left_at is null`) != 1 ||
		r.count(t, `select count(*) from membership_stays where user_id = 1`) != 2 {
		t.Fatal("a repeated report changed the stays")
	}
}
