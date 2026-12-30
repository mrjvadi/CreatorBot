package notify_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	moneyv1 "github.com/mrjvadi/platform-contracts/money/v1"
	walletv1 "github.com/mrjvadi/platform-contracts/wallet/v1"
	"github.com/mrjvadi/platform-sdk-go/botkit"
	"github.com/mrjvadi/platform-sdk-go/tg"

	"github.com/mrjvadi/creator/internal/notify"
)

// Real Postgres, because the guarantees (one claim wins, a claim survives a
// restart, a renewal gets fresh notices) live in the table.
//
//	CREATOR_TEST_DSN='postgres://.../creator_test' go test ./internal/notify/

var logMu sync.Mutex

var T0 = time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC) // an expiry

const day = 24 * time.Hour

type fixture struct {
	t    *testing.T
	pool *pgxpool.Pool
	ctx  context.Context
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	dsn := os.Getenv("CREATOR_TEST_DSN")
	if dsn == "" {
		t.Skip("CREATOR_TEST_DSN is not set")
	}
	ctx := context.Background()
	lock, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := lock.Exec(ctx, `select pg_advisory_lock(hashtext('creator-tests'))`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = lock.Close(ctx) })
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	f := &fixture{t: t, pool: pool, ctx: ctx}
	f.reset()
	return f
}

// reset empties the schema and seeds the one product every instance uses.
func (f *fixture) reset() {
	f.exec(`truncate instances, subscriptions, purchases, plans, product_versions, products, servers, topups, package_notices, packages, package_plans cascade`)
	f.exec(`insert into products (id, slug, title) values ('p', 'up', 'Uploader')`)
	f.exec(`insert into product_versions (id, product_id, version, artifact_ref, released) values ('v', 'p', '1', 'r@sha256:1', true)`)
	f.exec(`insert into servers (id, capacity) values ('s', 100)`)
}

func (f *fixture) exec(sql string, args ...any) {
	f.t.Helper()
	if _, err := f.pool.Exec(f.ctx, sql, args...); err != nil {
		f.t.Fatalf("%s: %v", sql, err)
	}
}

type inst struct {
	id, user, title, username string
	term                      int
	free, renewable           bool
	expires                   time.Time
	graceDays                 int
}

// add inserts a plan (once per shape), a subscription and an instance.
func (f *fixture) add(i inst) {
	f.t.Helper()
	if i.term == 0 {
		i.term = 30
	}
	plan := fmt.Sprintf("pl_%d_%t_%t_%d", i.term, i.free, i.renewable, i.graceDays)
	price := int64(2_000_000_000)
	if i.free {
		price = 0
	}
	f.exec(`insert into plans (id, product_id, version_id, title, free, price_minor, price_asset, term_days, renewable, grace_period_days)
	        values ($1, 'p', 'v', 'plan', $2, $3, 'TON', $4, $5, $6) on conflict do nothing`,
		plan, i.free, price, i.term, i.renewable, i.graceDays)
	sub := "sub_" + i.id
	f.exec(`insert into subscriptions (id, user_id, plan_id, version_id, started_at, expires_at, grace_until)
	        values ($1, $2, $3, 'v', $4, $5, $6)`, sub, i.user, plan, i.expires.Add(-time.Duration(i.term)*day), i.expires,
		i.expires.Add(time.Duration(i.graceDays)*day))
	// One live instance per bot (0013): every instance gets its own name.
	if i.id != basic.id {
		i.username = "b_" + strings.NewReplacer(":", "_", "-", "_").Replace(i.id)
	}
	slots := 0
	if i.free {
		slots = 1
	}
	f.exec(`insert into instances (id, subscription_id, product_id, version_id, server_id, title, username, free, platform_slots)
	        values ($1, $2, 'p', 'v', 's', $3, $4, $5, $6)`, i.id, sub, i.title, i.username, i.free, slots)
}

func (f *fixture) notices(id string) []string {
	rows, err := f.pool.Query(f.ctx, `select kind || case when sent_at is not null then ':sent' when gave_up_at is not null then ':gaveup' else ':claimed' end
	                                  from instance_notices where instance_id = $1 order by claimed_at, kind`, id)
	if err != nil {
		f.t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		_ = rows.Scan(&s)
		out = append(out, s)
	}
	return out
}

// ── fakes ──────────────────────────────────────────────────────────────────

type msg struct {
	chat int64
	text string
	kb   *tg.InlineKeyboardMarkup
}

type fakeSender struct {
	mu   sync.Mutex
	sent []msg
	errs []error // consumed one per call; nil entries succeed
}

func (s *fakeSender) Send(_ context.Context, chat int64, sc botkit.Screen, kb *tg.InlineKeyboardMarkup) error {
	text := sc.HTML()
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.errs) > 0 {
		e := s.errs[0]
		s.errs = s.errs[1:]
		if e != nil {
			return e
		}
	}
	s.sent = append(s.sent, msg{chat, text, kb})
	return nil
}

func (s *fakeSender) count() int { s.mu.Lock(); defer s.mu.Unlock(); return len(s.sent) }

type fakeBal struct {
	minor int64
	err   error
	calls int
	mu    sync.Mutex
}

func (b *fakeBal) Balance(context.Context, string) (walletv1.BalanceReply, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.calls++
	if b.err != nil {
		return walletv1.BalanceReply{}, b.err
	}
	a := moneyv1.MustNew(moneyv1.AssetTON, b.minor)
	return walletv1.BalanceReply{Spendable: a, Withdrawable: a, PerAsset: []moneyv1.Amount{a}}, nil
}

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time  { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *clock) set(t time.Time) { c.mu.Lock(); c.t = t; c.mu.Unlock() }

type rig struct {
	f    *fixture
	clk  *clock
	send *fakeSender
	bal  *fakeBal
	sw   *notify.Sweeper
	logs *bytes.Buffer
}

type safeBuf struct {
	mu *sync.Mutex
	b  *bytes.Buffer
}

func (s safeBuf) Write(p []byte) (int, error) { s.mu.Lock(); defer s.mu.Unlock(); return s.b.Write(p) }

func newRig(t *testing.T, cfg notify.Config) *rig {
	return rigOn(newFixture(t), cfg)
}

// again is a second, empty rig on the same database: a test holds the
// database lock once, so it cannot call newRig twice.
func (r *rig) again(cfg notify.Config) *rig { r.f.reset(); return rigOn(r.f, cfg) }

func rigOn(f *fixture, cfg notify.Config) *rig {
	r := &rig{f: f, clk: &clock{t: T0.Add(-20 * day)}, send: &fakeSender{}, bal: &fakeBal{minor: 10_000_000_000}, logs: &bytes.Buffer{}}
	r.sw = r.sweeper(cfg, r.send)
	return r
}

func (r *rig) sweeper(cfg notify.Config, s notify.Sender) *notify.Sweeper {
	if cfg.BotUsername == "" {
		cfg.BotUsername = "creatorbot"
	}
	cfg.Pace = time.Microsecond
	log := slog.New(slog.NewTextHandler(safeBuf{mu: &logMu, b: r.logs}, &slog.HandlerOptions{Level: slog.LevelDebug}))
	sw, err := notify.New(notify.PG{Pool: r.f.pool}, s, r.bal, r.clk.now, cfg, log)
	if err != nil {
		r.f.t.Fatal(err)
	}
	return sw
}

func (r *rig) sweep() notify.Result {
	r.f.t.Helper()
	res, err := r.sw.Sweep(context.Background())
	if err != nil {
		r.f.t.Fatal(err)
	}
	return res
}

func (r *rig) at(t time.Time) { r.clk.set(t) }

var basic = inst{id: "inst:pur_a1", user: "user:42", title: "فروشگاه <من>", username: "shop_bot", renewable: true, graceDays: 3}

func withExpiry(i inst) inst { i.expires = T0; return i }

// ── tests ──────────────────────────────────────────────────────────────────

func TestEachPointFiresOnceAcrossTheWholeTerm(t *testing.T) {
	r := newRig(t, notify.Config{})
	r.f.add(withExpiry(basic))
	steps := []struct {
		at   time.Time
		want int // messages sent in total after this pass (twice)
		kind string
	}{
		{T0.Add(-8 * day), 0, ""},
		{T0.Add(-6*day - time.Hour), 1, "d7"},
		{T0.Add(-5 * day), 1, ""},
		{T0.Add(-2*day - time.Hour), 2, "d3"},
		{T0.Add(-12 * time.Hour), 3, "d1"},
		{T0.Add(time.Hour), 4, "grace"},
		{T0.Add(2 * day), 4, ""},
		{T0.Add(3*day + time.Hour), 5, "stopped"},
	}
	for _, s := range steps {
		r.at(s.at)
		r.sweep()
		r.sweep() // a second pass must find nothing new
		if got := r.send.count(); got != s.want {
			t.Fatalf("at %v: %d messages, want %d (%v)", s.at, got, s.want, r.f.notices(basic.id))
		}
	}
	got := strings.Join(r.f.notices(basic.id), ",")
	for _, k := range []string{"d7:sent", "d3:sent", "d1:sent", "grace:sent", "stopped:sent"} {
		if !strings.Contains(got, k) {
			t.Errorf("missing %s in %s", k, got)
		}
	}
	if n := r.send.sent[0].chat; n != 42 {
		t.Fatalf("sent to chat %d", n)
	}
}

func TestMessageWordsAreEscapedAndHaveTheDateAndButton(t *testing.T) {
	r := newRig(t, notify.Config{})
	r.f.add(withExpiry(basic))
	r.at(T0.Add(-6*day - time.Hour))
	r.sweep()
	m := r.send.sent[0]
	for _, w := range []string{"«فروشگاه &lt;من&gt;»", "@shop_bot", "29 آبان 1405", "7 روز دیگر"} {
		if !strings.Contains(m.text, w) {
			t.Errorf("text lacks %q:\n%s", w, m.text)
		}
	}
	if m.kb == nil || m.kb.InlineKeyboard[0][0].URL != "https://t.me/creatorbot?start=bot_pur_a1" {
		t.Fatalf("button: %+v", m.kb)
	}
}

func TestNoButtonWithoutTheBotUsername(t *testing.T) {
	r := newRig(t, notify.Config{})
	r.sw = func() *notify.Sweeper {
		sw, _ := notify.New(notify.PG{Pool: r.f.pool}, r.send, nil, r.clk.now, notify.Config{Pace: time.Microsecond}, nil)
		return sw
	}()
	r.f.add(withExpiry(basic))
	r.at(T0.Add(-time.Hour))
	r.sweep()
	if r.send.count() != 1 || r.send.sent[0].kb != nil {
		t.Fatalf("%+v", r.send.sent)
	}
}

func TestCatchUpSendsOnlyTheNearestPoint(t *testing.T) {
	r := newRig(t, notify.Config{})
	r.f.add(withExpiry(basic))
	r.at(T0.Add(-2 * time.Hour)) // down since before the 7-day point
	r.sweep()
	r.sweep()
	if r.send.count() != 1 || !strings.Contains(r.send.sent[0].text, "کمتر از یک روز") {
		t.Fatalf("%d messages: %+v", r.send.count(), r.send.sent)
	}
	if n := r.f.notices(basic.id); len(n) != 1 || n[0] != "d1:sent" {
		t.Fatalf("%v", n)
	}
	// Then, long after, the grace point is still sent once.
	r.at(T0.Add(time.Hour))
	r.sweep()
	if r.send.count() != 2 {
		t.Fatal("grace notice missing")
	}
	// Downtime across the whole grace: only "stopped".
	r2 := r.again(notify.Config{})
	other := withExpiry(basic)
	other.id, other.user = "inst:pur_b2", "user:43"
	r2.f.add(other)
	r2.at(T0.Add(10 * day))
	r2.sweep()
	if r2.send.count() != 1 || !strings.Contains(r2.send.sent[0].text, "متوقف شد") {
		t.Fatalf("%+v", r2.send.sent)
	}
}

func TestARenewalGivesTheNextTermItsOwnNotices(t *testing.T) {
	r := newRig(t, notify.Config{})
	r.f.add(withExpiry(basic))
	r.at(T0.Add(-12 * time.Hour))
	r.sweep()
	if r.send.count() != 1 {
		t.Fatal("d1 missing")
	}
	// Renewed: one more term.
	r.f.exec(`update subscriptions set expires_at = expires_at + interval '30 days', grace_until = grace_until + interval '30 days', renewals = 1 where id = 'sub_inst:pur_a1'`)
	r.at(T0.Add(25*day + time.Hour)) // 4 days before the new end... -> d7 window (30d term)
	r.sweep()
	r.sweep()
	if r.send.count() != 2 || !strings.Contains(r.send.sent[1].text, "5 روز دیگر") {
		t.Fatalf("%+v", r.send.sent)
	}
	if n := r.f.notices(basic.id); len(n) != 2 {
		t.Fatalf("%v", n)
	}
	// The new term's own d1 comes, and the old term's is not sent again.
	r.at(T0.Add(29*day + time.Hour))
	r.sweep()
	r.sweep()
	if r.send.count() != 3 || len(r.f.notices(basic.id)) != 3 {
		t.Fatalf("count %d: %v", r.send.count(), r.f.notices(basic.id))
	}
}

func TestShortTermsSkipPointsLongerThanTheTerm(t *testing.T) {
	r := newRig(t, notify.Config{})
	short := withExpiry(basic)
	short.id, short.term = "inst:pur_c3", 3
	r.f.add(short)
	r.at(T0.Add(-5 * day)) // would be d7 on a long plan
	r.sweep()
	if r.send.count() != 0 {
		t.Fatalf("a 3-day term got a notice 5 days out: %+v", r.send.sent)
	}
	r.at(T0.Add(-2 * day))
	r.sweep()
	if r.send.count() != 0 {
		t.Fatal("a 3-day term must not get a 3-day notice at its start")
	}
	r.at(T0.Add(-time.Hour))
	r.sweep()
	if r.send.count() != 1 {
		t.Fatal("d1 missing")
	}
}

func TestNoGraceNoticeWhenThereIsNoGrace(t *testing.T) {
	r := newRig(t, notify.Config{})
	i := withExpiry(basic)
	i.graceDays = 0
	r.f.add(i)
	r.at(T0.Add(time.Minute))
	r.sweep()
	if r.send.count() != 1 || !strings.Contains(r.send.sent[0].text, "متوقف شد") {
		t.Fatalf("%+v", r.send.sent)
	}
}

func TestTwoSweepersNeverSendTheSameNoticeTwice(t *testing.T) {
	r := newRig(t, notify.Config{})
	for n := 0; n < 40; n++ {
		i := withExpiry(basic)
		i.id, i.user = fmt.Sprintf("inst:pur_%02d", n), fmt.Sprintf("user:%d", 100+n)
		r.f.add(i)
	}
	r.at(T0.Add(-12 * time.Hour))
	other := &fakeSender{}
	a, b := r.sweeper(notify.Config{}, r.send), r.sweeper(notify.Config{}, other)
	var wg sync.WaitGroup
	for _, sw := range []*notify.Sweeper{a, b, a, b} {
		wg.Add(1)
		go func(sw *notify.Sweeper) {
			defer wg.Done()
			if _, err := sw.Sweep(context.Background()); err != nil {
				t.Error(err)
			}
		}(sw)
	}
	wg.Wait()
	seen := map[int64]int{}
	for _, m := range append(append([]msg{}, r.send.sent...), other.sent...) {
		seen[m.chat]++
	}
	if len(seen) != 40 {
		t.Fatalf("%d of 40 customers were told", len(seen))
	}
	for chat, n := range seen {
		if n != 1 {
			t.Fatalf("chat %d got %d copies", chat, n)
		}
	}
}

func apiErr(code int, d string) error {
	return &tg.APIError{Method: "sendMessage", Code: code, Description: d}
}

func TestTransientFailureIsRetriedPermanentIsNot(t *testing.T) {
	r := newRig(t, notify.Config{})
	r.f.add(withExpiry(basic))
	r.at(T0.Add(-12 * time.Hour))

	for _, e := range []error{apiErr(429, "Too Many Requests"), apiErr(502, "Bad Gateway"), errors.New("network down"), context.DeadlineExceeded} {
		r.send.errs = []error{e}
		res := r.sweep()
		if res.Retry != 1 || r.send.count() != 0 || len(r.f.notices(basic.id)) != 0 {
			t.Fatalf("%v: res=%+v notices=%v", e, res, r.f.notices(basic.id))
		}
	}
	res := r.sweep() // recovered
	if res.Sent != 1 || r.send.count() != 1 {
		t.Fatalf("%+v", res)
	}

	// Permanent: blocked.
	other := withExpiry(basic)
	other.id, other.user = "inst:pur_d4", "user:77"
	r.f.add(other)
	for n, e := range []error{apiErr(403, "Forbidden: bot was blocked by the user"), apiErr(400, "Bad Request: chat not found")} {
		_ = n
		r.f.exec(`delete from instance_notices where instance_id = 'inst:pur_d4'`)
		r.send.errs = []error{e}
		res = r.sweep()
		if res.GaveUp != 1 {
			t.Fatalf("%v: %+v", e, res)
		}
		before := r.send.count()
		r.sweep()
		r.sweep()
		if r.send.count() != before || len(r.send.errs) != 0 {
			t.Fatal("a permanent refusal was retried")
		}
		if got := r.f.notices("inst:pur_d4"); len(got) != 1 || got[0] != "d1:gaveup" {
			t.Fatalf("%v", got)
		}
	}
	if !strings.Contains(r.logs.String(), "not deliverable") {
		t.Fatal("a permanent refusal should be logged")
	}
}

func TestACrashedClaimIsTakenOverOnlyWhenStale(t *testing.T) {
	r := newRig(t, notify.Config{Stale: 15 * time.Minute})
	r.f.add(withExpiry(basic))
	r.at(T0.Add(-12 * time.Hour))
	r.f.exec(`insert into instance_notices (instance_id, kind, expires_at, claimed_at) values ($1, 'd1', $2, $3)`,
		basic.id, T0, r.clk.now().Add(-time.Minute))
	r.sweep()
	if r.send.count() != 0 {
		t.Fatal("a fresh claim by someone else was taken over")
	}
	r.at(r.clk.now().Add(20 * time.Minute))
	r.sweep()
	if r.send.count() != 1 {
		t.Fatal("a stale claim was never recovered")
	}
}

func TestAutoRenewalWordsAndTheBalance(t *testing.T) {
	cfg := notify.Config{AutoRenewActive: true}
	r := newRig(t, cfg)
	r.f.add(withExpiry(basic))
	r.at(T0.Add(-12 * time.Hour))

	// Covered.
	r.sweep()
	txt := r.send.sent[0].text
	if !strings.Contains(txt, "تمدید خودکار روشن است") || !strings.Contains(txt, "2 TON") || strings.Contains(txt, "کم دارید") {
		t.Fatalf("covered:\n%s", txt)
	}

	// Short by 1.5 TON.
	r2 := r.again(cfg)
	r2.f.add(withExpiry(basic))
	r2.at(T0.Add(-12 * time.Hour))
	r2.bal.minor = 500_000_000
	r2.sweep()
	txt = r2.send.sent[0].text
	if !strings.Contains(txt, "1.5 TON کم دارید") || !strings.Contains(txt, "0.5 TON") {
		t.Fatalf("short:\n%s", txt)
	}

	// The balance call fails: the plain notice still goes.
	r3 := r.again(cfg)
	r3.f.add(withExpiry(basic))
	r3.at(T0.Add(-12 * time.Hour))
	r3.bal.err = errors.New("wallet down")
	r3.sweep()
	if r3.send.count() != 1 || strings.Contains(r3.send.sent[0].text, "کم دارید") || !strings.Contains(r3.send.sent[0].text, "تمدید خودکار روشن است") {
		t.Fatalf("%+v", r3.send.sent)
	}

	// Cancelled: says what happens, never promises a renewal.
	r4 := r.again(cfg)
	c := withExpiry(basic)
	r4.f.add(c)
	r4.f.exec(`update subscriptions set cancelled_at = now() where id = 'sub_inst:pur_a1'`)
	r4.at(T0.Add(-12 * time.Hour))
	r4.sweep()
	txt = r4.send.sent[0].text
	if strings.Contains(txt, "از موجودی شما کم می‌شود") || !strings.Contains(txt, "تمدید خودکار خاموش است") || !strings.Contains(txt, "3 روز مهلت") {
		t.Fatalf("cancelled:\n%s", txt)
	}
}

func TestNeverPromisesAutomaticRenewalWhileNothingRenews(t *testing.T) {
	r := newRig(t, notify.Config{}) // AutoRenewActive false: the honest default today
	r.f.add(withExpiry(basic))
	r.at(T0.Add(-12 * time.Hour))
	r.sweep()
	txt := r.send.sent[0].text
	if strings.Contains(txt, "از موجودی شما کم می‌شود") || !strings.Contains(txt, "خودتان") {
		t.Fatalf("%s", txt)
	}
}

func TestFreeAndNonRenewablePlans(t *testing.T) {
	r := newRig(t, notify.Config{AutoRenewActive: true})
	free := withExpiry(basic)
	free.id, free.free, free.user = "inst:pur_f1", true, "user:50"
	nr := withExpiry(basic)
	nr.id, nr.renewable, nr.user = "inst:pur_n1", false, "user:51"
	r.f.add(free)
	r.f.add(nr)
	r.at(T0.Add(-12 * time.Hour))
	r.sweep()
	byChat := map[int64]string{}
	for _, m := range r.send.sent {
		byChat[m.chat] = m.text
	}
	if !strings.Contains(byChat[50], "رایگان") || strings.Contains(byChat[50], "کم دارید") || strings.Contains(byChat[50], "TON") {
		t.Fatalf("free:\n%s", byChat[50])
	}
	if !strings.Contains(byChat[51], "تمدید ندارد") {
		t.Fatalf("non-renewable:\n%s", byChat[51])
	}
	if r.bal.calls != 0 {
		t.Fatal("the wallet was asked for a plan that cannot be renewed with money")
	}
}

// setRemoved marks an instance removed at a chosen time (the touch trigger
// would otherwise stamp the real clock).
func (f *fixture) setRemoved(id string, at time.Time) {
	f.exec(`alter table instances disable trigger instances_touch_updated_at`)
	f.exec(`update instances set desired = 'removed', updated_at = $2 where id = $1`, id, at)
	f.exec(`alter table instances enable trigger instances_touch_updated_at`)
}

func TestRemovedLongAgoIsNotAnnouncedAndTheSweepIsBounded(t *testing.T) {
	r := newRig(t, notify.Config{Batch: 5})
	old := withExpiry(basic)
	old.id, old.user = "inst:pur_old", "user:9"
	r.f.add(old)
	r.f.setRemoved(old.id, T0.Add(-30*day))
	for n := 0; n < 12; n++ {
		i := withExpiry(basic)
		i.id, i.user = fmt.Sprintf("inst:pur_x%02d", n), fmt.Sprintf("user:%d", 200+n)
		r.f.add(i)
	}
	r.at(T0.Add(-12 * time.Hour))
	if res := r.sweep(); res.Sent != 5 {
		t.Fatalf("a pass must send at most Batch: %+v", res)
	}
	r.sweep()
	r.sweep()
	if r.send.count() != 12 {
		t.Fatalf("%d sent", r.send.count())
	}

	// Long past the grace: removed just now is announced, removed long ago is not.
	r.at(T0.Add(20 * day))
	r.f.setRemoved("inst:pur_x00", r.clk.now().Add(-time.Hour))
	for n := 1; n < 12; n++ {
		r.f.setRemoved(fmt.Sprintf("inst:pur_x%02d", n), r.clk.now().Add(-10*day))
	}
	before := r.send.count()
	r.sweep()
	r.sweep()
	if r.send.count() != before+1 || r.send.sent[before].chat != 200 || !strings.Contains(r.send.sent[before].text, "متوقف شد") {
		t.Fatalf("only the recently removed instance is told: %d -> %d", before, r.send.count())
	}
}

// The bot token reaches the Bot API in the URL; nothing in an error, a log
// line or a record may carry it.
func TestTheBotTokenIsNeverLogged(t *testing.T) {
	const botToken = "777:SECRETCREATORBOTTOKENVALUE"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(403)
		_, _ = w.Write([]byte(`{"ok":false,"error_code":403,"description":"Forbidden: bot was blocked by the user"}`))
	}))
	defer srv.Close()
	api, err := tg.New(botToken, tg.WithBase(srv.URL))
	if err != nil {
		t.Fatal(err)
	}
	r := newRig(t, notify.Config{})
	r.sw = r.sweeper(notify.Config{}, notify.TelegramSender(api))
	r.f.add(withExpiry(basic))
	r.at(T0.Add(-12 * time.Hour))
	if res := r.sweep(); res.GaveUp != 1 {
		t.Fatalf("%+v", res)
	}
	// And a dead server (network error path).
	down, _ := tg.New(botToken, tg.WithBase("http://127.0.0.1:1"))
	o := withExpiry(basic)
	o.id, o.user = "inst:pur_z9", "user:61"
	r.f.add(o)
	r.sw = r.sweeper(notify.Config{}, notify.TelegramSender(down))
	if res := r.sweep(); res.Retry != 1 {
		t.Fatalf("%+v", res)
	}
	if strings.Contains(r.logs.String(), "SECRETCREATORBOT") || strings.Contains(r.logs.String(), botToken) {
		t.Fatalf("the bot token is in the logs:\n%s", r.logs.String())
	}
	for _, id := range []string{basic.id, o.id} {
		for _, n := range r.f.notices(id) {
			if strings.Contains(n, "SECRET") {
				t.Fatal("token in the table")
			}
		}
	}
}

// Guide §8: every notice has a bold title that starts with its dot, Persian
// text with Latin digits, and exactly one button.
func TestNoticesFollowTheBotGuide(t *testing.T) {
	r := newRig(t, notify.Config{})
	r.f.add(withExpiry(basic))
	for _, at := range []time.Time{T0.Add(-6*day - time.Hour), T0.Add(-2*day - time.Hour), T0.Add(-12 * time.Hour), T0.Add(time.Hour), T0.Add(3*day + time.Hour)} {
		r.at(at)
		r.sweep()
	}
	if r.send.count() != 5 {
		t.Fatalf("%d messages", r.send.count())
	}
	digits := regexp.MustCompile(`[۰-۹٠-٩]`)
	handle := regexp.MustCompile(`@\w+`)
	for _, m := range r.send.sent {
		if !regexp.MustCompile(`^<b>(🟡|🟠|🔴) [^<]+</b>\n\n`).MatchString(m.text) {
			t.Errorf("title: %q", m.text)
		}
		if digits.MatchString(handle.ReplaceAllString(m.text, "")) {
			t.Errorf("Persian digit in:\n%s", m.text)
		}
		if m.kb == nil || len(m.kb.InlineKeyboard) != 1 || len(m.kb.InlineKeyboard[0]) != 1 {
			t.Errorf("want exactly one button: %+v", m.kb)
		}
	}
}
