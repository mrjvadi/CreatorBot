package botui

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
	moneyv1 "github.com/mrjvadi/platform-contracts/money/v1"
	pbotv1 "github.com/mrjvadi/platform-contracts/pbot/v1"
	walletv1 "github.com/mrjvadi/platform-contracts/wallet/v1"
	"github.com/mrjvadi/platform-sdk-go/botkit"
	"github.com/mrjvadi/platform-sdk-go/botkit/pbot"
	"github.com/mrjvadi/platform-sdk-go/redisx"
	"github.com/mrjvadi/platform-sdk-go/tg"
)

const (
	botTok     = "999:CREATORBOTTOKEN"
	rentedTok  = "123456789:AAFakeRentedBotTokenValue_0123456789abc"
	alice      = int64(1001)
	mallory    = int64(2002)
	anInstance = "inst:pur_aaaaaaaaaaaaaaaaaaaaaaaa"
)

// ── fake Bot API ───────────────────────────────────────────────────────────

type call struct {
	Method string
	P      map[string]any
}

type fakeTG struct {
	t       *testing.T
	srv     *httptest.Server
	cl      *tg.Client
	mu      sync.Mutex
	queue   []tg.Update
	calls   []call
	nextMsg int64
	delFail bool
}

func newFakeTG(t *testing.T) *fakeTG {
	f := &fakeTG{t: t, nextMsg: 500}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	cl, err := tg.New(botTok, tg.WithBase(f.srv.URL))
	if err != nil {
		t.Fatal(err)
	}
	f.cl = cl
	return f
}

func (f *fakeTG) serve(w http.ResponseWriter, r *http.Request) {
	method := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
	body, _ := io.ReadAll(r.Body)
	var p map[string]any
	_ = json.Unmarshal(body, &p)
	switch method {
	case "getMe":
		fmt.Fprint(w, `{"ok":true,"result":{"id":999,"is_bot":true,"first_name":"creator","username":"creatorbot"}}`)
		return
	case "getUpdates":
		f.mu.Lock()
		ups := f.queue
		f.queue = nil
		f.mu.Unlock()
		if len(ups) == 0 {
			select {
			case <-time.After(15 * time.Millisecond):
			case <-r.Context().Done():
			}
		}
		b, _ := json.Marshal(ups)
		if ups == nil {
			b = []byte("[]")
		}
		fmt.Fprintf(w, `{"ok":true,"result":%s}`, b)
		return
	}
	f.mu.Lock()
	f.calls = append(f.calls, call{method, p})
	f.nextMsg++
	id := f.nextMsg
	fail := method == "deleteMessage" && f.delFail
	f.mu.Unlock()
	if fail {
		w.WriteHeader(400)
		fmt.Fprint(w, `{"ok":false,"error_code":400,"description":"message can't be deleted"}`)
		return
	}
	if method == "deleteMessage" || method == "answerCallbackQuery" {
		fmt.Fprint(w, `{"ok":true,"result":true}`)
		return
	}
	fmt.Fprintf(w, `{"ok":true,"result":{"message_id":%d,"chat":{"id":1,"type":"private"}}}`, id)
}

func (f *fakeTG) push(u tg.Update) {
	f.mu.Lock()
	f.queue = append(f.queue, u)
	f.mu.Unlock()
}

func (f *fakeTG) count() int { f.mu.Lock(); defer f.mu.Unlock(); return len(f.calls) }

func (f *fakeTG) all() []call {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]call(nil), f.calls...)
}

func (f *fakeTG) of(method string) []call {
	var out []call
	for _, c := range f.all() {
		if c.Method == method {
			out = append(out, c)
		}
	}
	return out
}

// shown is the text of the latest screen (send or edit).
func (f *fakeTG) shown() (string, []button) {
	cs := f.all()
	for i := len(cs) - 1; i >= 0; i-- {
		if cs[i].Method == "sendMessage" || cs[i].Method == "editMessageText" {
			txt, _ := cs[i].P["text"].(string)
			return txt, buttonsOf(cs[i].P)
		}
	}
	return "", nil
}

type button struct{ Text, Data, URL string }

func buttonsOf(p map[string]any) []button {
	var out []button
	rm, _ := p["reply_markup"].(map[string]any)
	rows, _ := rm["inline_keyboard"].([]any)
	for _, r := range rows {
		for _, b := range r.([]any) {
			m := b.(map[string]any)
			s := func(k string) string { v, _ := m[k].(string); return v }
			out = append(out, button{s("text"), s("callback_data"), s("url")})
		}
	}
	return out
}

func findBtn(bs []button, sub string) (button, bool) {
	for _, b := range bs {
		if strings.Contains(b.Text, sub) {
			return b, true
		}
	}
	return button{}, false
}

// ── fake backend ───────────────────────────────────────────────────────────

type fakeBE struct {
	mu        sync.Mutex
	cat       creatorv1.Catalog
	insts     map[string]creatorv1.Instance // owner in .User
	purchases map[string]creatorv1.Purchase // by "user|key"
	order     []string
	bal       map[string]walletv1.BalanceReply
	seen      []string // "<subject> <user>" of every call
	reqs      []creatorv1.PurchaseRequest
	renewReqs []creatorv1.RenewRequest
	// hooks
	purchaseErr []error // consumed one per call, before doing anything
	newState    string  // state a new purchase starts in
	failure     string
}

func ton(n int64) walletv1.BalanceReply {
	a := moneyv1.MustNew(moneyv1.AssetTON, n)
	return walletv1.BalanceReply{PerAsset: []moneyv1.Amount{a}, Spendable: a, Withdrawable: a}
}

func newFakeBE() *fakeBE {
	return &fakeBE{
		cat: creatorv1.Catalog{Products: []creatorv1.Product{{
			ID: "prod1", Slug: "uploader", Title: "ربات آپلودر", Description: "فایل بفروش & <b>کد</b>",
			Plans: []creatorv1.Plan{
				{ID: "plan-basic", Title: "ماهانه", Price: creatorv1.Money{Asset: "TON", Minor: 2_000_000_000}, TermDays: 30, Renewable: true, GraceDays: 3, MaxDomains: 2},
				{ID: "plan-free", Title: "رایگان", Free: true, TermDays: 30, PlatformSlots: 1},
			}}}},
		insts:     map[string]creatorv1.Instance{},
		purchases: map[string]creatorv1.Purchase{},
		bal:       map[string]walletv1.BalanceReply{UserRef(alice): ton(5_000_000_000), UserRef(mallory): ton(5_000_000_000)},
		newState:  "provisioning",
	}
}

func (b *fakeBE) note(s string, user string) { b.seen = append(b.seen, s+" "+user) }

func (b *fakeBE) Catalog(context.Context) (creatorv1.Catalog, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.cat, nil
}

func (b *fakeBE) Purchase(_ context.Context, r creatorv1.PurchaseRequest) (creatorv1.Purchase, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.note("purchase", r.User)
	b.reqs = append(b.reqs, r)
	if len(b.purchaseErr) > 0 {
		e := b.purchaseErr[0]
		b.purchaseErr = b.purchaseErr[1:]
		if e != nil {
			return creatorv1.Purchase{}, e
		}
	}
	k := r.User + "|" + r.Key
	if p, ok := b.purchases[k]; ok {
		return p, nil
	}
	var plan creatorv1.Plan
	for _, pl := range b.cat.Products[0].Plans {
		if pl.ID == r.Plan {
			plan = pl
		}
	}
	if plan.ID == "" {
		return creatorv1.Purchase{}, errorsv1.New(errorsv1.CodeNotFound, "x").WithReason("not_for_sale")
	}
	p := creatorv1.Purchase{ID: fmt.Sprintf("pur_%024d", len(b.purchases)+1), Kind: "new", User: r.User, Plan: plan.ID, PlanTitle: plan.Title,
		ProductTitle: "ربات آپلودر", Price: plan.Price, Free: plan.Free, CreatedAt: testNow.Add(-time.Hour), State: b.newState, Failure: b.failure, Title: r.Title, Username: r.Username}
	b.purchases[k] = p
	b.order = append(b.order, k)
	return p, nil
}

func (b *fakeBE) setState(id, state, inst string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for k, p := range b.purchases {
		if p.ID == id {
			p.State, p.Instance = state, inst
			b.purchases[k] = p
		}
	}
}

func (b *fakeBE) Purchases(_ context.Context, user string) (creatorv1.PurchaseList, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.note("purchases", user)
	out := creatorv1.PurchaseList{Items: []creatorv1.Purchase{}}
	for _, k := range b.order {
		if p := b.purchases[k]; p.User == user {
			out.Items = append(out.Items, p)
		}
	}
	out.Total = len(out.Items)
	return out, nil
}

func (b *fakeBE) Instances(_ context.Context, user string) (creatorv1.InstanceList, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.note("instances", user)
	out := creatorv1.InstanceList{Items: []creatorv1.Instance{}}
	for _, i := range b.insts {
		if i.User == user {
			out.Items = append(out.Items, i)
		}
	}
	out.Total = len(out.Items)
	return out, nil
}

// owned is the daemon's rule (creator/internal/api owned()): not yours looks
// exactly like not there.
func (b *fakeBE) owned(id, user string) (creatorv1.Instance, error) {
	i, ok := b.insts[id]
	if !ok || (user != "" && i.User != user) {
		return creatorv1.Instance{}, errorsv1.New(errorsv1.CodeNotFound, "instance: not found")
	}
	return i, nil
}

func (b *fakeBE) Instance(_ context.Context, id, user string) (creatorv1.Instance, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.note("instance", user)
	return b.owned(id, user)
}

func (b *fakeBE) Renew(_ context.Context, r creatorv1.RenewRequest) (creatorv1.Purchase, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.note("renew", r.User)
	b.renewReqs = append(b.renewReqs, r)
	if len(b.purchaseErr) > 0 {
		e := b.purchaseErr[0]
		b.purchaseErr = b.purchaseErr[1:]
		if e != nil {
			return creatorv1.Purchase{}, e
		}
	}
	i, err := b.owned(r.Instance, r.User)
	if err != nil {
		return creatorv1.Purchase{}, err
	}
	k := r.User + "|" + r.Key
	if p, ok := b.purchases[k]; ok {
		return p, nil
	}
	p := creatorv1.Purchase{ID: fmt.Sprintf("ren_%024d", len(b.purchases)+1), Kind: "renewal", User: r.User, Instance: i.ID,
		PlanTitle: i.PlanTitle, ProductTitle: i.ProductTitle, Price: i.Price, State: "completed", Username: i.Username}
	b.purchases[k] = p
	b.order = append(b.order, k)
	return p, nil
}

func (b *fakeBE) RenewalCancel(_ context.Context, user, id string) (creatorv1.Instance, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.note("renewal.cancel", user)
	i, err := b.owned(id, user)
	if err != nil {
		return i, err
	}
	i.Cancelled = true
	b.insts[id] = i
	return i, nil
}

func (b *fakeBE) RenewalResume(_ context.Context, user, id string) (creatorv1.Instance, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.note("renewal.resume", user)
	i, err := b.owned(id, user)
	if err != nil {
		return i, err
	}
	i.Cancelled = false
	b.insts[id] = i
	return i, nil
}

func (b *fakeBE) Balance(_ context.Context, user string) (walletv1.BalanceReply, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.bal[user], nil
}

func (b *fakeBE) purchaseCount() int { b.mu.Lock(); defer b.mu.Unlock(); return len(b.purchases) }

type fakeChecker struct {
	title string
	mu    sync.Mutex
	calls int
	err   error
}

func (f *fakeChecker) Check(_ context.Context, token string) (BotInfo, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	if f.err != nil {
		return BotInfo{}, f.err
	}
	if token != rentedTok {
		return BotInfo{}, ErrBadToken
	}
	if f.title != "" {
		return BotInfo{ID: 123456789, Username: "myfiles_bot", Title: f.title}, nil
	}
	return BotInfo{ID: 123456789, Username: "myfiles_bot", Title: "My <Files>"}, nil
}

// spyStore remembers every value ever written, to prove what never was.
type spyStore struct {
	botkit.Store
	mu     sync.Mutex
	writes []string
}

func (s *spyStore) Set(ctx context.Context, k string, v []byte, ttl time.Duration) error {
	s.mu.Lock()
	s.writes = append(s.writes, k+"="+string(v))
	s.mu.Unlock()
	return s.Store.Set(ctx, k, v, ttl)
}

// ── harness ────────────────────────────────────────────────────────────────

type harness struct {
	settled int         // calls the bot had made when it was last quiet
	off     atomic.Bool // every switch off, after Refresh
	t       *testing.T
	tg      *fakeTG
	be      *fakeBE
	chk     *fakeChecker
	store   *spyStore
	clock   *clock
	logs    *bytes.Buffer
	ui      *UI
	bot     *botkit.Bot
	upd     int64
}

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time      { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *clock) add(d time.Duration) { c.mu.Lock(); c.t = c.t.Add(d); c.mu.Unlock() }

type lockedBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuf) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

var testNow = time.Date(2026, 11, 6, 12, 0, 0, 0, time.UTC)

func newHarness(t *testing.T) *harness {
	t.Helper()
	return newHarnessWithPanelAuth(t, nil)
}

func newHarnessWithPanelAuth(t *testing.T, auth *redisx.Client) *harness {
	t.Helper()
	h := &harness{t: t, tg: newFakeTG(t), be: newFakeBE(), chk: &fakeChecker{}, clock: &clock{t: testNow}}
	h.store = &spyStore{Store: botkit.NewMemStore(h.clock.now)}
	lb := &lockedBuf{}
	h.logs = &lb.b
	log := slog.New(slog.NewTextHandler(lb, &slog.HandlerOptions{Level: slog.LevelDebug}))
	sw := pbot.New(pbotv1.Creator, func(context.Context) (pbotv1.ConfigReply, error) {
		out := map[string]bool{}
		for _, k := range pbotv1.Keys(pbotv1.Creator) {
			out[k] = !h.off.Load()
		}
		return pbotv1.ConfigReply{Features: out}, nil
	}, func(int64) {}, nil)
	sw.Refresh(context.Background())
	var err error
	h.ui, err = New(Config{Switches: sw, Backend: h.be, Tokens: h.chk, SealSecret: "master-secret", PanelURL: "https://panel.example", PanelAuth: auth,
		WalletBot: "walletbot", AdsBot: "adsbot", Now: h.clock.now})
	if err != nil {
		t.Fatal(err)
	}
	h.bot, err = botkit.New(botkit.Config{Name: "creatorbot", Client: h.tg.cl, Router: h.ui.Router(), Log: log, Store: h.store,
		TokenTTL: 5 * time.Minute, StateTTL: 15 * time.Minute, ErrTable: h.ui.ErrTable(), Messages: h.ui.Messages(), PollTimeout: time.Second,
		Sender: botkit.Sender{Arrange: recorder.Arrange}})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { _ = h.bot.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	t.Cleanup(func() {
		lb.mu.Lock()
		defer lb.mu.Unlock()
		if strings.Contains(lb.b.String(), rentedTok) {
			t.Errorf("the rented bot token appears in a log line")
		}
	})
	return h
}

// settle waits until the bot is quiet. Until it has said anything since the
// last settle it gets longer: on a busy machine a slow handler looks quiet too.
func (h *harness) settle() {
	h.t.Helper()
	defer func() { h.settled = h.tg.count() }()
	deadline := time.Now().Add(5 * time.Second)
	last, since := -1, time.Now()
	for time.Now().Before(deadline) {
		n := h.tg.count()
		quiet := time.Second
		if n > h.settled {
			quiet = 120 * time.Millisecond
		}
		h.tg.mu.Lock()
		q := len(h.tg.queue)
		h.tg.mu.Unlock()
		if n != last || q > 0 {
			last, since = n, time.Now()
		} else if time.Since(since) > quiet {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	h.t.Fatal("bot did not settle")
}

func (h *harness) say(user int64, text string) {
	h.upd++
	h.tg.push(tg.Update{UpdateID: h.upd, Message: &tg.Message{MessageID: 9000 + h.upd, Text: text,
		From: &tg.User{ID: user, FirstName: "u"}, Chat: tg.Chat{ID: user, Type: "private"}}})
	h.settle()
}

func (h *harness) press(user int64, data string) {
	h.upd++
	h.tg.push(tg.Update{UpdateID: h.upd, CallbackQuery: &tg.CallbackQuery{ID: fmt.Sprintf("cb%d", h.upd), From: tg.User{ID: user}, Data: data,
		Message: &tg.Message{MessageID: 77, Chat: tg.Chat{ID: user, Type: "private"}}}})
	h.settle()
}

func (h *harness) screen() (string, []button) { return h.tg.shown() }

func (h *harness) mustBtn(sub string) button {
	h.t.Helper()
	_, bs := h.screen()
	b, ok := findBtn(bs, sub)
	if !ok {
		txt, _ := h.screen()
		h.t.Fatalf("no button %q on screen:\n%s\n%+v", sub, txt, bs)
	}
	return b
}

func (h *harness) wantText(sub string) {
	h.t.Helper()
	txt, _ := h.screen()
	if !strings.Contains(txt, sub) {
		h.t.Fatalf("screen lacks %q:\n%s", sub, txt)
	}
}

func (h *harness) alerts() []string {
	var out []string
	for _, c := range h.tg.of("answerCallbackQuery") {
		if s, _ := c.P["text"].(string); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// buyUpToConfirm walks the shop to the confirm screen for plan-basic.
func (h *harness) buyUpToConfirm(user int64) {
	h.t.Helper()
	h.press(user, "bu:plan-basic")
	h.say(user, rentedTok)
}

func (b *fakeBE) RecordStart(context.Context, string, creatorv1.TelegramProfile) error { return nil }
