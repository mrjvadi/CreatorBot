package service_test

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"io"
	"log/slog"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	adsv1 "github.com/mrjvadi/platform-contracts/ads/v1"
	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
	moneyv1 "github.com/mrjvadi/platform-contracts/money/v1"
	sponsorv1 "github.com/mrjvadi/platform-contracts/sponsor/v1"
	walletv1 "github.com/mrjvadi/platform-contracts/wallet/v1"

	"github.com/mrjvadi/ads/internal/auth"
	"github.com/mrjvadi/ads/internal/service"
	"github.com/mrjvadi/ads/internal/store"
)

// The whole story on a real database: a paid bot grants seats, its users
// join a sponsor's chat, days pass, the renter is paid for the stays —
// minus the fee — once per day and never twice for the same stay.

const platformFloat = 1_000_000

var start = time.Date(2026, 9, 22, 8, 0, 0, 0, time.UTC)

func quiet() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

type fakeCreator struct{ bots map[string]creatorv1.Instance }

func (f *fakeCreator) Instance(_ context.Context, id string) (creatorv1.Instance, error) {
	b, ok := f.bots[id]
	if !ok {
		return creatorv1.Instance{}, errors.New("not found")
	}
	return b, nil
}

type transfer struct {
	key, from, to string
	minor         int64
	reason        string
}

type fakeWallet struct {
	mu    sync.Mutex
	seen  map[string]bool
	made  []transfer
	fail  bool
	broke map[string]bool // parties that cannot pay

	// bal is every party's balance. A party in strict (the real wallet's
	// system:ads) cannot go below zero: a transfer that would is refused as
	// insufficient funds, exactly as the ledger refuses it. Parties outside
	// strict (users in these tests, the outside world) are only tracked.
	bal    map[string]int64
	strict map[string]bool
	low    map[string]int64 // lowest balance each party ever had
}

func newFakeWallet() *fakeWallet {
	return &fakeWallet{seen: map[string]bool{}, bal: map[string]int64{}, low: map[string]int64{},
		strict: map[string]bool{"system:ads": true}}
}

func (w *fakeWallet) Transfer(_ context.Context, key, from, to string, amount moneyv1.Positive, reason string) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.fail {
		return errors.New("wallet down")
	}
	if w.broke[from] {
		return errorsv1.New(errorsv1.CodeFailedPrecondition, "insufficient funds").WithReason(walletv1.ReasonInsufficientFunds)
	}
	if w.seen[key] {
		return nil // replay
	}
	if w.strict[from] && w.bal[from] < amount.Minor() {
		return errorsv1.New(errorsv1.CodeFailedPrecondition, "insufficient funds").WithReason(walletv1.ReasonInsufficientFunds)
	}
	w.seen[key] = true
	w.bal[from] -= amount.Minor()
	w.bal[to] += amount.Minor()
	if w.bal[from] < w.low[from] {
		w.low[from] = w.bal[from]
	}
	w.made = append(w.made, transfer{key, from, to, amount.Minor(), reason})
	return nil
}

func (w *fakeWallet) Balance(_ context.Context, party string) (walletv1.BalanceReply, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	a, err := moneyv1.New(moneyv1.AssetCredit, w.bal[party])
	if err != nil {
		return walletv1.BalanceReply{}, err
	}
	return walletv1.BalanceReply{PerAsset: []moneyv1.Amount{a}, Spendable: a}, nil
}

func (w *fakeWallet) balance(party string) int64 {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.bal[party]
}

func (w *fakeWallet) setBalance(party string, n int64) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.bal[party] = n
}

func (w *fakeWallet) paidTo(to string) (sum int64) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, t := range w.made {
		if t.to == to {
			sum += t.minor
		}
	}
	return sum
}

type fakeMember struct {
	out   map[[2]int64]bool // (chat,user) -> currently in
	delay time.Duration     // slows each answer, so concurrent passes line up
}

func (m *fakeMember) IsMemberSince(ctx context.Context, chat, user int64, _ time.Time) (bool, error) {
	return m.IsMember(ctx, chat, user)
}

func (m *fakeMember) IsMember(_ context.Context, chat, user int64) (bool, error) {
	time.Sleep(m.delay)
	in, ok := m.out[[2]int64{chat, user}]
	if !ok {
		return false, errors.New("unknown")
	}
	return in, nil
}

type rig struct {
	svc      *service.Service
	store    *store.Store
	wallet   *fakeWallet
	member   *fakeMember
	standing *fakeStanding
	creator  *fakeCreator
	now      time.Time
	pub      ed25519.PublicKey
	priv     ed25519.PrivateKey
	hub      adsv1.Caller
	product  adsv1.Caller // a service that is not an operator
}

func setup(t *testing.T) *rig {
	t.Helper()
	dsn := os.Getenv("ADS_TEST_DSN")
	if dsn == "" {
		t.Skip("ADS_TEST_DSN is not set")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if _, err := pool.Exec(ctx, `truncate join_requests, join_intents, campaign_shared_links, coverage_rechecks, coverage_gaps, membership_stays, settlement_spend, settlements, funds, memberships, placements, instances, campaigns cascade; delete from categories where id <> 'general';
		update settings set report_hidden = '{}', platform_buttons = 'free', fee_bps = 1500, free_share_bps = 5000, hold_below_score = 40, asset = 'TON', tiers = '[{"min_stay_s":60,"share_bps":1000},{"min_stay_s":3600,"share_bps":2500},{"min_stay_s":86400,"share_bps":5000},{"min_stay_s":604800,"share_bps":10000}]'`); err != nil {
		t.Fatal(err)
	}
	// Most of these tests are about campaigns that existed before links were
	// made per bot: each gets a legacy link, so a product's check counts.
	// Tests of the links drop the trigger (newLinks).
	if _, err := pool.Exec(ctx, `
		create or replace function test_legacy_link() returns trigger language plpgsql as
		$$ begin if new.kind = 'join' then new.legacy_url := 'https://t.me/+old' || abs(new.chat_id); end if; return new; end $$;
		drop trigger if exists test_legacy on campaigns;
		create trigger test_legacy before insert on campaigns for each row execute function test_legacy_link()`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = pool.Exec(context.Background(), `drop trigger if exists test_legacy on campaigns`) })
	st := store.FromPool(pool)
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	r := &rig{store: st, wallet: newFakeWallet(), member: &fakeMember{out: map[[2]int64]bool{}}, standing: newStanding(), now: start, pub: pub, priv: priv}
	creator := &fakeCreator{bots: map[string]creatorv1.Instance{
		"inst_paid": {ID: "inst_paid", User: "user:7", Free: false, PlatformSlots: 0},
		"inst_free": {ID: "inst_free", User: "user:8", Free: true, PlatformSlots: 1},
	}}
	r.creator = creator
	az := auth.New("secret", "panel")
	r.svc, err = service.New(st, creator, r.wallet, r.member, az, func() time.Time { return r.now },
		service.Config{Key: priv, AdsAccount: "system:ads", Revenue: "system:revenue", PublicURL: "https://panel.example"}, quiet())
	if err != nil {
		t.Fatal(err)
	}
	r.svc.SetStanding(r.standing)
	r.hub = adsv1.Caller{ServiceID: "panel", ServiceKey: auth.ComputeServiceKey("secret", "panel")}
	r.product = adsv1.Caller{ServiceID: "uploader", ServiceKey: auth.ComputeServiceKey("secret", "uploader")}
	// The platform's own campaigns are paid out of money the platform put in
	// the ads account, not out of advertisers' budgets: fund that float here.
	r.wallet.setBalance("system:ads", platformFloat)
	// Two sponsors: the main one at 2000 per member, another at 1000.
	for _, c := range []adsv1.Campaign{
		{ChatID: -100, Title: "Main", JoinURL: "https://t.me/+main", PricePer100: adsv1.Money{Asset: "TON", Minor: 200000}, Main: true},
		{ChatID: -200, Title: "Other", JoinURL: "https://t.me/+other", PricePer100: adsv1.Money{Asset: "TON", Minor: 100000}},
	} {
		if _, err := r.svc.SaveCampaign(ctx, adsv1.SaveCampaign{Caller: r.hub, Campaign: c}); err != nil {
			t.Fatal(err)
		}
	}
	return r
}

func (r *rig) slots(t *testing.T, instance string, offered int) sponsorv1.Slots {
	t.Helper()
	reply, err := r.svc.Slots(context.Background(), sponsorv1.SlotsRequest{Instance: instance, Product: "uploader", OfferedSlots: offered})
	if err != nil {
		t.Fatal(err)
	}
	s, err := sponsorv1.Verify(r.pub, reply, instance, r.now)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func (r *rig) join(t *testing.T, instance string, chat, user int64, in bool) {
	t.Helper()
	if err := r.svc.Membership(context.Background(), sponsorv1.MembershipEvent{Instance: instance, ChatID: chat, UserID: user, Member: in, At: r.now}); err != nil {
		t.Fatal(err)
	}
}

func TestSeatsAreSignedAndDealtByPlan(t *testing.T) {
	r := setup(t)
	// A free bot: its owned seat carries the main sponsor.
	s := r.slots(t, "inst_free", 0)
	if s.PlatformSlots != 1 || len(s.Slots) != 1 || !s.Slots[0].Main || s.Slots[0].Sold {
		t.Fatalf("free bot: %+v", s)
	}
	// A paid bot that grants nothing gets nothing; granting two gets two,
	// both marked sold (the renter's), with no owned seat.
	if s := r.slots(t, "inst_paid", 0); s.PlatformSlots != 0 || len(s.Slots) != 0 {
		t.Fatalf("paid, nothing granted: %+v", s)
	}
	s = r.slots(t, "inst_paid", 2)
	if s.PlatformSlots != 0 || len(s.Slots) != 2 || !s.Slots[0].Sold || !s.Slots[1].Sold {
		t.Fatalf("paid, two granted: %+v", s)
	}
	// A bot creator does not know is refused.
	if _, err := r.svc.Slots(context.Background(), sponsorv1.SlotsRequest{Instance: "inst_nope", Product: "uploader"}); err == nil {
		t.Fatal("unknown bot got sponsors")
	}
}

func TestRentersArePaidDailyForStaysMinusTheFeeAndNeverTwice(t *testing.T) {
	r := setup(t)
	ctx := context.Background()
	s := r.slots(t, "inst_paid", 2)
	chatA, chatB := s.Slots[0].ChatID, s.Slots[1].ChatID
	priceA, priceB := price(chatA), price(chatB)

	// Day 0, 08:00: three people are sent; two join chat A, one joins B,
	// one is checked and never joins.
	r.join(t, "inst_paid", chatA, 1, true)
	r.join(t, "inst_paid", chatA, 2, true)
	r.join(t, "inst_paid", chatB, 3, true)
	r.join(t, "inst_paid", chatA, 4, false)
	// Their own lock, not a placement: ignored.
	r.join(t, "inst_paid", -999, 5, true)

	// Settling right away pays nothing: nobody has stayed a minute.
	rep, err := r.svc.Settle(ctx)
	if err != nil || rep.Settlements != 0 {
		t.Fatalf("too early: %+v %v", rep, err)
	}

	// 2 hours in: the hour tier (25%). One settlement for the bot.
	r.now = start.Add(2 * time.Hour)
	r.member.out = map[[2]int64]bool{{chatA, 1}: true, {chatA, 2}: true, {chatB, 3}: true}
	rep, err = r.svc.Settle(ctx)
	if err != nil {
		t.Fatal(err)
	}
	gross := 2*(priceA*2500/10000) + priceB*2500/10000
	fee := gross * 1500 / 10000
	if rep.Settlements != 1 || rep.PaidMinor != gross-fee || rep.FeeMinor != fee {
		t.Fatalf("day 0: %+v (want gross %d fee %d)", rep, gross, fee)
	}
	if got := r.wallet.paidTo("user:7"); got != gross-fee {
		t.Fatalf("renter got %d, want %d", got, gross-fee)
	}
	if got := r.wallet.paidTo("system:revenue"); got != fee {
		t.Fatalf("fee got %d, want %d", got, fee)
	}
	// The same day again: nothing more (one settlement per bot per day, and
	// nothing new is owed anyway).
	rep, _ = r.svc.Settle(ctx)
	if rep.Settlements != 0 || len(r.wallet.made) != 2 {
		t.Fatalf("same day paid again: %+v %v", rep, r.wallet.made)
	}

	// Day 1, 10:00: user 2 has left chat A (the member-bot says so); the
	// other two are past the day tier (50%).
	r.now = start.Add(26 * time.Hour)
	r.member.out[[2]int64{chatA, 2}] = false
	rep, err = r.svc.Settle(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// user 1: 50% of A now, paid 25% → 25% more. user 3: 25% more of B.
	// user 2: left after ~26h? No — the re-check marks them out at 26h, so
	// their stay is 26h: also the day tier. They earn the step too, and
	// stop earning after.
	want := 2*(priceA*5000/10000-priceA*2500/10000) + (priceB*5000/10000 - priceB*2500/10000)
	if rep.Settlements != 1 || rep.PaidMinor+rep.FeeMinor != want {
		t.Fatalf("day 1: %+v (want gross %d)", rep, want)
	}

	// Day 10: user 1 and 3 reached the full price; user 2 (left at 26h)
	// earns nothing more. Total paid over the life = full price for 1 and
	// 3, half for 2.
	r.now = start.Add(10 * 24 * time.Hour)
	if _, err := r.svc.Settle(ctx); err != nil {
		t.Fatal(err)
	}
	totalGross := priceA + priceB + priceA*5000/10000
	var got int64
	for _, tr := range r.wallet.made {
		got += tr.minor
	}
	if got != totalGross {
		t.Fatalf("lifetime gross %d, want %d (%+v)", got, totalGross, r.wallet.made)
	}
	// Day 20: nothing new.
	r.now = start.Add(20 * 24 * time.Hour)
	if rep, _ := r.svc.Settle(ctx); rep.Settlements != 0 {
		t.Fatalf("paid after the top tier: %+v", rep)
	}

	// What the console shows the renter.
	inst, err := r.svc.Instance(ctx, adsv1.InstanceRequest{Caller: r.hub, Instance: "inst_paid", User: "user:7"})
	if err != nil || inst.Joined != 3 || inst.Inside != 2 || inst.Accrued.Minor != 0 || inst.EarnedTotal.Minor == 0 {
		t.Fatalf("instance view: %+v %v", inst, err)
	}
	if _, err := r.svc.Instance(ctx, adsv1.InstanceRequest{Caller: r.hub, Instance: "inst_paid", User: "user:9"}); err == nil {
		t.Fatal("a stranger read the bot's earnings")
	}
	list, _ := r.svc.Settlements(ctx, adsv1.SettlementsRequest{Caller: r.hub, Instance: "inst_paid", User: "user:7"})
	if len(list.Items) != 3 || list.Items[0].State != "paid" {
		t.Fatalf("settlements: %+v", list.Items)
	}
}

func TestACrashBetweenRecordingAndPayingPaysOnceOnRetry(t *testing.T) {
	r := setup(t)
	ctx := context.Background()
	s := r.slots(t, "inst_paid", 1)
	r.join(t, "inst_paid", s.Slots[0].ChatID, 1, true)
	r.now = start.Add(2 * time.Hour)
	r.member.out = map[[2]int64]bool{{s.Slots[0].ChatID, 1}: true}

	r.wallet.fail = true
	rep, err := r.svc.Settle(ctx)
	if err != nil || rep.Settlements != 0 {
		t.Fatalf("wallet down: %+v %v", rep, err)
	}
	pending, _ := r.store.Pending(ctx)
	if len(pending) != 1 {
		t.Fatal("no pending settlement recorded")
	}
	r.wallet.fail = false
	rep, err = r.svc.Settle(ctx)
	if err != nil || rep.Settlements != 1 {
		t.Fatalf("retry: %+v %v", rep, err)
	}
	if rep, _ := r.svc.Settle(ctx); rep.Settlements != 0 || len(r.wallet.made) != 2 {
		t.Fatalf("paid twice: %+v %v", rep, r.wallet.made)
	}
}

func TestCategoriesChangeWhatAMemberIsWorth(t *testing.T) {
	r := setup(t)
	ctx := context.Background()
	if _, err := r.svc.SaveCategory(ctx, adsv1.SaveCategory{Caller: r.hub, Category: adsv1.Category{ID: "adult", Title: "Adult", RateBps: 4000}}); err != nil {
		t.Fatal(err)
	}
	s := r.slots(t, "inst_paid", 1)
	// The renter cannot pick the category — the operator does (AD-03).
	if _, err := r.svc.SetCategory(ctx, adsv1.SetCategory{Caller: r.hub, Instance: "inst_paid", Category: "adult", User: "user:7"}); !isReason(err, service.ReasonOperatorDecides) {
		t.Fatalf("renter set the category: %v", err)
	}
	if _, err := r.svc.SetCategory(ctx, adsv1.SetCategory{Caller: r.hub, Instance: "inst_paid", Category: "adult"}); err != nil {
		t.Fatal(err)
	}
	r.join(t, "inst_paid", s.Slots[0].ChatID, 1, true)
	r.now = start.Add(8 * 24 * time.Hour)
	r.member.out = map[[2]int64]bool{{s.Slots[0].ChatID, 1}: true}
	rep, err := r.svc.Settle(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := price(s.Slots[0].ChatID) * 4000 / 10000
	if rep.PaidMinor+rep.FeeMinor != want {
		t.Fatalf("adult rate: got %d, want %d", rep.PaidMinor+rep.FeeMinor, want)
	}
	// An unknown category is refused; a non-operator service is refused.
	if _, err := r.svc.SetCategory(ctx, adsv1.SetCategory{Caller: r.hub, Instance: "inst_paid", Category: "nope"}); err == nil {
		t.Fatal("unknown category accepted")
	}
	if _, err := r.svc.SetCategory(ctx, adsv1.SetCategory{Caller: r.product, Instance: "inst_paid", Category: "general"}); err == nil {
		t.Fatal("a product service set the category")
	}
}

func TestFreeBotsArePaidTheFreeShare(t *testing.T) {
	r := setup(t)
	ctx := context.Background()
	// The free bot carries the platform's main sponsor on its owned seat;
	// its renter is paid half (the default free share) of a member's worth,
	// minus the fee. The advertiser side is charged the full worth.
	s := r.slots(t, "inst_free", 0)
	chat := s.Slots[0].ChatID
	r.join(t, "inst_free", chat, 1, true)
	r.now = start.Add(8 * 24 * time.Hour)
	r.member.out = map[[2]int64]bool{{chat, 1}: true}
	rep, err := r.svc.Settle(ctx)
	if err != nil || rep.Settlements != 1 {
		t.Fatalf("free bot: %+v %v", rep, err)
	}
	gross := price(chat)
	renter := gross * 5000 / 10000
	net := renter - renter*1500/10000
	if rep.PaidMinor != net || rep.FeeMinor != gross-net {
		t.Fatalf("free share: paid %d fee %d, want paid %d fee %d", rep.PaidMinor, rep.FeeMinor, net, gross-net)
	}
	if got := r.wallet.paidTo("user:8"); got != net {
		t.Fatalf("renter got %d, want %d", got, net)
	}
	inst, err := r.svc.Instance(ctx, adsv1.InstanceRequest{Caller: r.hub, Instance: "inst_free", User: "user:8"})
	if err != nil || !inst.Free || inst.ShareBps != 5000 || inst.EarnedTotal.Minor != net {
		t.Fatalf("instance view: %+v %v", inst, err)
	}
	// The operator can pay free bots in full — or nothing at all.
	set, _ := r.svc.Settings(ctx, adsv1.AdminRequest{Caller: r.hub})
	set.FreeShareBps = 0
	if _, err := r.svc.SaveSettings(ctx, adsv1.SaveSettings{Caller: r.hub, Settings: set}); err != nil {
		t.Fatal(err)
	}
	r.join(t, "inst_free", chat, 2, true)
	r.now = start.Add(16 * 24 * time.Hour)
	r.member.out[[2]int64{chat, 2}] = true
	rep, err = r.svc.Settle(ctx)
	if err != nil || rep.Settlements != 1 || rep.PaidMinor != 0 || rep.FeeMinor != gross {
		t.Fatalf("zero share: %+v %v", rep, err)
	}
}

func price(chat int64) int64 {
	if chat == -100 {
		return 2000
	}
	return 1000
}

// The advertiser's story: propose, get approved, fund, be spent, be paid
// back what was not spent.
func TestAnAdvertisersBudgetIsTheCeilingAndTheRestComesBack(t *testing.T) {
	r := setup(t)
	ctx := context.Background()
	adv := "user:50"

	// Propose a channel at 1000 per member. Twice with one key: one campaign.
	create := adsv1.CreateCampaign{Caller: r.hub, User: adv, ChatID: -300, Title: "My channel", JoinURL: "https://t.me/+mine",
		PricePer100: adsv1.Money{Asset: "TON", Minor: 100000}, Key: "form-1"}
	c1, err := r.svc.CreateCampaign(ctx, create)
	if err != nil || c1.State != "pending" || c1.Advertiser != adv {
		t.Fatalf("%+v %v", c1, err)
	}
	if c2, _ := r.svc.CreateCampaign(ctx, create); c2.ID != c1.ID {
		t.Fatal("the same key made a second campaign")
	}
	// Pending campaigns are placed nowhere; it appears in the operator's list.
	if s := r.slots(t, "inst_paid", 3); len(s.Slots) != 2 {
		t.Fatalf("pending campaign placed: %+v", s)
	}
	mine, _ := r.svc.MyCampaigns(ctx, adsv1.ForUser{Caller: r.hub, User: adv})
	if len(mine.Items) != 1 {
		t.Fatal("advertiser cannot see their campaign")
	}

	// Funding before approval is fine; a broke advertiser is refused with the reason.
	r.wallet.broke = map[string]bool{"user:51": true}
	if _, err := r.svc.FundCampaign(ctx, adsv1.FundCampaign{Caller: r.hub, User: "user:51", ID: c1.ID, Amount: adsv1.Money{Asset: "TON", Minor: 5}, Key: "f"}); err == nil {
		t.Fatal("a stranger funded someone else's campaign")
	}
	fund := adsv1.FundCampaign{Caller: r.hub, User: adv, ID: c1.ID, Amount: adsv1.Money{Asset: "TON", Minor: 2500}, Key: "fund-1"}
	funded, err := r.svc.FundCampaign(ctx, fund)
	if err != nil || funded.Budget.Minor != 2500 {
		t.Fatalf("fund: %+v %v", funded, err)
	}
	if again, _ := r.svc.FundCampaign(ctx, fund); again.Budget.Minor != 2500 || len(r.wallet.made) != 1 {
		t.Fatalf("funded twice: %+v %v", again, r.wallet.made)
	}
	if r.wallet.made[0].from != adv || r.wallet.made[0].to != "system:ads" || r.wallet.made[0].minor != 2500 {
		t.Fatalf("escrow transfer: %+v", r.wallet.made[0])
	}

	// Approve. Now it is placed, on the advertiser's money.
	if _, err := r.svc.DecideCampaign(ctx, adsv1.DecideCampaign{Caller: r.hub, ID: c1.ID, Approve: true, By: "user:1"}); err != nil {
		t.Fatal(err)
	}
	s := r.slots(t, "inst_paid", 3)
	if len(s.Slots) != 3 {
		t.Fatalf("approved campaign not placed: %+v", s)
	}
	// Three of the bot's users join the advertiser's channel and stay past
	// the week: worth 3000, but the budget is 2500.
	for _, u := range []int64{1, 2, 3} {
		r.join(t, "inst_paid", -300, u, true)
	}
	r.now = start.Add(8 * 24 * time.Hour)
	r.member.out = map[[2]int64]bool{{-300, 1}: true, {-300, 2}: true, {-300, 3}: true}
	rep, err := r.svc.Settle(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if rep.PaidMinor+rep.FeeMinor != 2500 {
		t.Fatalf("spent past the budget: %+v", rep)
	}
	c, _ := r.store.Campaign(ctx, c1.ID)
	if c.State != "exhausted" || c.SpentMinor != 2500 {
		t.Fatalf("after spending: %+v", c)
	}
	// Exhausted: no longer placed.
	if s := r.slots(t, "inst_paid", 3); len(s.Slots) != 2 {
		t.Fatalf("exhausted campaign still placed: %+v", s)
	}
	// Funding again reactivates it and pays the member the rest.
	if _, err := r.svc.FundCampaign(ctx, adsv1.FundCampaign{Caller: r.hub, User: adv, ID: c1.ID, Amount: adsv1.Money{Asset: "TON", Minor: 1000}, Key: "fund-2"}); err != nil {
		t.Fatal(err)
	}
	r.now = r.now.Add(24 * time.Hour)
	rep, _ = r.svc.Settle(ctx)
	if rep.PaidMinor+rep.FeeMinor != 500 {
		t.Fatalf("the rest of the stay: %+v", rep)
	}
	// Delete: 500 left comes back, once.
	del, err := r.svc.DeleteCampaign(ctx, adsv1.CampaignAction{Caller: r.hub, User: adv, ID: c1.ID})
	if err != nil || del.State != "deleted" || del.Refunded.Minor != 500 {
		t.Fatalf("delete: %+v %v", del, err)
	}
	last := r.wallet.made[len(r.wallet.made)-1]
	if last.to != adv || last.minor != 500 || last.reason != "ads_refund" {
		t.Fatalf("refund: %+v", last)
	}

	// A rejected proposal refunds what was put in.
	c3, _ := r.svc.CreateCampaign(ctx, adsv1.CreateCampaign{Caller: r.hub, User: adv, ChatID: -400, Title: "Other", JoinURL: "https://t.me/+o",
		PricePer100: adsv1.Money{Asset: "TON", Minor: 1000}, Key: "form-2"})
	if _, err := r.svc.FundCampaign(ctx, adsv1.FundCampaign{Caller: r.hub, User: adv, ID: c3.ID, Amount: adsv1.Money{Asset: "TON", Minor: 70}, Key: "f3"}); err != nil {
		t.Fatal(err)
	}
	rej, err := r.svc.DecideCampaign(ctx, adsv1.DecideCampaign{Caller: r.hub, ID: c3.ID, Approve: false, By: "user:1", Note: "no"})
	if err != nil || rej.State != "rejected" || rej.Refunded.Minor != 70 || rej.Note != "no" {
		t.Fatalf("reject: %+v %v", rej, err)
	}
	// An operator cannot edit an advertiser's campaign through the platform's save.
	if _, err := r.svc.SaveCampaign(ctx, adsv1.SaveCampaign{Caller: r.hub, Campaign: adsv1.Campaign{ID: c1.ID, ChatID: -300, Title: "x", JoinURL: "https://t.me/+x", PricePer100: adsv1.Money{Asset: "TON", Minor: 100}}}); err == nil {
		t.Fatal("operator edited an advertiser's campaign")
	}
}

// A join/leave loop on a bot: the day's payout is held, the advertiser is
// not out of pocket once the operator voids it, and a released one pays.
func TestALoopingBotsPayoutIsHeldAndTheOperatorDecides(t *testing.T) {
	r := setup(t)
	ctx := context.Background()
	adv := "user:50"

	// An advertiser's funded, approved campaign at 1000 per member.
	c, err := r.svc.CreateCampaign(ctx, adsv1.CreateCampaign{Caller: r.hub, User: adv, ChatID: -300, Title: "Mine", JoinURL: "https://t.me/+m",
		PricePer100: adsv1.Money{Asset: "TON", Minor: 100000}, Key: "k"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.svc.FundCampaign(ctx, adsv1.FundCampaign{Caller: r.hub, User: adv, ID: c.ID, Amount: adsv1.Money{Asset: "TON", Minor: 100000}, Key: "f"}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.svc.DecideCampaign(ctx, adsv1.DecideCampaign{Caller: r.hub, ID: c.ID, Approve: true, By: "user:1"}); err != nil {
		t.Fatal(err)
	}
	r.slots(t, "inst_paid", 3)

	// Thirty accounts join within the same minute and twenty-eight are
	// gone five minutes later. Two stay.
	for u := int64(1); u <= 30; u++ {
		r.join(t, "inst_paid", -300, u, true)
	}
	r.now = start.Add(5 * time.Minute)
	for u := int64(3); u <= 30; u++ {
		r.join(t, "inst_paid", -300, u, false)
	}
	// Next day: the stays earned the first tier, so there is a payout —
	// and it is held, with the reasons on it. No money moved.
	r.now = start.Add(26 * time.Hour)
	r.member.out = map[[2]int64]bool{{-300, 1}: true, {-300, 2}: true}
	rep, err := r.svc.Settle(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Held != 1 || rep.Settlements != 0 || len(r.wallet.made) != 1 { // only the escrow transfer
		t.Fatalf("expected one held settlement and no payout: %+v %v", rep, r.wallet.made)
	}
	list, _ := r.svc.Settlements(ctx, adsv1.SettlementsRequest{Caller: r.hub})
	if len(list.Items) != 1 || list.Items[0].State != "held" || list.Items[0].Score >= 40 || len(list.Items[0].Reasons) == 0 {
		t.Fatalf("held settlement: %+v", list.Items)
	}
	held := list.Items[0]
	inst, _ := r.svc.Instance(ctx, adsv1.InstanceRequest{Caller: r.hub, Instance: "inst_paid"})
	if inst.TrustLabel == "" || inst.Trust != held.Score {
		t.Fatalf("operator's instance view lacks trust: %+v", inst)
	}
	if mine, _ := r.svc.Instance(ctx, adsv1.InstanceRequest{Caller: r.hub, Instance: "inst_paid", User: "user:7"}); mine.TrustLabel != "" {
		t.Fatal("the renter was shown the score")
	}
	// The advertiser's budget was drawn on when the day was recorded…
	before, _ := r.svc.MyCampaigns(ctx, adsv1.ForUser{Caller: r.hub, User: adv})
	if before.Items[0].Spent.Minor != held.Gross.Minor || held.Gross.Minor == 0 {
		t.Fatalf("spend not recorded: %+v vs %+v", before.Items[0], held)
	}
	// …and comes back when the operator voids it. Nobody is paid.
	voided, err := r.svc.VoidSettlement(ctx, adsv1.SettlementAction{Caller: r.hub, ID: held.ID})
	if err != nil || voided.State != "voided" {
		t.Fatalf("void: %+v %v", voided, err)
	}
	after, _ := r.svc.MyCampaigns(ctx, adsv1.ForUser{Caller: r.hub, User: adv})
	if after.Items[0].Spent.Minor != 0 {
		t.Fatalf("spend not returned: %+v", after.Items[0])
	}
	if len(r.wallet.made) != 1 {
		t.Fatalf("a voided settlement paid someone: %v", r.wallet.made)
	}
	// Voiding twice, or releasing a voided one, is refused.
	if _, err := r.svc.VoidSettlement(ctx, adsv1.SettlementAction{Caller: r.hub, ID: held.ID}); !isReason(err, service.ReasonNotHeld) {
		t.Fatalf("voided twice: %v", err)
	}
	if _, err := r.svc.ReleaseSettlement(ctx, adsv1.SettlementAction{Caller: r.hub, ID: held.ID}); !isReason(err, service.ReasonNotHeld) {
		t.Fatalf("released a voided settlement: %v", err)
	}
	// The looped stays never earn again: a week on, the two real members
	// reach the full price and the rest earn nothing; that settlement is
	// held too (the month still looks like a loop), and releasing it pays.
	r.now = start.Add(8 * 24 * time.Hour)
	rep, err = r.svc.Settle(ctx)
	if err != nil || rep.Held != 1 {
		t.Fatalf("day 8: %+v %v", rep, err)
	}
	list, _ = r.svc.Settlements(ctx, adsv1.SettlementsRequest{Caller: r.hub})
	day2 := list.Items[0]
	if day2.State != "held" || day2.Members != 2 || day2.Gross.Minor != 2*(1000-500) {
		t.Fatalf("day 8 settlement: %+v", day2)
	}
	released, err := r.svc.ReleaseSettlement(ctx, adsv1.SettlementAction{Caller: r.hub, ID: day2.ID})
	if err != nil || released.State != "paid" {
		t.Fatalf("release: %+v %v", released, err)
	}
	if got := r.wallet.paidTo("user:7"); got != day2.Net.Minor {
		t.Fatalf("released payout %d, want %d", got, day2.Net.Minor)
	}
	// With the line at zero nothing is ever held.
	set, _ := r.svc.Settings(ctx, adsv1.AdminRequest{Caller: r.hub})
	set.HoldBelow = 0
	if _, err := r.svc.SaveSettings(ctx, adsv1.SaveSettings{Caller: r.hub, Settings: set}); err != nil {
		t.Fatal(err)
	}
	r.join(t, "inst_paid", -300, 31, true)
	r.now = start.Add(10 * 24 * time.Hour)
	r.member.out[[2]int64{-300, 31}] = true
	if rep, err := r.svc.Settle(ctx); err != nil || rep.Held != 0 || rep.Settlements != 1 {
		t.Fatalf("hold at zero: %+v %v", rep, err)
	}
	stats, _ := r.svc.Stats(ctx, adsv1.AdminRequest{Caller: r.hub})
	if stats.Held != 0 || stats.Campaigns == 0 {
		t.Fatalf("stats: %+v", stats)
	}
}

// isReason reports a Fault with the given reason.
func isReason(err error, reason string) bool {
	var f service.Fault
	return errors.As(err, &f) && f.Reason == reason
}

// ── the ads account never pays out money nobody paid in ────────────────────

// approvedCampaign makes an advertiser's campaign, funds it from the
// advertiser's wallet and has an operator approve it.
func (r *rig) approvedCampaign(t *testing.T, adv string, chat, price, budget int64) adsv1.Campaign {
	t.Helper()
	ctx := context.Background()
	c, err := r.svc.CreateCampaign(ctx, adsv1.CreateCampaign{Caller: r.hub, User: adv, ChatID: chat, Title: "Ad", JoinURL: "https://t.me/+ad",
		PricePer100: adsv1.Money{Asset: "TON", Minor: (price) * 100}, Key: "form"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.svc.FundCampaign(ctx, adsv1.FundCampaign{Caller: r.hub, User: adv, ID: c.ID,
		Amount: adsv1.Money{Asset: "TON", Minor: budget}, Key: "fund"}); err != nil {
		t.Fatal(err)
	}
	if c, err = r.svc.DecideCampaign(ctx, adsv1.DecideCampaign{Caller: r.hub, ID: c.ID, Approve: true, By: "user:1"}); err != nil {
		t.Fatal(err)
	}
	return c
}

// stays puts n users into chat through a bot, who then stay past the week.
func (r *rig) stays(t *testing.T, instance string, chat, firstUser int64, n int) {
	t.Helper()
	r.slots(t, instance, 3)
	for u := firstUser; u < firstUser+int64(n); u++ {
		r.join(t, instance, chat, u, true)
		r.member.out[[2]int64{chat, u}] = true
	}
}

// A platform campaign has no advertiser behind it, so what it pays comes from
// money the platform itself put in the ads account — and never from an
// advertiser's budget. With nothing of the platform's there, it pays nothing
// and remembers nothing, so funding the account later pays the whole debt.
func TestPlatformCampaignsPayOnlyFromThePlatformsOwnMoney(t *testing.T) {
	r := setup(t)
	ctx := context.Background()

	// An advertiser's 2500 sits in the ads account; the platform has put in nothing.
	r.wallet.setBalance("system:ads", 0)
	r.approvedCampaign(t, "user:50", -300, 1000, 2500)
	r.stays(t, "inst_free", -100, 1, 3) // the main sponsor, 2000 a member
	r.now = start.Add(8 * 24 * time.Hour)

	rep, err := r.svc.Settle(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Settlements != 0 || rep.PaidMinor != 0 || len(r.wallet.made) != 1 { // 1: the advertiser's funding
		t.Fatalf("the platform paid out with nothing of its own in the ads account: %+v %+v", rep, r.wallet.made)
	}
	if got := r.wallet.balance("system:ads"); got != 2500 {
		t.Fatalf("an advertiser's escrow was touched: %d", got)
	}
	// Nothing was marked paid, so the debt is whole once the platform funds it.
	r.wallet.setBalance("system:ads", 2500+6000)
	r.now = r.now.Add(24 * time.Hour)
	rep, err = r.svc.Settle(ctx)
	if err != nil || rep.PaidMinor+rep.FeeMinor != 6000 {
		t.Fatalf("after funding: %+v %v", rep, err)
	}
	if got := r.wallet.balance("system:ads"); got != 2500 {
		t.Fatalf("escrow after the platform's payout = %d, want the advertiser's 2500", got)
	}
	// A partly funded platform pays what it can, in order, and no more.
	r.stays(t, "inst_free", -100, 4, 2) // two more members worth 4000
	r.wallet.setBalance("system:ads", 2500+1500)
	r.now = r.now.Add(24 * time.Hour)
	rep, err = r.svc.Settle(ctx)
	if err != nil || rep.PaidMinor+rep.FeeMinor != 1500 {
		t.Fatalf("partly funded: %+v %v", rep, err)
	}
	if low := r.wallet.low["system:ads"]; low < 0 {
		t.Fatalf("the ads account went negative: %d", low)
	}
}

// A settlement asked to draw more than a campaign's budget holds is refused
// whole and leaves nothing behind: no settlement, no member marked paid, no
// spend. Asking again is the same answer; the budget is untouched.
func TestASettlementPastTheBudgetIsRefusedWholeAndLeavesNothing(t *testing.T) {
	r := setup(t)
	ctx := context.Background()
	c := r.approvedCampaign(t, "user:50", -300, 1000, 1000)
	r.stays(t, "inst_paid", -300, 1, 1)

	day := time.Date(2026, 9, 30, 0, 0, 0, 0, time.UTC)
	for i := 0; i < 2; i++ {
		_, err := r.store.OpenSettlement(ctx,
			store.Settlement{Day: day, Instance: "inst_paid", Owner: "user:7", Members: 1, GrossMinor: 1001, FeeMinor: 150, Asset: "TON"},
			[]store.Paid{{ChatID: -300, UserID: 1, Minor: 1001}}, []store.Spend{{Campaign: c.ID, Minor: 1001}})
		if !errors.Is(err, store.ErrBudgetExhausted) {
			t.Fatalf("attempt %d: %v, want ErrBudgetExhausted", i, err)
		}
	}
	got, _ := r.store.Campaign(ctx, c.ID)
	if got.SpentMinor != 0 || got.State != "active" {
		t.Fatalf("a refused settlement spent budget: %+v", got)
	}
	if list, _ := r.store.Settlements(ctx, "inst_paid", 10); len(list) != 0 {
		t.Fatalf("a refused settlement was recorded: %+v", list)
	}
	// The member was not marked paid: the real pass still pays the full stay.
	r.now = start.Add(8 * 24 * time.Hour)
	rep, err := r.svc.Settle(ctx)
	if err != nil || rep.PaidMinor+rep.FeeMinor != 1000 {
		t.Fatalf("the real pass: %+v %v", rep, err)
	}
	// Exactly spent: exhausted, and a second pass pays nothing more.
	got, _ = r.store.Campaign(ctx, c.ID)
	if got.State != "exhausted" || got.SpentMinor != 1000 {
		t.Fatalf("after the budget ran out: %+v", got)
	}
	r.now = r.now.Add(24 * time.Hour)
	if rep, _ = r.svc.Settle(ctx); rep.Settlements != 0 || len(r.wallet.made) != 3 { // fund, payout, fee
		t.Fatalf("paid again past the budget: %+v %+v", rep, r.wallet.made)
	}
}

// A paused or refunded campaign is not spent from, even if a pass read it
// while it was still active.
func TestADeletedCampaignCannotBeSpentFromAndIsRefundedOnce(t *testing.T) {
	r := setup(t)
	ctx := context.Background()
	c := r.approvedCampaign(t, "user:50", -300, 1000, 2500)
	if _, err := r.svc.DeleteCampaign(ctx, adsv1.CampaignAction{Caller: r.hub, User: "user:50", ID: c.ID}); err != nil {
		t.Fatal(err)
	}
	_, err := r.store.OpenSettlement(ctx,
		store.Settlement{Day: start, Instance: "inst_paid", Owner: "user:7", Members: 1, GrossMinor: 10, Asset: "TON"},
		nil, []store.Spend{{Campaign: c.ID, Minor: 10}})
	if !errors.Is(err, store.ErrBudgetExhausted) {
		t.Fatalf("spent from a deleted campaign: %v", err)
	}
	// Deleting again refunds nothing more.
	if _, err := r.svc.DeleteCampaign(ctx, adsv1.CampaignAction{Caller: r.hub, User: "user:50", ID: c.ID}); err != nil {
		t.Fatal(err)
	}
	if got := r.wallet.balance("system:ads"); got != platformFloat {
		t.Fatalf("ads account = %d, want only the platform's float after the refund", got)
	}
	if got := r.wallet.balance("user:50"); got != 0 { // funded 2500 out, 2500 back
		t.Fatalf("advertiser = %d", got)
	}
}

// Several passes at once, two bots racing for one campaign whose budget is
// smaller than either could take: the budget is spent exactly once, the ads
// account never goes below zero, and every transfer out is matched by a
// settlement. Run with -race.
func TestConcurrentSettlementsCannotOverdrawABudgetOrTheAdsAccount(t *testing.T) {
	for round := 0; round < 5; round++ {
		r := setup(t)
		ctx := context.Background()
		r.wallet.setBalance("system:ads", 0) // only the advertiser's money is there
		c := r.approvedCampaign(t, "user:50", -300, 1000, 2500)
		r.stays(t, "inst_paid", -300, 1, 3)
		r.stays(t, "inst_free", -300, 11, 3)
		r.now = start.Add(8 * 24 * time.Hour)
		r.member.delay = 3 * time.Millisecond // lines the passes up before they read the dues

		var wg sync.WaitGroup
		for i := 0; i < 6; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				if _, err := r.svc.Settle(ctx); err != nil {
					t.Errorf("a pass failed half-way: %v", err)
				}
			}()
		}
		wg.Wait()
		r.member.delay = 0
		// One more, alone, finishes anything a pass left pending.
		if _, err := r.svc.Settle(ctx); err != nil {
			t.Fatal(err)
		}

		got, _ := r.store.Campaign(ctx, c.ID)
		if got.SpentMinor != 2500 || got.State != "exhausted" {
			t.Fatalf("round %d: campaign %+v, want exactly 2500 spent", round, got)
		}
		if low := r.wallet.low["system:ads"]; low < 0 {
			t.Fatalf("round %d: the ads account went to %d", round, low)
		}
		if bal := r.wallet.balance("system:ads"); bal != 0 {
			t.Fatalf("round %d: %d left in the ads account, want all 2500 paid out", round, bal)
		}
		var gross int64
		for _, inst := range []string{"inst_paid", "inst_free"} {
			list, _ := r.store.Settlements(ctx, inst, 10)
			for _, st := range list {
				if st.State != store.SettlementPaid {
					t.Fatalf("round %d: settlement %d left %s", round, st.ID, st.State)
				}
				gross += st.GrossMinor
			}
		}
		if gross != 2500 {
			t.Fatalf("round %d: settlements total %d, want 2500", round, gross)
		}
	}
}

// The guard at the store: many settlements, each from a stale view that says
// the budget could pay them, all racing for one campaign. The campaign's row
// lock lets exactly as many through as the budget holds; the rest are refused
// whole. Run with -race.
func TestConcurrentOpenSettlementsSpendTheBudgetExactlyOnce(t *testing.T) {
	r := setup(t)
	ctx := context.Background()
	c := r.approvedCampaign(t, "user:50", -300, 1000, 2500)
	r.slots(t, "inst_paid", 3) // the instance row the settlements point at

	const n = 12
	var wg sync.WaitGroup
	var won, refused, other atomic.Int64
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, err := r.store.OpenSettlement(ctx,
				store.Settlement{Day: start.AddDate(0, 0, i), Instance: "inst_paid", Owner: "user:7", Members: 1, GrossMinor: 1000, FeeMinor: 150, Asset: "TON"},
				nil, []store.Spend{{Campaign: c.ID, Minor: 1000}})
			switch {
			case err == nil:
				won.Add(1)
			case errors.Is(err, store.ErrBudgetExhausted):
				refused.Add(1)
			default:
				other.Add(1)
				t.Errorf("unexpected failure: %v", err)
			}
		}(i)
	}
	wg.Wait()
	if won.Load() != 2 || refused.Load() != n-2 || other.Load() != 0 {
		t.Fatalf("won %d refused %d other %d, want 2 / %d / 0", won.Load(), refused.Load(), other.Load(), n-2)
	}
	got, _ := r.store.Campaign(ctx, c.ID)
	if got.SpentMinor != 2000 || got.State != "active" {
		t.Fatalf("campaign %+v, want 2000 spent and 500 left", got)
	}
	if list, _ := r.store.Settlements(ctx, "inst_paid", 50); len(list) != 2 {
		t.Fatalf("%d settlements recorded, want 2", len(list))
	}
}
