package service_test

import (
	"context"
	"crypto/ed25519"
	"fmt"
	"sync"
	"testing"
	"time"

	adsv1 "github.com/mrjvadi/platform-contracts/ads/v1"
	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
	memberv1 "github.com/mrjvadi/platform-contracts/member/v1"
	publisherv1 "github.com/mrjvadi/platform-contracts/publisher/v1"
	sponsorv1 "github.com/mrjvadi/platform-contracts/sponsor/v1"

	"github.com/mrjvadi/ads/internal/store"
)

// linkMaker records the member-bot's link requests; fail answers them with an
// error instead.
type linkMaker struct {
	*fakePub
	mu    sync.Mutex
	names []string
	fail  error
}

func (l *linkMaker) LinkCreate(ctx context.Context, chat int64, name string, exp time.Time, joinRequest bool) (memberv1.LinkReply, error) {
	l.mu.Lock()
	l.names = append(l.names, name)
	fail := l.fail
	l.mu.Unlock()
	if fail != nil {
		return memberv1.LinkReply{}, fail
	}
	return l.fakePub.LinkCreate(ctx, chat, name, exp, joinRequest)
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

// click records an explicit click in a bot at at, as the product does
// before showing the shared link. It fails the test only when asked to:
// during a coverage gap a click records nothing, and that is the point.
func (r *rig) click(t *testing.T, instance string, campaign, user int64, at time.Time) error {
	t.Helper()
	if kind, err := r.store.PlacementKind(context.Background(), instance, linkChat); err != nil || kind == "" {
		r.url(t, instance) // the bot is showing the campaign: its placement is current
	}
	nonce := fmt.Sprintf("nonce-%s-%d-%d", instance, user, at.UnixNano())
	if at.Before(r.now.Add(-sponsorv1.JoinIntentTTL)) {
		// A click recorded when it happened, whose join request is only
		// delivered now (the member-bot's queue): written as JoinIntent
		// wrote it then, signature included.
		kind, err := r.store.PlacementKind(context.Background(), instance, linkChat)
		if err != nil || kind == "" {
			kind = "granted"
		}
		in := store.Intent{Campaign: campaign, ChatID: linkChat, Instance: instance, Kind: kind, User: user,
			Nonce: nonce, IssuedAt: at.UTC(), ExpiresAt: at.UTC().Add(sponsorv1.JoinIntentTTL)}
		in.Signature = ed25519.Sign(r.priv, []byte(fmt.Sprintf("ads-join-intent|%d|%d|%s|%s|%d|%s|%d|%d",
			in.Campaign, in.ChatID, in.Instance, in.Kind, in.User, in.Nonce,
			in.IssuedAt.Unix(), in.ExpiresAt.Unix())))
		_, _, err = r.store.RecordIntent(context.Background(), in)
		return err
	}
	saved := r.now
	r.now = at
	defer func() { r.now = saved }()
	return r.svc.JoinIntent(context.Background(), sponsorv1.JoinIntent{
		Instance: instance, CampaignID: campaign, ChatID: linkChat, UserID: user,
		Nonce: nonce, ClickedAt: at})
}

// decide is the member-bot asking about a join request through the shared
// link named name, at at.
func (r *rig) decide(t *testing.T, name string, user int64, at time.Time) memberv1.JoinDecision {
	t.Helper()
	campaign, _, err := publisherv1.ParseLinkName(name)
	if err != nil {
		t.Fatal(err)
	}
	var url string
	if err := r.store.Pool().QueryRow(context.Background(),
		`select url from campaign_shared_links where campaign_id = $1 and dropped_at is null`, campaign).Scan(&url); err != nil {
		t.Fatal(err)
	}
	d, err := r.svc.JoinDecide(context.Background(), memberv1.JoinDecideRequest{
		Bot: "42", ChatID: linkChat, UserID: user, LinkURL: url, LinkName: name,
		CreatesJoinRequest: true, RequestedAt: at})
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// report is a person joining or leaving through the campaign's shared
// link: a click in inst_paid, the join request it attributes, and the
// member-bot's word about a leave.
func (r *rig) report(t *testing.T, name string, user int64, left bool, at time.Time) {
	t.Helper()
	campaign, _, err := publisherv1.ParseLinkName(name)
	if err != nil {
		t.Fatal(err)
	}
	if left {
		var url string
		_ = r.store.Pool().QueryRow(context.Background(),
			`select url from campaign_shared_links where campaign_id = $1 and dropped_at is null`, campaign).Scan(&url)
		if err := r.svc.Join(context.Background(), publisherv1.Join{Bot: "42", AdvertiserChat: linkChat, Campaign: campaign,
			User: user, Link: name, LinkURL: url, Left: true, At: at, HasUsername: true}); err != nil {
			t.Fatal(err)
		}
		return
	}
	if at.After(r.now) {
		r.now = at // time passes until the request arrives
	}
	_ = r.click(t, "inst_paid", campaign, user, at.Add(-time.Minute))
	r.decide(t, name, user, at)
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

// Seats never wait for Telegram, a bot shows the campaign only once the
// campaign's one shared link is active, and every bot shows the same link:
// one link per campaign, however many bots carry it.
func TestOneSharedLinkForEveryBotAheadOfTheSlots(t *testing.T) {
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
	// Not made again, and the other bot shows the very same link.
	r.url(t, "inst_free")
	r.svc.MakeLinks(ctx)
	r.svc.MakeLinks(ctx)
	if free := r.url(t, "inst_free"); free != paid || l.calls() != 1 {
		t.Fatalf("%q %q, %d", free, paid, l.calls())
	}
	// The slot is a callback, not a URL button: shared, naming its campaign.
	for _, slot := range r.slots(t, "inst_paid", 2).Slots {
		if slot.ChatID == linkChat && (!slot.SharedLink || slot.CampaignID != c.ID) {
			t.Fatalf("slot %+v", slot)
		}
	}
	if v := r.listed(t, c.ID); v.LinkState != "" || v.JoinURL != paid || v.LinkSource != adsv1.LinkSourceSystem {
		t.Fatalf("%+v", v)
	}
	if n := r.count(t, `select count(*) from campaign_shared_links where campaign_id = $1 and dropped_at is null`, c.ID); n != 1 {
		t.Fatalf("%d shared links", n)
	}
}

// Only a join request matched to a click intent pays, to the click's bot,
// and only once: a replayed decision, a second bot's click and the
// product's own check all pay nothing more.
func TestOnlyAnAttributedJoinPaysAndOnce(t *testing.T) {
	r, l, c := newLinks(t)
	ctx := context.Background()
	r.svc.MakeLinks(ctx)
	if l.calls() != 1 {
		t.Fatalf("%d links", l.calls())
	}
	name := publisherv1.SharedLinkName(c.ID)
	// The product's own word: an old member, or one who came another way.
	r.now = r.now.Add(24 * time.Hour)
	r.join(t, "inst_paid", linkChat, 1, true)
	r.join(t, "inst_paid", linkChat, 1, false)
	r.join(t, "inst_paid", linkChat, 1, true)
	if n := r.count(t, joinedRows); n != 0 {
		t.Fatalf("product events counted %d", n)
	}
	// A click in inst_paid, then the request: approved and counted once,
	// however often the same request is decided again.
	at := r.now
	if err := r.click(t, "inst_paid", c.ID, 2, at.Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	if d := r.decide(t, name, 2, at); d.Action != memberv1.JoinApprove || d.AttributionID == "" {
		t.Fatalf("decision %+v", d)
	}
	if d := r.decide(t, name, 2, at); d.Action != memberv1.JoinApprove {
		t.Fatalf("replayed decision %+v", d)
	}
	// The same user clicking in the other bot and asking again: already
	// counted, declined, and the first bot keeps the attribution.
	if err := r.click(t, "inst_free", c.ID, 2, at.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if d := r.decide(t, name, 2, at.Add(2*time.Minute)); d.Action != memberv1.JoinDecline || d.Reason != "already_counted" {
		t.Fatalf("duplicate decision %+v", d)
	}
	r.join(t, "inst_free", linkChat, 2, true)
	if n := r.count(t, joinedRows); n != 1 || r.count(t, joinedRows+` and instance = 'inst_paid' and join_exact`) != 1 {
		t.Fatalf("%d rows", n)
	}
	if v := r.listed(t, c.ID); v.Joined != 1 || v.Members != 1 {
		t.Fatalf("shown %d/%d", v.Members, v.Joined)
	}
	// Out of order: the leave first, then the join it followed.
	r.report(t, name, 3, false, at)
	r.report(t, name, 3, true, at.Add(2*time.Hour))
	r.report(t, name, 3, false, at) // late duplicate: does not bring them back
	if r.count(t, joinedRows+` and user_id = 3 and left_at is null`) != 0 {
		t.Fatal("a late duplicate reopened a stay")
	}
	// Settlement: a week later the stayer pays the click's bot in full.
	r.now = at.Add(8 * 24 * time.Hour)
	if _, err := r.svc.Settle(ctx); err != nil {
		t.Fatal(err)
	}
	if n := r.count(t, `select count(*) from memberships where paid_minor > 0 and instance <> 'inst_paid'`); n != 0 {
		t.Fatalf("another bot paid: %d", n)
	}
	if n := r.count(t, `select paid_minor from memberships where user_id = 2 and instance = 'inst_paid'`); n == 0 {
		t.Fatal("the click's bot was not paid")
	}
}

func TestARejoinIsAStayOfItsOwnAndStaysAreNeverRemoved(t *testing.T) {
	r, _, c := newLinks(t)
	ctx := context.Background()
	r.svc.MakeLinks(ctx)
	name := publisherv1.SharedLinkName(c.ID)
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
	r.svc.MakeLinks(ctx)
	r.svc.MakeLinks(ctx) // the chat is held back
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
	if l.calls() != 2 || r.url(t, "inst_paid") == "" {
		t.Fatalf("%d calls", l.calls())
	}
}

func TestALinkWhoseBotCannotInviteIsMadeAgainByAnother(t *testing.T) {
	r, l, c := newLinks(t)
	ctx := context.Background()
	r.svc.MakeLinks(ctx)
	old := r.url(t, "inst_paid")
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
	// A request through the dropped link is nobody's: pending, no count.
	d, err := r.svc.JoinDecide(ctx, memberv1.JoinDecideRequest{Bot: "42", ChatID: linkChat, UserID: 9,
		LinkURL: old, LinkName: publisherv1.SharedLinkName(c.ID), CreatesJoinRequest: true, RequestedAt: r.now})
	if err != nil || d.Action != memberv1.JoinPending {
		t.Fatalf("dropped link decision %+v %v", d, err)
	}
	if n := r.count(t, joinedRows); n != 0 {
		t.Fatalf("dropped link counted %d", n)
	}
}

// An idle bot does not lose the campaign its link — the link is the
// campaign's, not the bot's — but an ended campaign's link is taken back.
func TestEndedCampaignLosesItsSharedLink(t *testing.T) {
	r, l, c := newLinks(t)
	ctx := context.Background()
	r.svc.MakeLinks(ctx)
	r.now = r.now.Add(8 * 24 * time.Hour)
	r.svc.MaintainLinks(ctx)
	if len(l.revoked) != 0 || r.url(t, "inst_free") == "" {
		t.Fatalf("idle: revoked %v", l.revoked)
	}
	if _, err := r.store.Pool().Exec(ctx, `update campaigns set state = 'deleted' where id = $1`, c.ID); err != nil {
		t.Fatal(err)
	}
	r.svc.MaintainLinks(ctx)
	if len(l.revoked) != 1 || r.count(t, `select count(*) from campaign_shared_links where revoked_at is null and url <> ''`) != 0 {
		t.Fatalf("ended: %v", l.revoked)
	}
}

// A campaign that had a link keeps showing it until the shared link is
// active. In that window the product's check counts, as before; after it,
// only an attributed request counts; nobody is counted twice.
func TestTheLegacyLinkCountsUntilTheSharedLinkIsActive(t *testing.T) {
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
	name := publisherv1.SharedLinkName(c.ID)
	r.report(t, name, 2, false, r.now)
	r.report(t, name, 4, false, r.now)
	if n := r.count(t, joinedRows); n != 3 || r.count(t, joinedRows+` and user_id = 3`) != 0 {
		t.Fatalf("%d counted", n)
	}
	if v := r.listed(t, c.ID); v.Joined != 3 {
		t.Fatalf("shown %d", v.Joined)
	}
}

// Telegram's cap on links is unknown: a refusal for it tells the operator
// once and then leaves the chat alone, however often the pass runs.
func TestTooManyLinksMakesRoomAndNeverLoops(t *testing.T) {
	r, l, _ := newLinks(t)
	ctx := context.Background()
	var told []int
	r.svc.OnLinkLimit(func(_ context.Context, _ int64, n int) { told = append(told, n) })
	l.failWith(errorsv1.New(errorsv1.CodeResourceExhausted, "full").WithReason(memberv1.ReasonLinkLimit))
	for range 10 {
		r.svc.MakeLinks(ctx)
		r.now = r.now.Add(time.Minute)
	}
	if l.calls() != 1 || len(told) != 1 {
		t.Fatalf("%d calls, told %v", l.calls(), told)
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
