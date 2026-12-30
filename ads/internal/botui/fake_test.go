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
	"sync/atomic"
	"testing"
	"time"

	adsv1 "github.com/mrjvadi/platform-contracts/ads/v1"
	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
	moneyv1 "github.com/mrjvadi/platform-contracts/money/v1"
	pbotv1 "github.com/mrjvadi/platform-contracts/pbot/v1"
	walletv1 "github.com/mrjvadi/platform-contracts/wallet/v1"
	"github.com/mrjvadi/platform-sdk-go/botkit"
	"github.com/mrjvadi/platform-sdk-go/botkit/pbot"
	"github.com/mrjvadi/platform-sdk-go/tg"
)

// ── fake Bot API ───────────────────────────────────────────────────────────

type sent struct {
	Method string
	Text   string
	Rich   string // the html of a rich message
	Kb     string // raw reply_markup JSON
	Chat   int64
}

type fakeTG struct {
	mu    sync.Mutex
	queue []tg.Update
	out   []sent
	next  int64
}

func (f *fakeTG) serve(w http.ResponseWriter, r *http.Request) {
	method := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
	body, _ := io.ReadAll(r.Body)
	var p map[string]any
	_ = json.Unmarshal(body, &p)
	switch method {
	case "getMe":
		fmt.Fprint(w, `{"ok":true,"result":{"id":1,"is_bot":true,"first_name":"b","username":"adsbot"}}`)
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
	s := sent{Method: method}
	s.Text, _ = p["text"].(string)
	if rm, ok := p["rich_message"].(map[string]any); ok {
		s.Rich, _ = rm["html"].(string)
	}
	if id, ok := p["callback_query_id"].(string); ok { // "cb<update>-<user>"
		fmt.Sscanf(id[strings.LastIndex(id, "-")+1:], "%d", &s.Chat)
	}
	if rm, ok := p["reply_markup"]; ok {
		raw, _ := json.Marshal(rm)
		s.Kb = string(raw)
	}
	if c, ok := p["chat_id"].(float64); ok {
		s.Chat = int64(c)
	}
	f.mu.Lock()
	f.out = append(f.out, s)
	f.next++
	id := f.next
	f.mu.Unlock()
	fmt.Fprintf(w, `{"ok":true,"result":{"message_id":%d,"chat":{"id":1,"type":"private"}}}`, id)
}

func (f *fakeTG) push(u ...tg.Update) {
	f.mu.Lock()
	f.queue = append(f.queue, u...)
	f.mu.Unlock()
}

// texts returns every message/edit sent so far to chat.
func (f *fakeTG) texts(chat int64) []sent {
	f.mu.Lock()
	defer f.mu.Unlock()
	var o []sent
	for _, s := range f.out {
		if (s.Method == "sendMessage" || s.Method == "sendRichMessage" || s.Method == "editMessageText" || (s.Method == "answerCallbackQuery" && s.Text != "" && s.Text != workingToast)) && s.Chat == chat {
			o = append(o, s)
		}
	}
	return o
}

const workingToast = "در حال ثبت…"

// toasts returns the non-empty answerCallbackQuery texts sent to chat.
func (f *fakeTG) toasts(chat int64) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var o []string
	for _, s := range f.out {
		if s.Method == "answerCallbackQuery" && s.Text != "" && s.Chat == chat {
			o = append(o, s.Text)
		}
	}
	return o
}

// ── fake ads + wallet ──────────────────────────────────────────────────────

type fakeAds struct {
	mu        sync.Mutex
	camps     map[string][]adsv1.Campaign // by user party
	spendable int64
	credit    int64 // CREDIT held; negative = the wallet lists no CREDIT
	asset     string

	createErrs []error // consumed one per call, then success
	fundErr    error
	pauseErr   error
	deleteErr  error

	creates []adsv1.CreateCampaign
	funds   []adsv1.FundCampaign
	pauses  []adsv1.CampaignAction
	deletes []adsv1.CampaignAction
	nextID  int64

	// readiness is what the service answers for a campaign id; rechecks
	// counts the «بررسی دوباره» asks; readyErr makes the service fail.
	readiness map[int64]adsv1.Readiness
	rechecks  int
	readyErr  error
	listErr   error
	reports   map[int64]adsv1.Report // overrides the plain report of a campaign
}

func newAds() *fakeAds {
	return &fakeAds{camps: map[string][]adsv1.Campaign{}, spendable: 10_000_000_000, asset: "TON", nextID: 100}
}

func money(m int64) adsv1.Money { return adsv1.Money{Asset: "TON", Minor: m} }

func (a *fakeAds) put(user string, c adsv1.Campaign) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.camps[user] = append(a.camps[user], c)
}

func (a *fakeAds) get(user string, id int64) *adsv1.Campaign {
	for i := range a.camps[user] {
		if a.camps[user][i].ID == id {
			return &a.camps[user][i]
		}
	}
	return nil
}

func (a *fakeAds) MyCampaigns(_ context.Context, user string) ([]adsv1.Campaign, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.listErr != nil {
		return nil, a.listErr
	}
	return append([]adsv1.Campaign(nil), a.camps[user]...), nil
}

func (a *fakeAds) Create(_ context.Context, r adsv1.CreateCampaign) (adsv1.Campaign, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.creates = append(a.creates, r)
	if len(a.createErrs) > 0 {
		e := a.createErrs[0]
		a.createErrs = a.createErrs[1:]
		if e != nil {
			return adsv1.Campaign{}, e
		}
	}
	for _, c := range a.camps[r.User] { // idempotent per key, as the service is
		if c.Title == r.Title && c.ChatID == r.ChatID {
			return c, nil
		}
	}
	a.nextID++
	c := adsv1.Campaign{ID: a.nextID, Kind: r.Kind, ChatID: r.ChatID, Title: r.Title, JoinURL: r.JoinURL, PricePer100: r.PricePer100, State: adsv1.StatePending, Advertiser: r.User}
	a.camps[r.User] = append(a.camps[r.User], c)
	return c, nil
}

func (a *fakeAds) Fund(_ context.Context, r adsv1.FundCampaign) (adsv1.Campaign, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.funds = append(a.funds, r)
	if a.fundErr != nil {
		return adsv1.Campaign{}, a.fundErr
	}
	c := a.get(r.User, r.ID)
	if c == nil {
		return adsv1.Campaign{}, errorsv1.New(errorsv1.CodeNotFound, "x")
	}
	c.Budget.Minor += r.Amount.Minor
	if c.State == adsv1.StateExhausted {
		c.State = adsv1.StateActive
	}
	return *c, nil
}

func (a *fakeAds) Pause(_ context.Context, r adsv1.CampaignAction) (adsv1.Campaign, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.pauses = append(a.pauses, r)
	if a.pauseErr != nil {
		return adsv1.Campaign{}, a.pauseErr
	}
	c := a.get(r.User, r.ID)
	if c == nil {
		return adsv1.Campaign{}, errorsv1.New(errorsv1.CodeNotFound, "x")
	}
	if c.State == adsv1.StateActive {
		c.State = adsv1.StatePaused
	} else {
		c.State = adsv1.StateActive
	}
	return *c, nil
}

func (a *fakeAds) Delete(_ context.Context, r adsv1.CampaignAction) (adsv1.Campaign, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.deletes = append(a.deletes, r)
	if a.deleteErr != nil {
		return adsv1.Campaign{}, a.deleteErr
	}
	c := a.get(r.User, r.ID)
	if c == nil {
		return adsv1.Campaign{}, errorsv1.New(errorsv1.CodeNotFound, "x")
	}
	c.Refunded.Minor += c.Budget.Minor - c.Spent.Minor - c.Refunded.Minor
	c.State = adsv1.StateDeleted
	return *c, nil
}

func (a *fakeAds) Balance(_ context.Context, _ string) (walletv1.BalanceReply, error) {
	m := moneyv1.MustNew(moneyv1.Asset(a.asset), a.spendable)
	per := []moneyv1.Amount{m}
	if a.credit >= 0 { // the real wallet always lists CREDIT, even at zero
		per = append(per, moneyv1.MustNew(moneyv1.AssetCredit, a.credit))
	}
	return walletv1.BalanceReply{PerAsset: per, Spendable: m, Withdrawable: m}, nil
}

// ── harness ────────────────────────────────────────────────────────────────

type harness struct {
	t    *testing.T
	tg   *fakeTG
	ads  *fakeAds
	pics *fakePhotos
	ui   *UI
	off  atomic.Bool // every switch off, after switchAllOff
	rich atomic.Bool // screens go out in their rich form
	upd  int64
	done int
}

func start(t *testing.T) *harness {
	t.Helper()
	f := &fakeTG{}
	srv := httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(srv.Close)
	cl, err := tg.New("123456:TESTTOKEN", tg.WithBase(srv.URL))
	if err != nil {
		t.Fatal(err)
	}
	ads := newAds()
	pics := &fakePhotos{files: map[string][]byte{}}
	h := &harness{t: t, tg: f, ads: ads, pics: pics}
	sw := pbot.New(pbotv1.Ads, func(context.Context) (pbotv1.ConfigReply, error) {
		out := map[string]bool{}
		for _, k := range pbotv1.Keys(pbotv1.Ads) {
			out[k] = !h.off.Load()
		}
		return pbotv1.ConfigReply{Features: out}, nil
	}, func(int64) {}, nil)
	sw.Refresh(context.Background())
	ui, err := New(ads, Config{Switches: sw, Asset: "TON", WalletBot: "walletbot_bot", CreatorBot: "creatorbot_bot", Chats: fakeChats{}, Photos: pics})
	if err != nil {
		t.Fatal(err)
	}
	bot, err := botkit.New(botkit.Config{
		Name: "adsbot", Client: cl, Router: ui.Router(), ErrTable: ErrTable(), Messages: Messages(),
		Store: botkit.NewMemStore(nil), PollTimeout: time.Second,
		Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	if err != nil {
		t.Fatal(err)
	}
	bot.Sender().Rich = h.rich.Load
	bot.Sender().Arrange = recorder.Arrange
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { _ = bot.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	h.ui = ui
	return h
}

func (h *harness) say(user int64, text string) { h.send(user, &tg.Message{Text: text}) }

func (h *harness) send(user int64, m *tg.Message) {
	h.upd++
	m.MessageID = h.upd
	m.From = &tg.User{ID: user, FirstName: "u"}
	m.Chat = tg.Chat{ID: user, Type: "private"}
	h.tg.push(tg.Update{UpdateID: h.upd, Message: m})
}

func (h *harness) press(user int64, data string) {
	h.upd++
	h.tg.push(tg.Update{UpdateID: h.upd, CallbackQuery: &tg.CallbackQuery{
		ID: fmt.Sprintf("cb%d-%d", h.upd, user), From: tg.User{ID: user}, Data: data,
		Message: &tg.Message{MessageID: 77, Chat: tg.Chat{ID: user, Type: "private"}},
	}})
}

// wait blocks until the user has received n messages in total, then returns the last.
func (h *harness) wait(user int64, n int) sent {
	h.t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if o := h.tg.texts(user); len(o) >= n {
			time.Sleep(30 * time.Millisecond) // let a stray extra message show up
			o = h.tg.texts(user)
			if len(o) != n {
				h.t.Fatalf("expected %d messages, got %d: %v", n, len(o), o)
			}
			return o[n-1]
		}
		time.Sleep(5 * time.Millisecond)
	}
	h.t.Fatalf("user %d: fewer than %d messages: %v", user, n, h.tg.texts(user))
	return sent{}
}

// button finds the callback data of the button whose label contains label.
func button(t *testing.T, s sent, label string) string {
	t.Helper()
	var kb struct {
		Rows [][]struct {
			Text string `json:"text"`
			Data string `json:"callback_data"`
			URL  string `json:"url"`
		} `json:"inline_keyboard"`
	}
	if err := json.Unmarshal([]byte(s.Kb), &kb); err != nil {
		t.Fatalf("no keyboard in %q: %v", s.Text, err)
	}
	for _, r := range kb.Rows {
		for _, b := range r {
			if strings.Contains(b.Text, label) {
				if b.Data != "" {
					return b.Data
				}
				return b.URL
			}
		}
	}
	t.Fatalf("no button %q in %s", label, s.Kb)
	return ""
}

func has(t *testing.T, s sent, parts ...string) {
	t.Helper()
	for _, p := range parts {
		if !strings.Contains(s.Text, p) {
			t.Errorf("message lacks %q:\n%s", p, s.Text)
		}
	}
}

func timeoutErr() error { return errorsv1.New(errorsv1.CodeDeadlineExceeded, "no reply") }

type fakeChats struct{}

func (fakeChats) GetChat(_ context.Context, ref string) (tg.Chat, error) {
	switch ref {
	case "@pubchan":
		return tg.Chat{ID: -100555, Type: "channel", Title: "عمومی", Username: "pubchan"}, nil
	case "@somegroup":
		return tg.Chat{ID: 55, Type: "private", Title: "x"}, nil
	}
	return tg.Chat{}, errorsv1.New(errorsv1.CodeNotFound, "x")
}

func (a *fakeAds) Readiness(_ context.Context, _ string, id int64, recheck bool) (adsv1.Readiness, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if recheck {
		a.rechecks++
	}
	if a.readyErr != nil {
		return adsv1.Readiness{}, a.readyErr
	}
	return a.readiness[id], nil
}

type fakePhotos struct {
	mu    sync.Mutex
	files map[string][]byte
	asked []string
}

func (p *fakePhotos) DownloadFile(_ context.Context, id string, max int64) ([]byte, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.asked = append(p.asked, id)
	b, ok := p.files[id]
	if !ok {
		return nil, errorsv1.New(errorsv1.CodeNotFound, "x")
	}
	if int64(len(b)) > max {
		return nil, tg.ErrFileTooLarge
	}
	return b, nil
}

func (a *fakeAds) CampaignReport(_ context.Context, user string, campaign int64) (adsv1.Report, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if r, ok := a.reports[campaign]; ok {
		return r, nil
	}
	for _, c := range a.camps[user] {
		if c.ID == campaign {
			joined := c.Joined
			return adsv1.Report{ID: "J7K2QXAB", Label: c.Title, State: "running", Joined: &joined}, nil
		}
	}
	return adsv1.Report{}, errorsv1.New(errorsv1.CodeNotFound, "no report")
}

func (a *fakeAds) SharedReport(_ context.Context, id string) (adsv1.Report, error) {
	if id != "J7K2QXAB" {
		return adsv1.Report{}, errorsv1.New(errorsv1.CodeNotFound, "no report")
	}
	joined := 7
	return adsv1.Report{ID: id, Label: "shared <one>", State: "ended", EndReason: adsv1.EndTime, Joined: &joined}, nil
}
