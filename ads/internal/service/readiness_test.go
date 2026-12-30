package service_test

import (
	"context"
	"errors"
	memberv1 "github.com/mrjvadi/platform-contracts/member/v1"
	"sync"
	"testing"
	"time"

	adsv1 "github.com/mrjvadi/platform-contracts/ads/v1"
	sponsorv1 "github.com/mrjvadi/platform-contracts/sponsor/v1"

	"github.com/mrjvadi/ads/internal/clients"
	"github.com/mrjvadi/ads/internal/store"
)

// fakeStanding stands in for the member service. Every chat is covered unless
// it is listed in off; down makes every call fail.
type fakeStanding struct {
	mu   sync.Mutex
	off  map[int64]bool
	down bool
	asks int
	// bots replaces the pool bots seen with the invite right; noRight are
	// seen without it. nil bots is the one bot that makes the fake links.
	bots, noRight []string
}

func newStanding() *fakeStanding { return &fakeStanding{off: map[int64]bool{}} }

func (f *fakeStanding) set(chat int64, covered bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.off[chat] = !covered
}

func (f *fakeStanding) setDown(d bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.down = d
}

func (f *fakeStanding) asked() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.asks
}

func (f *fakeStanding) Standing(_ context.Context, chat int64) (clients.StandingInfo, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asks++
	if f.down {
		return clients.StandingInfo{}, errors.New("member service down")
	}
	bots := f.bots
	if bots == nil {
		bots = []string{"pool_bot"}
	}
	return clients.StandingInfo{Covered: !f.off[chat], Bots: bots, NoRight: f.noRight}, nil
}

func (f *fakeStanding) Suggest(_ context.Context, n int) ([]clients.SuggestedBot, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.down {
		return nil, errors.New("member service down")
	}
	all := []clients.SuggestedBot{
		{Username: "m1_bot", AddURL: "https://t.me/m1_bot?startchannel&admin=invite_users"},
		{Username: "m2_bot", AddURL: "https://t.me/m2_bot?startchannel&admin=invite_users"},
		{Username: "m3_bot", AddURL: "https://t.me/m3_bot?startchannel&admin=invite_users"},
		{Username: "m4_bot", AddURL: "https://t.me/m4_bot?startchannel&admin=invite_users"},
	}
	return all[:min(n, len(all))], nil
}

func (f *fakeStanding) Pool(context.Context) ([]clients.PoolBot, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.down {
		return nil, errors.New("member service down")
	}
	return []clients.PoolBot{{Username: "m1_bot", Chats: 3, ChecksPerHour: 40, Healthy: true}}, nil
}

type notice struct {
	campaign adsv1.Campaign
	r        adsv1.Readiness
}

type notices struct {
	mu  sync.Mutex
	got []notice
}

func (n *notices) hear(_ context.Context, c adsv1.Campaign, r adsv1.Readiness) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.got = append(n.got, notice{c, r})
}

func (n *notices) all() []notice {
	n.mu.Lock()
	defer n.mu.Unlock()
	return append([]notice(nil), n.got...)
}

func (r *rig) readiness(t *testing.T, id int64) string {
	t.Helper()
	c, err := r.store.Campaign(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return c.Readiness
}

func (r *rig) campaignOn(t *testing.T, chat int64) store.Campaign {
	t.Helper()
	list, err := r.store.CampaignsByChat(context.Background(), chat)
	if err != nil || len(list) == 0 {
		t.Fatalf("no campaign on %d: %v", chat, err)
	}
	return list[0]
}

func chatsOf(s sponsorv1.Slots) map[int64]bool {
	out := map[int64]bool{}
	for _, sl := range s.Slots {
		out[sl.ChatID] = true
	}
	return out
}

func TestAnUncoveredCampaignNeverEntersAnySeat(t *testing.T) {
	r := setup(t)
	ctx := context.Background()
	if got := chatsOf(r.slots(t, "inst_paid", 2)); !got[-100] || !got[-200] {
		t.Fatalf("both covered campaigns should be dealt: %v", got)
	}
	r.standing.set(-200, false)
	r.svc.OnStandingChanged(ctx, -200)
	got := chatsOf(r.slots(t, "inst_paid", 2))
	if got[-200] || !got[-100] {
		t.Fatalf("an uncovered campaign took a seat (or the covered one lost it): %v", got)
	}
	// Not even the free bot's owned main seat is given to an uncovered main sponsor.
	r.standing.set(-100, false)
	r.svc.OnStandingChanged(ctx, -100)
	if s := r.slots(t, "inst_free", 0); len(s.Slots) != 0 {
		t.Fatalf("an uncovered main sponsor took the free bot's seat: %+v", s)
	}
}

func TestACampaignIsNeverCoveredWithoutAPositiveAnswer(t *testing.T) {
	r := setup(t)
	ctx := context.Background()
	r.standing.setDown(true)
	c, err := r.svc.CreateCampaign(ctx, adsv1.CreateCampaign{Caller: r.hub, User: "user:5", ChatID: -400, Title: "x", JoinURL: "https://t.me/+x",
		PricePer100: adsv1.Money{Asset: "TON", Minor: 1000}, Key: "k"})
	if err != nil {
		t.Fatal(err)
	}
	if c.Readiness != adsv1.ReadinessUnchecked {
		t.Fatalf("with the member service down a new campaign is %q, want unchecked", c.Readiness)
	}
	if _, err := r.svc.DecideCampaign(ctx, adsv1.DecideCampaign{Caller: r.hub, ID: c.ID, Approve: true, By: "user:1"}); err != nil {
		t.Fatal(err)
	}
	if got := r.readiness(t, c.ID); got != store.ReadinessUnchecked {
		t.Fatalf("approving while the service is down made it %q", got)
	}
	if chatsOf(r.slots(t, "inst_paid", 3))[-400] {
		t.Fatal("an unchecked campaign was placed")
	}
}

func TestWhenTheMemberServiceIsDownTheLastKnownStateStandsInBothDirections(t *testing.T) {
	r := setup(t)
	ctx := context.Background()
	other := r.campaignOn(t, -200)
	r.standing.setDown(true)
	r.now = r.now.Add(10 * time.Minute) // past any cache
	r.svc.Sweep(ctx)
	r.svc.OnStandingChanged(ctx, -200)
	if got := r.readiness(t, other.ID); got != store.ReadinessCovered {
		t.Fatalf("an outage uncovered a covered campaign: %q", got)
	}
	// An uncovered one stays uncovered through an outage too.
	r.standing.setDown(false)
	r.standing.set(-200, false)
	r.svc.OnStandingChanged(ctx, -200)
	r.standing.setDown(true)
	r.standing.set(-200, true)
	r.svc.OnStandingChanged(ctx, -200)
	if got := r.readiness(t, other.ID); got != store.ReadinessNeeds {
		t.Fatalf("an outage covered an uncovered campaign by guess: %q", got)
	}
}

// The member-bot is out from day 8: what was earned up to then is paid, the
// time after it never is.
func TestAnUncoveredCampaignPaysOnlyUpToTheLoss(t *testing.T) {
	r := setup(t)
	ctx := context.Background()
	const adv = "user:9"
	c := r.approvedCampaign(t, adv, -300, 1000, 5000)
	r.slots(t, "inst_paid", 3)
	r.stays(t, "inst_paid", -300, 1, 2)
	r.now = start.Add(8 * 24 * time.Hour)

	r.standing.set(-300, false)
	r.event(memberv1.StandingChanged{ChatID: -300, At: r.now})
	r.now = r.now.Add(24 * time.Hour)
	rep, err := r.svc.Settle(ctx)
	if err != nil || rep.Settlements != 1 {
		t.Fatalf("the time before the loss: %+v %v", rep, err)
	}
	mine, _ := r.svc.MyCampaigns(ctx, adsv1.ForUser{Caller: r.hub, User: adv})
	if mine.Items[0].Spent.Minor != 2000 || mine.Items[0].ID != c.ID {
		t.Fatalf("spend: %+v", mine.Items[0])
	}

	r.now = r.now.Add(7 * 24 * time.Hour)
	r.standing.set(-300, true)
	r.svc.OnStandingChanged(ctx, -300)
	r.svc.RecheckGaps(ctx)
	if rep, err = r.svc.Settle(ctx); err != nil || rep.Settlements != 0 {
		t.Fatalf("nothing more is owed: %+v %v", rep, err)
	}
}

func TestAnUncoveredCampaignCannotSpendEvenIfASettlementIsAlreadyOnItsWay(t *testing.T) {
	r := setup(t)
	ctx := context.Background()
	c := r.approvedCampaign(t, "user:9", -300, 1000, 5000)
	if _, err := r.store.SetReadiness(ctx, c.ID, store.ReadinessNeeds, r.now); err != nil {
		t.Fatal(err)
	}
	_, err := r.store.OpenSettlement(ctx, store.Settlement{Day: start, Instance: "inst_paid", Owner: "user:7", Members: 1, GrossMinor: 100, FeeMinor: 10, Asset: "TON"},
		nil, []store.Spend{{Campaign: c.ID, Minor: 100}})
	if !errors.Is(err, store.ErrBudgetExhausted) {
		t.Fatalf("a settlement drew on an uncovered campaign: %v", err)
	}
}

func TestTheAdvertiserIsToldOncePerTransition(t *testing.T) {
	r := setup(t)
	ctx := context.Background()
	var n notices
	r.svc.OnReadiness(n.hear)
	r.standing.set(-400, false)
	c, err := r.svc.CreateCampaign(ctx, adsv1.CreateCampaign{Caller: r.hub, User: "user:5", ChatID: -400, Title: "x", JoinURL: "https://t.me/+x",
		PricePer100: adsv1.Money{Asset: "TON", Minor: 1000}, Key: "k"})
	if err != nil {
		t.Fatal(err)
	}
	if got := n.all(); len(got) != 1 || got[0].r.State != adsv1.ReadinessNeeds || len(got[0].r.Bots) != 3 || got[0].campaign.ID != c.ID {
		t.Fatalf("the first check should send one notice with three bots: %+v", got)
	}
	// Looking again, by sweep, event, or approval, repeats nothing.
	r.now = r.now.Add(10 * time.Minute)
	r.svc.Sweep(ctx)
	r.svc.OnStandingChanged(ctx, -400)
	if _, err := r.svc.DecideCampaign(ctx, adsv1.DecideCampaign{Caller: r.hub, ID: c.ID, Approve: true, By: "user:1"}); err != nil {
		t.Fatal(err)
	}
	if got := n.all(); len(got) != 1 {
		t.Fatalf("a repeat check told the advertiser again: %d notices", len(got))
	}
	// Covered: one «activated» notice with no bots; then silence.
	r.standing.set(-400, true)
	r.svc.OnStandingChanged(ctx, -400)
	r.svc.OnStandingChanged(ctx, -400)
	got := n.all()
	if len(got) != 2 || got[1].r.State != adsv1.ReadinessCovered || len(got[1].r.Bots) != 0 {
		t.Fatalf("activation notice: %+v", got)
	}
	// Losing the bot again is a new transition.
	r.standing.set(-400, false)
	r.svc.OnStandingChanged(ctx, -400)
	if got := n.all(); len(got) != 3 || got[2].r.State != adsv1.ReadinessNeeds {
		t.Fatalf("lost-coverage notice: %+v", got)
	}
}

func TestACampaignFirstFoundCoveredAndThePlatformsOwnSendNoNotice(t *testing.T) {
	r := setup(t)
	ctx := context.Background()
	var n notices
	r.svc.OnReadiness(n.hear)
	if _, err := r.svc.CreateCampaign(ctx, adsv1.CreateCampaign{Caller: r.hub, User: "user:5", ChatID: -400, Title: "x", JoinURL: "https://t.me/+x",
		PricePer100: adsv1.Money{Asset: "TON", Minor: 1000}, Key: "k"}); err != nil {
		t.Fatal(err)
	}
	r.standing.set(-100, false) // the platform's own main sponsor
	r.svc.OnStandingChanged(ctx, -100)
	if got := n.all(); len(got) != 0 {
		t.Fatalf("unexpected notices: %+v", got)
	}
}

func TestConcurrentChecksTellTheAdvertiserOnce(t *testing.T) {
	r := setup(t)
	ctx := context.Background()
	var n notices
	r.svc.OnReadiness(n.hear)
	r.standing.set(-400, false)
	c, err := r.svc.CreateCampaign(ctx, adsv1.CreateCampaign{Caller: r.hub, User: "user:5", ChatID: -400, Title: "x", JoinURL: "https://t.me/+x",
		PricePer100: adsv1.Money{Asset: "TON", Minor: 1000}, Key: "k"})
	if err != nil {
		t.Fatal(err)
	}
	_ = c
	r.standing.set(-400, true)
	var wg sync.WaitGroup
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r.svc.OnStandingChanged(ctx, -400)
		}()
	}
	wg.Wait()
	if got := n.all(); len(got) != 2 {
		t.Fatalf("12 racing checks sent %d notices, want the 1 needs + 1 covered", len(got))
	}
}

func TestAnswersAreReusedForAMinuteAndARecheckBypassesTheCache(t *testing.T) {
	r := setup(t)
	ctx := context.Background()
	c := r.campaignOn(t, -200)
	r.svc.Sweep(ctx) // may ask; the cache is fresh from setup
	base := r.standing.asked()
	r.svc.Sweep(ctx)
	if r.standing.asked() != base {
		t.Fatalf("a second sweep inside a minute asked again (%d -> %d)", base, r.standing.asked())
	}
	if _, err := r.svc.Readiness(ctx, adsv1.ReadinessRequest{Caller: r.hub, ID: c.ID}); err != nil {
		t.Fatal(err)
	}
	if r.standing.asked() != base {
		t.Fatal("a plain view skipped the cache")
	}
	if _, err := r.svc.Readiness(ctx, adsv1.ReadinessRequest{Caller: r.hub, ID: c.ID, Recheck: true}); err != nil {
		t.Fatal(err)
	}
	if r.standing.asked() != base+1 {
		t.Fatal("a recheck did not ask the member service")
	}
	r.now = r.now.Add(61 * time.Second)
	r.svc.Sweep(ctx)
	if r.standing.asked() <= base+1 {
		t.Fatal("an old answer was reused after a minute")
	}
}

func TestReadinessIsForTheOwnerOrAnOperatorAndListsTheLeastLoadedBots(t *testing.T) {
	r := setup(t)
	ctx := context.Background()
	r.standing.set(-400, false)
	c, err := r.svc.CreateCampaign(ctx, adsv1.CreateCampaign{Caller: r.hub, User: "user:5", ChatID: -400, Title: "x", JoinURL: "https://t.me/+x",
		PricePer100: adsv1.Money{Asset: "TON", Minor: 1000}, Key: "k"})
	if err != nil {
		t.Fatal(err)
	}
	got, err := r.svc.Readiness(ctx, adsv1.ReadinessRequest{Caller: r.hub, User: "user:5", ID: c.ID})
	if err != nil || got.State != adsv1.ReadinessNeeds || len(got.Bots) != 3 || got.Bots[0].AddURL == "" {
		t.Fatalf("owner's view: %+v %v", got, err)
	}
	if _, err := r.svc.Readiness(ctx, adsv1.ReadinessRequest{Caller: r.hub, User: "user:6", ID: c.ID}); err == nil {
		t.Fatal("another advertiser read someone else's readiness")
	}
	if _, err := r.svc.Readiness(ctx, adsv1.ReadinessRequest{Caller: r.product, ID: c.ID}); err == nil {
		t.Fatal("a non-operator service read a campaign without naming its owner")
	}
	if got, err = r.svc.Readiness(ctx, adsv1.ReadinessRequest{Caller: r.hub, ID: c.ID}); err != nil || got.State != adsv1.ReadinessNeeds {
		t.Fatalf("operator's view: %+v %v", got, err)
	}
	// With the member service down the state is the last known, flagged, and
	// the list is empty rather than invented.
	r.standing.setDown(true)
	got, err = r.svc.Readiness(ctx, adsv1.ReadinessRequest{Caller: r.hub, User: "user:5", ID: c.ID, Recheck: true})
	if err != nil || got.State != adsv1.ReadinessNeeds || !got.Unavailable || len(got.Bots) != 0 {
		t.Fatalf("during an outage: %+v %v", got, err)
	}
}

func TestOnlyAnOperatorSeesThePool(t *testing.T) {
	r := setup(t)
	ctx := context.Background()
	if _, err := r.svc.MemberPool(ctx, adsv1.AdminRequest{Caller: r.product}); err == nil {
		t.Fatal("a non-operator read the pool")
	}
	p, err := r.svc.MemberPool(ctx, adsv1.AdminRequest{Caller: r.hub})
	if err != nil || len(p.Bots) != 1 || p.Bots[0].Username != "m1_bot" || p.Unavailable {
		t.Fatalf("pool: %+v %v", p, err)
	}
	r.standing.setDown(true)
	if p, err = r.svc.MemberPool(ctx, adsv1.AdminRequest{Caller: r.hub}); err != nil || !p.Unavailable || len(p.Bots) != 0 {
		t.Fatalf("pool during an outage: %+v %v", p, err)
	}
}
