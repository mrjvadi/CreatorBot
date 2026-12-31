package service_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	adsv1 "github.com/mrjvadi/platform-contracts/ads/v1"
	linkv1 "github.com/mrjvadi/platform-contracts/link/v1"
	memberv1 "github.com/mrjvadi/platform-contracts/member/v1"
	publisherv1 "github.com/mrjvadi/platform-contracts/publisher/v1"

	"github.com/mrjvadi/ads/internal/store"
)

// fakePub stands in for the bots in publishers' chats and for the member-bot
// that makes the invite links.
type fakePub struct {
	mu        sync.Mutex
	posts     []publisherv1.PostRequest
	unposts   []publisherv1.UnpostRequest
	asks      []publisherv1.AskRequest
	links     map[string]string
	revoked   []string
	delivered bool
	down      bool
	nextMsg   int
}

func newFakePub() *fakePub {
	return &fakePub{links: map[string]string{}, delivered: true, nextMsg: 100}
}

func (f *fakePub) Post(_ context.Context, _, _ string, req publisherv1.PostRequest) (publisherv1.PostReply, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.down {
		return publisherv1.PostReply{}, errors.New("bot down")
	}
	f.posts = append(f.posts, req)
	f.nextMsg++
	return publisherv1.PostReply{MessageID: f.nextMsg}, nil
}

func (f *fakePub) Unpost(_ context.Context, _, _ string, req publisherv1.UnpostRequest) (publisherv1.UnpostReply, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.unposts = append(f.unposts, req)
	return publisherv1.UnpostReply{Removed: true}, nil
}

func (f *fakePub) Ask(_ context.Context, _, _ string, req publisherv1.AskRequest) (publisherv1.AskReply, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asks = append(f.asks, req)
	if !f.delivered {
		return publisherv1.AskReply{Reason: publisherv1.ReasonNotStarted}, nil
	}
	return publisherv1.AskReply{Delivered: true}, nil
}

func (f *fakePub) LinkCreate(_ context.Context, chat int64, name string, _ time.Time, joinRequest bool) (memberv1.LinkReply, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.down {
		return memberv1.LinkReply{}, errors.New("member-bot down")
	}
	f.nextMsg++
	url := fmt.Sprintf("https://t.me/+%d_%s_%d", -chat, strings.ReplaceAll(name, ":", "_"), f.nextMsg)
	f.links[name] = url
	return memberv1.LinkReply{URL: url, Bot: "pool_bot", CreatesJoinRequest: &joinRequest}, nil
}

func (f *fakePub) LinkRevoke(_ context.Context, _ int64, url string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.revoked = append(f.revoked, url)
	return nil
}

func (f *fakePub) counts() (posts, unposts, asks int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.posts), len(f.unposts), len(f.asks)
}

type pubRig struct {
	*rig
	pub *fakePub
}

const (
	adChat   = int64(-300) // the advertiser's channel
	pubOwner = int64(77)
)

func pubSetup(t *testing.T) *pubRig {
	t.Helper()
	r := setup(t)
	if _, err := r.store.Pool().Exec(context.Background(), `
		truncate publisher_chats, publisher_samples, group_reports, publisher_posts, publisher_links, source_scores, bans, audit_events;
		truncate group_tiers;
		insert into group_tiers (key, title, min_score, rate_minor) values ('bronze', 'Bronze', 50, 200000000), ('silver', 'Silver', 65, 400000000), ('gold', 'Gold', 80, 700000000);
		update settings set publisher_daily_cap = 0, group_min_score = 0`); err != nil {
		t.Fatal(err)
	}
	pr := &pubRig{rig: r, pub: newFakePub()}
	r.svc.SetPublisher(pr.pub)
	return pr
}

func (r *pubRig) seen(t *testing.T, id int64, kind, botKind string, members int, owner int64) error {
	t.Helper()
	return r.svc.ChatSeen(context.Background(), publisherv1.ChatSeen{BotKind: botKind, Bot: "b1", ChatID: id, Kind: kind, Title: "chat",
		Members: members, Change: publisherv1.SeenAdded, AddedBy: owner, CanPost: true, CanDelete: true, At: r.now})
}

// activeChannel registers a channel, approves it at a rate and lets its
// owner post without asking.
func (r *pubRig) activeChannel(t *testing.T, id, rate int64) {
	t.Helper()
	ctx := context.Background()
	if err := r.seen(t, id, "channel", publisherv1.BotMember, 2000, pubOwner); err != nil {
		t.Fatal(err)
	}
	if _, err := r.svc.PublisherDecide(ctx, adsv1.PublisherDecide{Caller: r.hub, ChatID: id, Approve: true, By: "user:1", Rate: &adsv1.Money{Asset: "TON", Minor: rate}}); err != nil {
		t.Fatal(err)
	}
	auto := publisherv1.ApprovalAuto
	if _, err := r.svc.MyChatUpdate(ctx, adsv1.MyChatUpdate{Caller: r.hub, User: fmt.Sprintf("user:%d", pubOwner), ChatID: id, Approval: &auto}); err != nil {
		t.Fatal(err)
	}
}

// pubCampaign is an approved, funded join campaign that goes to publishers.
func (r *pubRig) pubCampaign(t *testing.T, chat, price100 int64, key string) adsv1.Campaign {
	t.Helper()
	ctx := context.Background()
	c, err := r.svc.CreateCampaign(ctx, adsv1.CreateCampaign{Caller: r.hub, User: "user:9", ChatID: chat, Title: "Ad " + key, JoinURL: "https://t.me/+ad" + key,
		PricePer100: adsv1.Money{Asset: "TON", Minor: price100}, Key: key, Publishers: true, PostHours: 24})
	if err != nil {
		t.Fatal(err)
	}
	if !c.Publishers || c.PostHours != 24 {
		t.Fatalf("publishers flag lost: %+v", c)
	}
	if _, err := r.svc.FundCampaign(ctx, adsv1.FundCampaign{Caller: r.hub, User: "user:9", ID: c.ID, Amount: adsv1.Money{Asset: "TON", Minor: 1_000_000}, Key: "f" + key}); err != nil {
		t.Fatal(err)
	}
	if c, err = r.svc.DecideCampaign(ctx, adsv1.DecideCampaign{Caller: r.hub, ID: c.ID, Approve: true, By: "user:1"}); err != nil {
		t.Fatal(err)
	}
	return c
}

func (r *pubRig) tick() { r.svc.PublishTick(context.Background()) }

func (r *pubRig) chat(t *testing.T, id int64) store.PubChat {
	t.Helper()
	c, err := r.store.PublisherChat(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func (r *pubRig) joinVia(t *testing.T, camp adsv1.Campaign, chat, user int64, after time.Duration, thin bool) {
	t.Helper()
	p, err := r.store.Post(context.Background(), camp.ID, chat)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.svc.Join(context.Background(), publisherv1.Join{Bot: "m1", AdvertiserChat: camp.ChatID, Campaign: camp.ID, Chat: chat, User: user,
		Link: publisherv1.LinkName(camp.ID, chat), At: p.PostedAt.Add(after), HasUsername: !thin, IsPremium: false}); err != nil {
		t.Fatal(err)
	}
}

func (r *pubRig) auditKinds(t *testing.T, by string, id int64) map[string]int {
	t.Helper()
	page, err := r.svc.Audit(context.Background(), adsv1.AuditRequest{Caller: r.hub, By: by, ID: id, Limit: 200})
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]int{}
	for _, e := range page.Items {
		out[e.Kind]++
	}
	return out
}

// A channel is accepted only from a pool member-bot, a group only from the
// group watcher; both need their minimum size; the person who added the bot
// is the owner.
func TestChatSeenSecurityAndMinimums(t *testing.T) {
	r := pubSetup(t)
	if err := r.seen(t, 5001, "channel", publisherv1.BotGroup, 5000, pubOwner); err == nil {
		t.Fatal("a group watcher reported a channel")
	}
	if err := r.seen(t, 5002, "group", publisherv1.BotMember, 5000, pubOwner); err == nil {
		t.Fatal("a member-bot reported a group")
	}
	if err := r.seen(t, 5003, "channel", publisherv1.BotMember, 999, pubOwner); err == nil {
		t.Fatal("a channel under 1000 members was accepted")
	}
	if err := r.seen(t, 5004, "group", publisherv1.BotGroup, 199, pubOwner); err == nil {
		t.Fatal("a group under 200 members was accepted")
	}
	if err := r.seen(t, 5005, "channel", publisherv1.BotMember, 1000, 0); err == nil {
		t.Fatal("a chat without who added the bot was accepted")
	}
	if _, err := r.store.PublisherChat(context.Background(), 5001); err == nil {
		t.Fatal("a refused report created a chat")
	}
	if err := r.seen(t, 5006, "channel", publisherv1.BotMember, 1000, pubOwner); err != nil {
		t.Fatal(err)
	}
	if err := r.seen(t, 5007, "group", publisherv1.BotGroup, 200, 88); err != nil {
		t.Fatal(err)
	}
	ch, gr := r.chat(t, 5006), r.chat(t, 5007)
	if ch.State != store.ChatReview || ch.Owner != pubOwner || ch.Q != 1 || ch.DailyCap != 3 {
		t.Fatalf("channel: %+v", ch)
	}
	if gr.State != store.ChatMeasuring || gr.Owner != 88 || gr.Q != 0.8 {
		t.Fatalf("group: %+v", gr)
	}
	// Whoever adds the bot later does not take the chat over.
	if err := r.seen(t, 5006, "channel", publisherv1.BotMember, 1200, 999); err != nil {
		t.Fatal(err)
	}
	if c := r.chat(t, 5006); c.Owner != pubOwner || c.Members != 1200 {
		t.Fatalf("owner changed or members not refreshed: %+v", c)
	}
}

// A channel that is a campaign's target belongs to an advertiser: it never
// becomes a publisher, and one that becomes a target stops being one.
func TestAdvertiserChannelIsNeverAPublisher(t *testing.T) {
	r := pubSetup(t)
	// -100 is the platform's main sponsor campaign (setup).
	if err := r.seen(t, -100, "channel", publisherv1.BotMember, 5000, pubOwner); err != nil {
		t.Fatal(err)
	}
	if _, err := r.store.PublisherChat(context.Background(), -100); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("an advertiser channel became a publisher: %v", err)
	}
	if got := r.auditKinds(t, adsv1.AuditByChat, -100)["ignored_advertiser_channel"]; got != 1 {
		t.Fatalf("want one ignored_advertiser_channel line, got %d", got)
	}

	// A registered publisher whose channel then becomes a campaign target is disabled.
	if err := r.seen(t, 6001, "channel", publisherv1.BotMember, 5000, pubOwner); err != nil {
		t.Fatal(err)
	}
	r.pubCampaign(t, 6001, 100000, "own")
	if c := r.chat(t, 6001); c.State != store.ChatDisabled {
		t.Fatalf("a campaign target stayed a publisher: %+v", c)
	}
	if got := r.auditKinds(t, adsv1.AuditByChat, 6001)["ignored_advertiser_channel"]; got != 1 {
		t.Fatalf("want the disabling in the audit, got %d", got)
	}
	// And reporting it again does not bring it back.
	if err := r.seen(t, 6001, "channel", publisherv1.BotMember, 5000, pubOwner); err != nil {
		t.Fatal(err)
	}
	if c := r.chat(t, 6001); c.State != store.ChatDisabled {
		t.Fatalf("state after a second report: %s", c.State)
	}
}

// The whole story: seen → review → approve with a rate → campaign for
// publishers → link → post → joins through the link → they stay → the owner is
// paid its rate × the stay share × q, once.
func TestChannelEndToEnd(t *testing.T) {
	r := pubSetup(t)
	ctx := context.Background()
	if err := r.seen(t, 5001, "channel", publisherv1.BotMember, 2000, pubOwner); err != nil {
		t.Fatal(err)
	}
	// In review: nothing is posted, whatever campaigns exist.
	camp := r.pubCampaign(t, adChat, 200000, "a") // 2000 per member
	r.tick()
	if p, _, _ := r.pub.counts(); p != 0 {
		t.Fatal("a chat in review got a post")
	}
	// The queue shows it; the operator approves at 1_000_000 per 1000 joins (1000 per member).
	list, err := r.svc.PublisherChats(ctx, adsv1.PublisherListRequest{Caller: r.hub, State: publisherv1.StateReview})
	if err != nil || len(list.Items) != 1 || list.Total != 1 {
		t.Fatalf("review queue: %+v %v", list, err)
	}
	if _, err := r.svc.PublisherDecide(ctx, adsv1.PublisherDecide{Caller: r.product, ChatID: 5001, Approve: true, By: "x", Rate: &adsv1.Money{Asset: "TON", Minor: 1}}); err == nil {
		t.Fatal("a non-operator approved a channel")
	}
	if _, err := r.svc.PublisherDecide(ctx, adsv1.PublisherDecide{Caller: r.hub, ChatID: 5001, Approve: true, By: "user:1", Rate: &adsv1.Money{Asset: "TON", Minor: 1_000_000}}); err != nil {
		t.Fatal(err)
	}
	auto := publisherv1.ApprovalAuto
	if _, err := r.svc.MyChatUpdate(ctx, adsv1.MyChatUpdate{Caller: r.hub, User: "user:77", ChatID: 5001, Approval: &auto}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.svc.PublisherDecide(ctx, adsv1.PublisherDecide{Caller: r.hub, ChatID: 5001, Approve: false, By: "user:1"}); err == nil {
		t.Fatal("a chat no longer in review was decided again")
	}

	// The scheduler: a link in the advertiser's channel, then the post.
	r.tick()
	if p, _, a := r.pub.counts(); p != 1 || a != 0 {
		t.Fatalf("posts %d asks %d", p, a)
	}
	req := r.pub.posts[0]
	if req.Link != r.pub.links[publisherv1.LinkName(camp.ID, 5001)] || req.Key != fmt.Sprintf("pub:%d:5001", camp.ID) || req.ChatID != 5001 {
		t.Fatalf("post request: %+v", req)
	}
	// A restarted or repeated tick posts nothing more (one ad of a campaign per chat).
	r.tick()
	r.tick()
	if p, _, _ := r.pub.counts(); p != 1 {
		t.Fatalf("repeated ticks posted %d times", p)
	}
	post, _ := r.store.Post(ctx, camp.ID, 5001)
	if post.State != store.PostPosted || post.PostedAt.IsZero() || !post.ExpiresAt.Equal(r.now.Add(24*time.Hour)) {
		t.Fatalf("post: %+v", post)
	}

	// Three people join through the link, after different delays.
	for i, d := range []time.Duration{40 * time.Second, 5 * time.Minute, 25 * time.Minute} {
		r.joinVia(t, camp, 5001, int64(100+i), d, false)
		r.member.out[[2]int64{adChat, int64(100 + i)}] = true
	}
	// Stay under a minute: nothing owed. After 8 days: the full price share.
	rep, err := r.svc.Settle(ctx)
	if err != nil || rep.Settlements != 0 {
		t.Fatalf("too early: %+v %v", rep, err)
	}
	r.now = start.Add(8 * 24 * time.Hour)
	rep, err = r.svc.Settle(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// 3 members × 2000 gross; the owner gets 1000 each (rate 1000 × share 100% × q 1).
	if got := r.wallet.paidTo("user:77"); got != 3000 || rep.Settlements != 1 {
		t.Fatalf("owner paid %d (want 3000), report %+v", got, rep)
	}
	if got := r.wallet.paidTo("system:revenue"); got != 3000 {
		t.Fatalf("platform kept %d, want 3000", got)
	}
	// Never twice.
	if rep, _ = r.svc.Settle(ctx); rep.Settlements != 0 || r.wallet.paidTo("user:77") != 3000 {
		t.Fatalf("paid again: %+v", rep)
	}
	r.now = r.now.Add(48 * time.Hour)
	if _, err := r.svc.Settle(ctx); err != nil || r.wallet.paidTo("user:77") != 3000 {
		t.Fatalf("a stay that is fully paid paid more: %v", err)
	}

	// The audit trail has every step, with the wallet key on the payout.
	kinds := r.auditKinds(t, adsv1.AuditByChat, 5001)
	for _, k := range []string{adsv1.AuditReview, adsv1.AuditRate, adsv1.AuditLink, adsv1.AuditPost, adsv1.AuditJoin, adsv1.AuditTier, adsv1.AuditPayout} {
		if kinds[k] == 0 {
			t.Errorf("no %q line in the audit: %v", k, kinds)
		}
	}
	page, _ := r.svc.Audit(ctx, adsv1.AuditRequest{Caller: r.hub, By: adsv1.AuditByChat, ID: 5001, Kinds: []string{adsv1.AuditPayout}})
	if len(page.Items) != 1 || page.Items[0].WalletKey != "settle:chan:5001:"+r.now.Add(-48*time.Hour).Format("2006-01-02") || page.Items[0].Amount.Minor != 3000 {
		t.Fatalf("payout line: %+v", page.Items)
	}
	// The same lines are found by campaign and by user, newest first, paged.
	byUser, _ := r.svc.Audit(ctx, adsv1.AuditRequest{Caller: r.hub, By: adsv1.AuditByUser, ID: 100, Limit: 1})
	if len(byUser.Items) != 1 || byUser.Next == "" {
		t.Fatalf("audit by user page: %+v", byUser)
	}
	all, _ := r.svc.Audit(ctx, adsv1.AuditRequest{Caller: r.hub, By: adsv1.AuditByCampaign, ID: camp.ID, Limit: 200})
	for i := 1; i < len(all.Items); i++ {
		if all.Items[i].ID >= all.Items[i-1].ID {
			t.Fatal("audit is not newest first")
		}
	}
	// The owner sees earnings but no score.
	my, err := r.svc.MyChats(ctx, adsv1.MyChatsRequest{Caller: r.hub, User: "user:77"})
	if err != nil || len(my.Items) != 1 || my.Items[0].State != "active" || my.Items[0].Earned.Minor != 3000 {
		t.Fatalf("my chats: %+v %v", my, err)
	}
}

// Pay = base × q: the same stays pay in proportion to the chat's quality.
func TestPayIsMultipliedByQ(t *testing.T) {
	r := pubSetup(t)
	ctx := context.Background()
	r.activeChannel(t, 5001, 1_000_000)
	camp := r.pubCampaign(t, adChat, 200000, "a")
	r.tick()
	r.joinVia(t, camp, 5001, 100, 40*time.Second, false)
	r.member.out[[2]int64{adChat, 100}] = true
	q := 0.5
	if _, err := r.store.PatchChat(ctx, 5001, store.ChatPatch{Q: &q}); err != nil {
		t.Fatal(err)
	}
	r.now = start.Add(8 * 24 * time.Hour)
	if _, err := r.svc.Settle(ctx); err != nil {
		t.Fatal(err)
	}
	if got := r.wallet.paidTo("user:77"); got != 500 {
		t.Fatalf("owner paid %d, want 1000 × q 0.5 = 500", got)
	}
}

// Manual approval: the owner is asked first; yes posts, no and silence skip,
// and a skipped campaign is never offered to that chat again.
func TestManualApprovalFlow(t *testing.T) {
	r := pubSetup(t)
	ctx := context.Background()
	if err := r.seen(t, 5001, "channel", publisherv1.BotMember, 2000, pubOwner); err != nil {
		t.Fatal(err)
	}
	if _, err := r.svc.PublisherDecide(ctx, adsv1.PublisherDecide{Caller: r.hub, ChatID: 5001, Approve: true, By: "user:1", Rate: &adsv1.Money{Asset: "TON", Minor: 1000}}); err != nil {
		t.Fatal(err)
	}
	c1 := r.pubCampaign(t, adChat, 200000, "a")
	r.tick()
	p, _, a := r.pub.counts()
	if p != 0 || a != 1 {
		t.Fatalf("manual chat: posts %d asks %d", p, a)
	}
	ask := r.pub.asks[0]
	if ask.Owner != pubOwner || ask.Campaign != c1.ID {
		t.Fatalf("ask: %+v", ask)
	}
	// A stranger's answer is refused.
	bad := publisherv1.AskAnswer{BotKind: publisherv1.BotMember, Bot: "b1", AskID: ask.AskID, Campaign: c1.ID, ChatID: 5001, Owner: 1, Answer: publisherv1.AnswerYes, At: r.now}
	if err := r.svc.AskAnswer(ctx, bad); err == nil {
		t.Fatal("someone else answered for the owner")
	}
	bad.Owner, bad.Bot = pubOwner, "other"
	if err := r.svc.AskAnswer(ctx, bad); err == nil {
		t.Fatal("another bot answered")
	}
	// While one ask is open no second one is sent.
	r.tick()
	if _, _, a := r.pub.counts(); a != 1 {
		t.Fatalf("a second ask was sent: %d", a)
	}
	good := bad
	good.Bot = "b1"
	if err := r.svc.AskAnswer(ctx, good); err != nil {
		t.Fatal(err)
	}
	if p, _, _ := r.pub.counts(); p != 1 {
		t.Fatal("a yes did not post")
	}

	// A second campaign: the owner says no.
	adv2 := int64(-301)
	c2 := r.pubCampaign(t, adv2, 200000, "b")
	r.tick()
	ask2 := r.pub.asks[len(r.pub.asks)-1]
	if ask2.Campaign != c2.ID {
		t.Fatalf("second ask: %+v", ask2)
	}
	no := publisherv1.AskAnswer{BotKind: publisherv1.BotMember, Bot: "b1", AskID: ask2.AskID, Campaign: c2.ID, ChatID: 5001, Owner: pubOwner, Answer: publisherv1.AnswerNo, At: r.now}
	if err := r.svc.AskAnswer(ctx, no); err != nil {
		t.Fatal(err)
	}
	if st, _ := r.store.Post(ctx, c2.ID, 5001); st.State != store.PostSkipped {
		t.Fatalf("declined post: %+v", st)
	}
	r.tick()
	if p, _, a := r.pub.counts(); p != 1 || a != 2 {
		t.Fatalf("a declined campaign came back: posts %d asks %d", p, a)
	}

	// A third: no answer for two hours → skipped by the scheduler.
	c3 := r.pubCampaign(t, int64(-302), 200000, "c")
	r.tick()
	if _, _, a := r.pub.counts(); a != 3 {
		t.Fatalf("third ask: %d", a)
	}
	r.now = r.now.Add(publisherv1.AskTimeout + time.Minute)
	r.tick()
	if st, _ := r.store.Post(ctx, c3.ID, 5001); st.State != store.PostSkipped || st.Reason != "ask_expired" {
		t.Fatalf("lapsed ask: %+v", st)
	}

	// An owner who never pressed /start in the bot: skipped at once.
	r.pub.delivered = false
	c4 := r.pubCampaign(t, int64(-303), 200000, "d")
	r.now = r.now.Add(time.Hour)
	r.tick()
	if st, _ := r.store.Post(ctx, c4.ID, 5001); st.State != store.PostSkipped || !strings.Contains(st.Reason, publisherv1.ReasonNotStarted) {
		t.Fatalf("undeliverable ask: %+v", st)
	}
}

// Posts come down at expiry or when the campaign ends, and the link is revoked.
func TestPostsComeDown(t *testing.T) {
	r := pubSetup(t)
	ctx := context.Background()
	r.activeChannel(t, 5001, 1000)
	camp := r.pubCampaign(t, adChat, 200000, "a")
	r.tick()
	if p, _, _ := r.pub.counts(); p != 1 {
		t.Fatal("not posted")
	}
	r.now = r.now.Add(23 * time.Hour)
	r.tick()
	if _, u, _ := r.pub.counts(); u != 0 {
		t.Fatal("taken down early")
	}
	r.now = r.now.Add(2 * time.Hour)
	r.tick()
	_, u, _ := r.pub.counts()
	st, _ := r.store.Post(ctx, camp.ID, 5001)
	if u != 1 || st.State != store.PostRemoved || st.Reason != "expired" || len(r.pub.revoked) != 1 || !st.LinkRevoked {
		t.Fatalf("expiry: unposts %d, post %+v, revoked %v", u, st, r.pub.revoked)
	}
	// Taking down twice is not asked twice.
	r.tick()
	if _, u, _ := r.pub.counts(); u != 1 {
		t.Fatalf("unposted again: %d", u)
	}

	// A campaign that is deleted takes its post with it.
	c2 := r.pubCampaign(t, int64(-301), 200000, "b")
	r.tick()
	if _, err := r.svc.DeleteCampaign(ctx, adsv1.CampaignAction{Caller: r.hub, ID: c2.ID, User: "user:9"}); err != nil {
		t.Fatal(err)
	}
	r.tick()
	if st, _ := r.store.Post(ctx, c2.ID, 5001); st.State != store.PostRemoved || st.Reason != "campaign_ended" {
		t.Fatalf("deleted campaign's post: %+v", st)
	}
}

// The bot or the member-bot being down leaves the post pending; the next tick finishes it.
func TestSchedulerSurvivesFailures(t *testing.T) {
	r := pubSetup(t)
	ctx := context.Background()
	r.activeChannel(t, 5001, 1000)
	camp := r.pubCampaign(t, adChat, 200000, "a")
	r.pub.down = true
	r.tick()
	if st, _ := r.store.Post(ctx, camp.ID, 5001); st.State != store.PostPending {
		t.Fatalf("with the bots down: %+v", st)
	}
	r.pub.down = false
	r.tick()
	if st, _ := r.store.Post(ctx, camp.ID, 5001); st.State != store.PostPosted {
		t.Fatalf("after recovery: %+v", st)
	}
	if p, _, _ := r.pub.counts(); p != 1 {
		t.Fatalf("posts: %d", p)
	}
}

// Windows and the daily cap hold the scheduler back.
func TestWindowsAndDailyCap(t *testing.T) {
	r := pubSetup(t)
	ctx := context.Background()
	r.activeChannel(t, 5001, 1000)
	one := 1
	if _, err := r.svc.PublisherUpdate(ctx, adsv1.PublisherUpdate{Caller: r.hub, ChatID: 5001, By: "user:1", DailyCap: &one}); err != nil {
		t.Fatal(err)
	}
	r.pubCampaign(t, adChat, 200000, "a")
	r.pubCampaign(t, int64(-301), 200000, "b")
	r.tick()
	r.tick()
	if p, _, _ := r.pub.counts(); p != 1 {
		t.Fatalf("cap 1: %d posts", p)
	}
	r.now = r.now.Add(36 * time.Hour) // the next Tehran day
	r.tick()
	if p, _, _ := r.pub.counts(); p != 2 {
		t.Fatalf("next day: %d posts", p)
	}

	// An owner may lower the cap, never raise it above the operator's.
	user := "user:77"
	seven := 7
	if _, err := r.svc.MyChatUpdate(ctx, adsv1.MyChatUpdate{Caller: r.hub, User: user, ChatID: 5001, DailyCap: &seven}); err == nil {
		t.Fatal("an owner raised the cap above the operator's")
	}
	if _, err := r.svc.MyChatUpdate(ctx, adsv1.MyChatUpdate{Caller: r.hub, User: "user:5", ChatID: 5001, DailyCap: &one}); err == nil {
		t.Fatal("someone else changed the chat")
	}

	// A window that is closed now: nothing is posted until it opens.
	r2 := pubSetup(t)
	r2.activeChannel(t, 5001, 1000)
	r2.pubCampaign(t, adChat, 200000, "a")
	tz, err := time.LoadLocation("Asia/Tehran")
	if err != nil {
		t.Fatal(err)
	}
	local := r2.now.In(tz)
	closed := []linkv1.Window{{Days: 0x7f, From: (local.Hour()*60 + local.Minute() + 120) % 1440, To: (local.Hour()*60 + local.Minute() + 180) % 1440}}
	if _, err := r2.svc.MyChatUpdate(ctx, adsv1.MyChatUpdate{Caller: r2.hub, User: user, ChatID: 5001, Windows: &closed}); err != nil {
		t.Fatal(err)
	}
	r2.tick()
	if p, _, _ := r2.pub.counts(); p != 0 {
		t.Fatal("posted outside the window")
	}
	r2.now = r2.now.Add(150 * time.Minute)
	r2.tick()
	if p, _, _ := r2.pub.counts(); p != 1 {
		t.Fatal("did not post inside the window")
	}
}

// A bot-like pattern — instant clicks from thin accounts — lowers q day by
// day, never at once, until the chat is suspicious: payout held, no posts.
func TestClickerPatternLowersQUntilHeld(t *testing.T) {
	r := pubSetup(t)
	ctx := context.Background()
	r.activeChannel(t, 5001, 1_000_000)
	camp := r.pubCampaign(t, adChat, 200000, "a")
	r.tick()
	for u := int64(200); u < 206; u++ {
		r.joinVia(t, camp, 5001, u, 2*time.Second, true)
		r.member.out[[2]int64{adChat, u}] = true
	}
	var qs []float64
	for day := 0; day < 4; day++ {
		r.now = r.now.Add(24 * time.Hour)
		if err := r.svc.ScoreSources(ctx); err != nil {
			t.Fatal(err)
		}
		qs = append(qs, r.chat(t, 5001).Q)
		if err := r.svc.ScoreSources(ctx); err != nil { // the same day again scores nothing more
			t.Fatal(err)
		}
		if got := r.chat(t, 5001).Q; got != qs[day] {
			t.Fatalf("a second pass in a day moved q: %v → %v", qs[day], got)
		}
	}
	for i := 1; i < len(qs); i++ {
		if qs[i] >= qs[i-1] {
			t.Fatalf("q must keep falling: %v", qs)
		}
	}
	if qs[0] < 0.6 || qs[0] >= 1 {
		t.Fatalf("q must fall gradually, not at once: %v", qs)
	}
	c := r.chat(t, 5001)
	if c.State != store.ChatSuspicious {
		t.Fatalf("state %s, want suspicious", c.State)
	}
	sv, err := r.svc.VerifySource(ctx, adsv1.VerifySourceRequest{Caller: r.hub, Source: "chan:5001"})
	if err != nil {
		t.Fatal(err)
	}
	keys := map[string]bool{}
	for _, x := range sv.Reasons {
		keys[x.Key] = true
	}
	if !keys[adsv1.ReasonInstantClicks] || !keys[adsv1.ReasonThinAccounts] || len(sv.History) != 4 || len(sv.Recent) == 0 || sv.Recent[0].DelaySeconds != 2 {
		t.Fatalf("verification: %+v", sv)
	}
	// Held, not paid; and no new posts while suspicious.
	r.pubCampaign(t, int64(-301), 200000, "b")
	r.tick()
	if p, _, _ := r.pub.counts(); p != 1 {
		t.Fatalf("a suspicious chat got a new post: %d", p)
	}
	r.now = r.now.Add(8 * 24 * time.Hour)
	rep, err := r.svc.Settle(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Held != 1 || r.wallet.paidTo("user:77") != 0 {
		t.Fatalf("suspicious chat: %+v paid %d", rep, r.wallet.paidTo("user:77"))
	}
	if r.auditKinds(t, adsv1.AuditByChat, 5001)[adsv1.AuditHold] == 0 {
		t.Fatal("hold not in the audit")
	}
}

// Honest, varied readers keep a channel trusted and q at 1.
func TestHonestReadersKeepQ(t *testing.T) {
	r := pubSetup(t)
	ctx := context.Background()
	r.activeChannel(t, 5001, 1000)
	camp := r.pubCampaign(t, adChat, 200000, "a")
	r.tick()
	for i, d := range []int{35, 410, 90, 1500, 12 * 60, 3 * 3600, 250, 66} {
		r.joinVia(t, camp, 5001, int64(300+i), time.Duration(d)*time.Second, false)
		r.member.out[[2]int64{adChat, int64(300 + i)}] = true
	}
	r.now = r.now.Add(24 * time.Hour)
	if err := r.svc.ScoreSources(ctx); err != nil {
		t.Fatal(err)
	}
	if c := r.chat(t, 5001); c.Q != 1 || c.State != store.ChatActive || c.Score < 70 {
		t.Fatalf("honest chat: %+v", c)
	}
}

// A suspicious user's join pays nobody (the row stays, with its reason).
func TestSuspiciousUserJoinPaysNobody(t *testing.T) {
	r := pubSetup(t)
	ctx := context.Background()
	r.activeChannel(t, 5001, 1_000_000)
	camp := r.pubCampaign(t, adChat, 200000, "a")
	r.tick()
	// Someone who has quick-left three chats already and reacts like a timer.
	for i := 0; i < 3; i++ {
		chat := int64(-900 - i)
		if err := r.store.Credit(ctx, "inst_other", chat, 400, "granted", r.now); err != nil {
			t.Fatal(err)
		}
		if err := r.store.Observe(ctx, "inst_other", chat, 400, false, r.now.Add(time.Minute)); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 4; i++ { // four earlier instant joins elsewhere
		at := r.now.Add(-time.Duration(i+1) * 26 * time.Hour)
		if _, err := recordPubJoin(r, ctx, store.PubJoin{Source: "chan:777", Chat: int64(-800 - i), User: 400, At: at.Add(2 * time.Second), PostedAt: at, Via: "chan", Thin: true}); err != nil {
			t.Fatal(err)
		}
	}
	r.joinVia(t, camp, 5001, 400, 2*time.Second, true)
	r.joinVia(t, camp, 5001, 401, 3*time.Minute, false)
	r.member.out[[2]int64{adChat, 400}] = true
	r.member.out[[2]int64{adChat, 401}] = true
	rows, _ := r.store.RecentJoins(ctx, "chan:5001", 400, 5)
	if len(rows) != 1 || rows[0].VoidReason != "user_suspicious" {
		t.Fatalf("suspicious user's row: %+v", rows)
	}
	r.now = start.Add(8 * 24 * time.Hour)
	if _, err := r.svc.Settle(ctx); err != nil {
		t.Fatal(err)
	}
	if got := r.wallet.paidTo("user:77"); got != 1000 {
		t.Fatalf("owner paid %d, want 1000 (only the honest join)", got)
	}
	uv, err := r.svc.VerifyUser(ctx, adsv1.VerifyUserRequest{Caller: r.hub, User: 400})
	if err != nil || uv.Voided != 1 || !(uv.Label == "suspicious" || uv.Label == "high_risk") {
		t.Fatalf("user verification: %+v %v", uv, err)
	}
}

// Banning a user voids what they have not been paid; banning a chat stops its
// posts and holds or voids its unpaid rows. Everything is in the audit.
func TestBans(t *testing.T) {
	r := pubSetup(t)
	ctx := context.Background()
	r.activeChannel(t, 5001, 1_000_000)
	camp := r.pubCampaign(t, adChat, 200000, "a")
	r.tick()
	for u := int64(500); u < 503; u++ {
		r.joinVia(t, camp, 5001, u, time.Duration(u)*time.Minute/10, false)
		r.member.out[[2]int64{adChat, u}] = true
	}
	ban, err := r.svc.Ban(ctx, adsv1.BanRequest{Caller: r.hub, Target: adsv1.BanUser, ID: 500, By: "user:1", Reason: "farm"})
	if err != nil || ban.Voided != 1 || !ban.Active {
		t.Fatalf("user ban: %+v %v", ban, err)
	}
	if again, _ := r.svc.Ban(ctx, adsv1.BanRequest{Caller: r.hub, Target: adsv1.BanUser, ID: 500, By: "user:1"}); again.Voided != 1 {
		t.Fatalf("a second ban changed the first: %+v", again)
	}
	// The banned user joining again pays nothing, too.
	camp2 := r.pubCampaign(t, int64(-301), 200000, "b")
	r.now = r.now.Add(time.Minute)
	r.tick()
	r.joinVia(t, camp2, 5001, 500, time.Minute, false)
	if rows, _ := r.store.RecentJoins(ctx, "chan:5001", 500, 5); len(rows) != 2 || rows[0].VoidReason != "user_banned" || rows[1].VoidReason != "user_banned" {
		t.Fatalf("banned user's rows: %+v", rows)
	}
	r.now = start.Add(8 * 24 * time.Hour)
	if _, err := r.svc.Settle(ctx); err != nil {
		t.Fatal(err)
	}
	if got := r.wallet.paidTo("user:77"); got != 2000 {
		t.Fatalf("owner paid %d, want 2000 for the two unbanned joins", got)
	}

	// Banning the chat: new joins and posts stop; unbanned later it is disabled.
	if _, err := r.svc.Ban(ctx, adsv1.BanRequest{Caller: r.hub, Target: adsv1.BanChat, ID: 5001, By: "user:1", Void: true}); err != nil {
		t.Fatal(err)
	}
	if c := r.chat(t, 5001); c.State != store.ChatBanned {
		t.Fatalf("state %s", c.State)
	}
	bans, err := r.svc.Bans(ctx, adsv1.BansRequest{Caller: r.hub, Active: true})
	if err != nil || len(bans.Items) != 2 {
		t.Fatalf("bans: %+v %v", bans, err)
	}
	if _, err := r.svc.Unban(ctx, adsv1.BanRequest{Caller: r.hub, Target: adsv1.BanChat, ID: 5001, By: "user:1"}); err != nil {
		t.Fatal(err)
	}
	if c := r.chat(t, 5001); c.State != store.ChatDisabled {
		t.Fatalf("unbanned chat is %s, want disabled until enabled", c.State)
	}
	k := r.auditKinds(t, adsv1.AuditByChat, 5001)
	if k[adsv1.AuditBan] != 1 || k[adsv1.AuditUnban] != 1 {
		t.Fatalf("ban lines: %v", k)
	}
	if r.auditKinds(t, adsv1.AuditByUser, 500)[adsv1.AuditBan] != 1 {
		t.Fatal("user ban not in the user's audit")
	}
	// A banned chat with Void: its unpaid rows are voided. None were unpaid here (all settled), so none change.
	if _, err := r.svc.Ban(ctx, adsv1.BanRequest{Caller: r.product, Target: adsv1.BanUser, ID: 9, By: "x"}); err == nil {
		t.Fatal("a non-operator banned someone")
	}
}

// A chat banned without Void keeps its unpaid rows (held for the operator);
// with Void they are voided.
func TestBannedChatHoldsOrVoidsUnpaid(t *testing.T) {
	for _, void := range []bool{false, true} {
		r := pubSetup(t)
		ctx := context.Background()
		r.activeChannel(t, 5001, 1_000_000)
		camp := r.pubCampaign(t, adChat, 200000, "a")
		r.tick()
		r.joinVia(t, camp, 5001, 600, time.Minute, false)
		r.member.out[[2]int64{adChat, 600}] = true
		b, err := r.svc.Ban(ctx, adsv1.BanRequest{Caller: r.hub, Target: adsv1.BanChat, ID: 5001, By: "user:1", Void: void})
		if err != nil {
			t.Fatal(err)
		}
		r.tick()
		if _, u, _ := r.pub.counts(); u != 1 {
			t.Fatalf("void=%v: the banned chat's ad stayed up (%d unposts)", void, u)
		}
		r.now = start.Add(8 * 24 * time.Hour)
		if _, err := r.svc.Settle(ctx); err != nil {
			t.Fatal(err)
		}
		if got := r.wallet.paidTo("user:77"); got != 0 {
			t.Fatalf("void=%v: a banned chat was paid %d", void, got)
		}
		rows, _ := r.store.RecentJoins(ctx, "chan:5001", 600, 1)
		if void && (b.Voided != 1 || rows[0].VoidReason != "chat_banned") || !void && (b.Voided != 0 || rows[0].VoidReason != "") {
			t.Fatalf("void=%v: ban %+v row %+v", void, b, rows)
		}
	}
}

// A group is measured silently for 7 days, then becomes active on its score;
// below the line it stays measuring; a flat-out bad one is suspicious.
func TestGroupMeasuredThenAutoActivated(t *testing.T) {
	r := pubSetup(t)
	ctx := context.Background()
	for id, owner := range map[int64]int64{7001: 81, 7002: 82, 7003: 83} {
		if err := r.svc.ChatSeen(ctx, publisherv1.ChatSeen{BotKind: publisherv1.BotGroup, Bot: "g1", ChatID: id, Kind: "group", Title: "g",
			Members: 500, Change: publisherv1.SeenAdded, AddedBy: owner, CanPost: true, At: r.now}); err != nil {
			t.Fatal(err)
		}
	}
	scores := map[int64]int{7001: 82, 7002: 40, 7003: 12}
	report := func(id int64) publisherv1.GroupActivity {
		return publisherv1.GroupActivity{Bot: "g1", ChatID: id, Day: r.now.Format("2006-01-02"), Members: 500, Score: scores[id]}
	}
	for day := 0; day <= 7; day++ {
		r.now = start.Add(time.Duration(day) * 24 * time.Hour)
		for id := range scores {
			if err := r.svc.GroupActivity(ctx, report(id)); err != nil {
				t.Fatal(err)
			}
		}
		if err := r.svc.ScoreSources(ctx); err != nil {
			t.Fatal(err)
		}
		if day < 7 {
			for id := range scores {
				if c := r.chat(t, id); c.State == store.ChatActive {
					t.Fatalf("day %d: group %d active before its measuring week is over", day, id)
				}
			}
		}
	}
	if c := r.chat(t, 7001); c.State != store.ChatActive || c.Q != 0.8 || c.Tier != "gold" {
		t.Fatalf("good group after a week: %+v", c)
	}
	if c := r.chat(t, 7002); c.State != store.ChatMeasuring {
		t.Fatalf("group under the line: %+v", c)
	}
	if c := r.chat(t, 7003); c.State != store.ChatSuspicious {
		t.Fatalf("bad group: %+v", c)
	}
	// A group's report only from its own bot.
	bad := report(7001)
	bad.Bot = "x"
	if err := r.svc.GroupActivity(ctx, bad); err == nil {
		t.Fatal("another bot reported a group's activity")
	}
	// A group pays its tier's rate: gold at 700_000_000 per 1000 joins = 700_000 per member,
	// capped by the campaign's price (2000 per member): the cap applies.
	r.now = start.Add(8 * 24 * time.Hour)
	camp := r.pubCampaign(t, adChat, 200000, "a")
	auto := publisherv1.ApprovalAuto
	if _, err := r.svc.MyChatUpdate(ctx, adsv1.MyChatUpdate{Caller: r.hub, User: "user:81", ChatID: 7001, Approval: &auto}); err != nil {
		t.Fatal(err)
	}
	r.tick()
	if p, _, _ := r.pub.counts(); p != 1 {
		t.Fatalf("the auto-activated group got %d posts", p)
	}
	r.joinVia(t, camp, 7001, 700, time.Minute, false)
	r.member.out[[2]int64{adChat, 700}] = true
	r.now = r.now.Add(8 * 24 * time.Hour)
	if _, err := r.svc.Settle(ctx); err != nil {
		t.Fatal(err)
	}
	// ratio = min(10000, 700000000×1000/200000) = 10000 → × q 0.8 = 8000 bps of 2000 = 1600.
	if got := r.wallet.paidTo("user:81"); got != 1600 {
		t.Fatalf("group owner paid %d, want 1600", got)
	}
}

// Tiers: the table is validated, and groups are moved to the tier their score reaches.
func TestGroupTiersAndSettings(t *testing.T) {
	r := pubSetup(t)
	ctx := context.Background()
	table, err := r.svc.GroupTiers(ctx, adsv1.AdminRequest{Caller: r.hub})
	if err != nil || len(table.Tiers) != 3 {
		t.Fatalf("default tiers: %+v %v", table, err)
	}
	bad := table
	bad.Tiers = []adsv1.GroupTier{{Key: "a", MinScore: 50, Rate: adsv1.Money{Asset: "TON", Minor: 10}}, {Key: "b", MinScore: 60, Rate: adsv1.Money{Asset: "TON", Minor: 5}}}
	if _, err := r.svc.SaveGroupTiers(ctx, adsv1.SaveGroupTiers{Caller: r.hub, Table: bad}); err == nil {
		t.Fatal("a table whose rate falls as the score rises was saved")
	}
	good := adsv1.GroupTierTable{Tiers: []adsv1.GroupTier{{Key: "low", Title: "Low", MinScore: 40, Rate: adsv1.Money{Asset: "TON", Minor: 10}}, {Key: "high", Title: "High", MinScore: 90, Rate: adsv1.Money{Asset: "TON", Minor: 20}}}}
	if _, err := r.svc.SaveGroupTiers(ctx, adsv1.SaveGroupTiers{Caller: r.hub, Table: good}); err != nil {
		t.Fatal(err)
	}
	if got, _ := r.svc.GroupTiers(ctx, adsv1.AdminRequest{Caller: r.hub}); len(got.Tiers) != 2 {
		t.Fatalf("tiers: %+v", got)
	}
	// Settings carry the publisher defaults; 0 means 3 and 50.
	st, err := r.svc.Settings(ctx, adsv1.AdminRequest{Caller: r.hub})
	if err != nil {
		t.Fatal(err)
	}
	st.PublisherDailyCap, st.GroupMinScore = 5, 60
	if _, err := r.svc.SaveSettings(ctx, adsv1.SaveSettings{Caller: r.hub, Settings: st}); err != nil {
		t.Fatal(err)
	}
	if err := r.seen(t, 5001, "channel", publisherv1.BotMember, 2000, pubOwner); err != nil {
		t.Fatal(err)
	}
	if c := r.chat(t, 5001); c.DailyCap != 5 {
		t.Fatalf("new chat's cap %d, want the operator's 5", c.DailyCap)
	}
}

// Events from the wrong bot are refused, and a join must match its campaign.
func TestEventsAreChecked(t *testing.T) {
	r := pubSetup(t)
	ctx := context.Background()
	r.activeChannel(t, 5001, 1000)
	camp := r.pubCampaign(t, adChat, 200000, "a")
	r.tick()
	if err := r.svc.ChatMembers(ctx, publisherv1.ChatMembers{BotKind: publisherv1.BotMember, Bot: "other", ChatID: 5001, Members: 1, At: r.now}); err == nil {
		t.Fatal("member count from a stranger bot accepted")
	}
	if err := r.svc.ChatMembers(ctx, publisherv1.ChatMembers{BotKind: publisherv1.BotMember, Bot: "b1", ChatID: 5001, Members: 2100, At: r.now}); err != nil {
		t.Fatal(err)
	}
	if err := r.svc.PostDone(ctx, publisherv1.PostDone{BotKind: publisherv1.BotMember, Bot: "other", Campaign: camp.ID, ChatID: 5001, MessageID: 5, At: r.now}); err == nil {
		t.Fatal("post report from a stranger bot accepted")
	}
	if err := r.svc.Join(ctx, publisherv1.Join{Bot: "m1", AdvertiserChat: -999, Campaign: camp.ID, Chat: 5001, User: 1, Link: publisherv1.LinkName(camp.ID, 5001), At: r.now}); err == nil {
		t.Fatal("a join for another channel was accepted")
	}
	if err := r.svc.Join(ctx, publisherv1.Join{Bot: "m1", AdvertiserChat: adChat, Campaign: camp.ID, Chat: 424242, User: 1, Link: publisherv1.LinkName(camp.ID, 424242), At: r.now}); err == nil {
		t.Fatal("a join through a chat that never posted was accepted")
	}
	// The bot leaving the chat disables it.
	if err := r.svc.ChatSeen(ctx, publisherv1.ChatSeen{BotKind: publisherv1.BotMember, Bot: "b1", ChatID: 5001, Kind: "channel", Change: publisherv1.SeenRemoved, At: r.now}); err != nil {
		t.Fatal(err)
	}
	if c := r.chat(t, 5001); c.State != store.ChatDisabled || c.CanPost {
		t.Fatalf("after the bot left: %+v", c)
	}
	// Member samples feed the count-spike signal.
	detail, err := r.svc.PublisherChat(ctx, adsv1.PublisherChatRequest{Caller: r.hub, ChatID: 5001})
	if err != nil || detail.Posts != 1 {
		t.Fatalf("detail: %+v %v", detail, err)
	}
}

// A join leaves: the stay ends and the audit has the leave.
func TestLeaveEndsTheStay(t *testing.T) {
	r := pubSetup(t)
	ctx := context.Background()
	r.activeChannel(t, 5001, 1_000_000)
	camp := r.pubCampaign(t, adChat, 200000, "a")
	r.tick()
	r.joinVia(t, camp, 5001, 800, time.Minute, false)
	p, _ := r.store.Post(ctx, camp.ID, 5001)
	if err := r.svc.Join(ctx, publisherv1.Join{Bot: "m1", AdvertiserChat: adChat, Campaign: camp.ID, Chat: 5001, User: 800,
		Link: publisherv1.LinkName(camp.ID, 5001), Left: true, At: p.PostedAt.Add(2 * time.Hour)}); err != nil {
		t.Fatal(err)
	}
	r.member.out[[2]int64{adChat, 800}] = false
	r.now = start.Add(8 * 24 * time.Hour)
	if _, err := r.svc.Settle(ctx); err != nil {
		t.Fatal(err)
	}
	// Two hours: the hour tier, 25% of 2000 = 500 gross; the owner's part 25% × rate-share (50%) = 250.
	if got := r.wallet.paidTo("user:77"); got != 250 {
		t.Fatalf("owner paid %d, want 250", got)
	}
	if r.auditKinds(t, adsv1.AuditByUser, 800)[adsv1.AuditLeave] != 1 {
		t.Fatal("leave not audited")
	}
}

func recordPubJoin(r *pubRig, ctx context.Context, j store.PubJoin) (bool, error) {
	created, _, err := r.store.RecordPubJoin(ctx, j)
	return created, err
}
