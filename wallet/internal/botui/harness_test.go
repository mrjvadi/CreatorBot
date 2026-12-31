package botui

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
	moneyv1 "github.com/mrjvadi/platform-contracts/money/v1"
	walletv1 "github.com/mrjvadi/platform-contracts/wallet/v1"
	"github.com/mrjvadi/platform-sdk-go/botkit"
	"github.com/mrjvadi/platform-sdk-go/tg"
)

const testAddr = "UQCD39VS5jcptHL8vMjEXrzGaRcCVYto7HUn4bpAOg8xqEBI"

// ── fake Bot API ───────────────────────────────────────────────────────────

type call struct {
	Method string
	P      map[string]any
}

type fakeTG struct {
	t      *testing.T
	mu     sync.Mutex
	queue  []tg.Update
	calls  []call
	nextID int64
	failTo map[int64]bool // chat ids whose sendMessage fails with 403
	failAs map[int64]int  // chat ids whose sendMessage fails with this HTTP code (400 = chat not found, 500 = server)
	cl     *tg.Client
}

func newFakeTG(t *testing.T) *fakeTG {
	f := &fakeTG{t: t, failTo: map[int64]bool{}, failAs: map[int64]int{}}
	srv := httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(srv.Close)
	cl, err := tg.New("123456:TESTTOKEN", tg.WithBase(srv.URL))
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
		fmt.Fprint(w, `{"ok":true,"result":{"id":1,"is_bot":true,"first_name":"b","username":"walletbot"}}`)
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
	f.nextID++
	id := f.nextID
	failCode := 0
	if method == "sendMessage" {
		if cid, ok := p["chat_id"].(float64); ok {
			if f.failTo[int64(cid)] {
				failCode = 403
			} else if c := f.failAs[int64(cid)]; c != 0 {
				failCode = c
			}
		}
	}
	f.mu.Unlock()
	switch failCode {
	case 0:
	case 400:
		w.WriteHeader(400)
		fmt.Fprint(w, `{"ok":false,"error_code":400,"description":"Bad Request: chat not found"}`)
		return
	case 500:
		w.WriteHeader(500)
		fmt.Fprint(w, `boom`)
		return
	default:
		w.WriteHeader(403)
		fmt.Fprint(w, `{"ok":false,"error_code":403,"description":"Forbidden: bot was blocked by the user"}`)
		return
	}
	fmt.Fprintf(w, `{"ok":true,"result":{"message_id":%d,"chat":{"id":1,"type":"private"}}}`, id)
}

func (f *fakeTG) push(u ...tg.Update) {
	f.mu.Lock()
	f.queue = append(f.queue, u...)
	f.mu.Unlock()
}

// outs are the texts sent or edited, in order, with their chat.
type out struct {
	Chat   int64
	Text   string
	Markup string
	Edit   bool
	Rich   string // the sendRichMessage form, when that is what was sent
}

func (f *fakeTG) outs() []out {
	f.mu.Lock()
	defer f.mu.Unlock()
	var o []out
	for _, c := range f.calls {
		if c.Method != "sendMessage" && c.Method != "editMessageText" && c.Method != "sendRichMessage" {
			continue
		}
		txt, _ := c.P["text"].(string)
		cid, _ := c.P["chat_id"].(float64)
		mk, _ := json.Marshal(c.P["reply_markup"])
		var rich string
		if m, ok := c.P["rich_message"].(map[string]any); ok {
			rich, _ = m["html"].(string)
		}
		o = append(o, out{int64(cid), txt, string(mk), c.Method == "editMessageText", rich})
	}
	return o
}

func (f *fakeTG) waitOuts(n int) []out {
	f.t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if o := f.outs(); len(o) >= n {
			return o
		}
		time.Sleep(3 * time.Millisecond)
	}
	f.t.Fatalf("expected %d outputs, have %d: %+v", n, len(f.outs()), f.outs())
	return nil
}

// ── fake Backend ───────────────────────────────────────────────────────────

type fakeBE struct {
	startErr error
	mu       sync.Mutex

	limits     func(user int64) (walletv1.LimitsReply, error)
	limitCalls []int64
	balance    func(user int64) (walletv1.BalanceReply, error)
	statement  func(user, before int64, limit int) (walletv1.StatementReply, error)
	p2p        func(key string, from, to int64, a moneyv1.Positive) (walletv1.P2PReply, error)
	withdraw   func(key string, user int64, a moneyv1.Positive, addr, memo string) (walletv1.WithdrawReply, error)
	withdrawn  func(user, before int64, limit int) (walletv1.WithdrawalList, error)
	cancel     func(key string, user, id int64) (walletv1.WithdrawReply, error)
	topup      func(user int64, a moneyv1.Positive) (creatorv1.Topup, error)
	topups     func(user int64) (creatorv1.TopupList, error)
	p2pCalls   []p2pCall
	wdCalls    []wdCall
	cancelKeys []string
	topupCalls int

	pending        []walletv1.Notice
	acks           []ack
	noticeClaimErr error
	ackErr         error
}

type ack struct {
	ID      int64
	Outcome string
}

type p2pCall struct {
	Key      string
	From, To int64
	Minor    int64
}
type wdCall struct {
	Key        string
	User       int64
	Minor      int64
	Addr, Memo string
}

func (b *fakeBE) RecordStart(context.Context, int64, creatorv1.TelegramProfile) error {
	return b.startErr
}

func (b *fakeBE) Balance(_ context.Context, u int64) (walletv1.BalanceReply, error) {
	if b.balance != nil {
		return b.balance(u)
	}
	return walletv1.BalanceReply{PerAsset: []moneyv1.Amount{moneyv1.MustNew("TON", 1_500_000_000), moneyv1.MustNew("CREDIT", 2_000_000_000)},
		Withdrawable: moneyv1.MustNew("TON", 1_500_000_000)}, nil
}
func (b *fakeBE) Limits(_ context.Context, u int64) (walletv1.LimitsReply, error) {
	b.mu.Lock()
	b.limitCalls = append(b.limitCalls, u)
	b.mu.Unlock()
	if b.limits != nil {
		return b.limits(u)
	}
	return defaultLimits(u), nil
}

// defaultLimits are the fake wallet's numbers: min 1, fee 0.05, per transfer
// 2, daily 5 with 4 left for anyone who asks with an id.
func defaultLimits(u int64) walletv1.LimitsReply {
	l := walletv1.LimitsReply{WithdrawMin: moneyv1.MustNew("TON", 1e9), WithdrawFee: moneyv1.MustNew("TON", 5e7), WithdrawMaxPending: 1,
		P2PMaxPerTransfer: moneyv1.MustNew("TON", 2e9), P2PDailyCap: moneyv1.MustNew("TON", 5e9)}
	if u > 0 {
		r := moneyv1.MustNew("TON", 4e9)
		l.P2PDailyRemaining = &r
	}
	return l
}

func (b *fakeBE) NoticesClaim(_ context.Context, limit int) (walletv1.NoticesClaimReply, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.noticeClaimErr != nil {
		return walletv1.NoticesClaimReply{}, b.noticeClaimErr
	}
	r := walletv1.NoticesClaimReply{Items: b.pending}
	b.pending = nil
	return r, nil
}

func (b *fakeBE) NoticeAck(_ context.Context, id int64, outcome string) (walletv1.NoticeAckReply, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.acks = append(b.acks, ack{id, outcome})
	return walletv1.NoticeAckReply{ID: id}, b.ackErr
}

func (b *fakeBE) Statement(_ context.Context, u, before int64, l int) (walletv1.StatementReply, error) {
	return b.statement(u, before, l)
}
func (b *fakeBE) P2P(_ context.Context, key string, from, to int64, a moneyv1.Positive) (walletv1.P2PReply, error) {
	b.mu.Lock()
	b.p2pCalls = append(b.p2pCalls, p2pCall{key, from, to, a.Minor()})
	b.mu.Unlock()
	return b.p2p(key, from, to, a)
}
func (b *fakeBE) WithdrawRequest(_ context.Context, key string, u int64, a moneyv1.Positive, addr, memo string) (walletv1.WithdrawReply, error) {
	b.mu.Lock()
	b.wdCalls = append(b.wdCalls, wdCall{key, u, a.Minor(), addr, memo})
	b.mu.Unlock()
	return b.withdraw(key, u, a, addr, memo)
}
func (b *fakeBE) Withdrawals(_ context.Context, u, before int64, l int) (walletv1.WithdrawalList, error) {
	if b.withdrawn == nil {
		return walletv1.WithdrawalList{}, nil
	}
	return b.withdrawn(u, before, l)
}
func (b *fakeBE) WithdrawCancel(_ context.Context, key string, u, id int64) (walletv1.WithdrawReply, error) {
	b.mu.Lock()
	b.cancelKeys = append(b.cancelKeys, key)
	b.mu.Unlock()
	return b.cancel(key, u, id)
}
func (b *fakeBE) Topup(_ context.Context, u int64, a moneyv1.Positive) (creatorv1.Topup, error) {
	b.mu.Lock()
	b.topupCalls++
	b.mu.Unlock()
	return b.topup(u, a)
}
func (b *fakeBE) Topups(_ context.Context, u int64) (creatorv1.TopupList, error) { return b.topups(u) }

func refusal(code errorsv1.Code, reason string) error {
	return errorsv1.New(code, "internal detail do not show").WithReason(reason)
}

// ── running a bot ──────────────────────────────────────────────────────────

type rig struct {
	ui    *UI
	t     *testing.T
	tg    *fakeTG
	be    *fakeBE
	bot   *botkit.Bot
	upd   int64
	marks []mark2
}

// mark2 names the screens from output number at onwards.
type mark2 struct {
	at   int
	name string
}

// name labels the screens the next steps produce, for the review files.
func (r *rig) name(s string) { r.marks = append(r.marks, mark2{len(r.tg.outs()), s}) }

func (r *rig) nameOf(i int) string {
	name := ""
	for _, m := range r.marks {
		if m.at <= i {
			name = m.name
		}
	}
	return name
}

func newRig(t *testing.T, cfg Config, sender ...botkit.Sender) *rig {
	t.Helper()
	f := newFakeTG(t)
	be := &fakeBE{}
	ui := New(be, cfg)
	ui.now = func() time.Time { return time.Date(2026, 11, 6, 13, 0, 0, 0, time.UTC) }
	var send botkit.Sender
	if len(sender) > 0 {
		send = sender[0]
	}
	if recorder != nil {
		send.Arrange = recorder.Arrange
	}
	bot, err := botkit.New(botkit.Config{Sender: send, Name: "walletbot", Client: f.cl, Router: ui.Router(),
		Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Store: botkit.NewMemStore(nil), ErrTable: ErrTable(),
		PollTimeout: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { _ = bot.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	return &rig{t: t, tg: f, be: be, bot: bot, ui: ui}
}

const alice, bob = int64(1001), int64(2002)

func (r *rig) text(user int64, s string) {
	r.upd++
	r.tg.push(tg.Update{UpdateID: r.upd, Message: &tg.Message{MessageID: r.upd, Text: s,
		From: &tg.User{ID: user, FirstName: "علی"}, Chat: tg.Chat{ID: user, Type: "private"}}})
}

func (r *rig) picked(user, picked int64, name string) {
	r.upd++
	r.tg.push(tg.Update{UpdateID: r.upd, Message: &tg.Message{MessageID: r.upd,
		From: &tg.User{ID: user}, Chat: tg.Chat{ID: user, Type: "private"},
		UsersShared: &tg.UsersShared{RequestID: pickRequestID, Users: []tg.SharedUser{{UserID: picked, FirstName: name}}}}})
}

func (r *rig) press(user int64, data string) {
	r.upd++
	r.tg.push(tg.Update{UpdateID: r.upd, CallbackQuery: &tg.CallbackQuery{ID: fmt.Sprintf("cb%d", r.upd),
		From: tg.User{ID: user, FirstName: "علی"}, Data: data,
		Message: &tg.Message{MessageID: 500, Chat: tg.Chat{ID: user, Type: "private"}}}})
}

// step runs fn and waits until the bot produced n more outputs; returns them.
func (r *rig) step(n int, fn func()) []out {
	r.t.Helper()
	before := len(r.tg.outs())
	fn()
	return r.tg.waitOuts(before + n)[before:]
}

// tokenButton returns the callback data of the first button in markup whose
// data starts with prefix.
func tokenButton(t *testing.T, markup, prefix string) string {
	t.Helper()
	var m struct {
		K [][]struct {
			D string `json:"callback_data"`
		} `json:"inline_keyboard"`
	}
	if err := json.Unmarshal([]byte(markup), &m); err != nil {
		t.Fatalf("markup %q: %v", markup, err)
	}
	for _, row := range m.K {
		for _, b := range row {
			if strings.HasPrefix(b.D, prefix) {
				return b.D
			}
		}
	}
	t.Fatalf("no button %q in %s", prefix, markup)
	return ""
}

func has(t *testing.T, s string, parts ...string) {
	t.Helper()
	for _, p := range parts {
		if !strings.Contains(s, p) {
			t.Errorf("missing %q in:\n%s", p, s)
		}
	}
}

func lacks(t *testing.T, s string, parts ...string) {
	t.Helper()
	for _, p := range parts {
		if strings.Contains(s, p) {
			t.Errorf("unexpected %q in:\n%s", p, s)
		}
	}
}

func waitCond(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(3 * time.Millisecond)
	}
	t.Fatal("condition not met")
}

func (f *fakeTG) answers() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var a []string
	for _, c := range f.calls {
		if c.Method == "answerCallbackQuery" {
			s, _ := c.P["text"].(string)
			a = append(a, s)
		}
	}
	return a
}

// stale presses a button that must be refused with the "expired" alert (no
// new message). Earlier presses may still be sending their empty answer, so
// it waits for one more alert carrying the expired text.
func (r *rig) stale(user int64, data string) {
	r.t.Helper()
	count := func() int {
		n := 0
		for _, a := range r.tg.answers() {
			if strings.Contains(a, "منقضی") {
				n++
			}
		}
		return n
	}
	before := count()
	r.press(user, data)
	waitCond(r.t, func() bool { return count() > before })
}
