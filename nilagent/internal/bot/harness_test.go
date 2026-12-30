package bot

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mrjvadi/platform-sdk-go/tg"

	"github.com/mrjvadi/nilagent/internal/bank"
	"github.com/mrjvadi/nilagent/internal/lang"
	"github.com/mrjvadi/nilagent/internal/leak"
	"github.com/mrjvadi/nilagent/internal/llm"
	"github.com/mrjvadi/nilagent/internal/search"
	"github.com/mrjvadi/nilagent/internal/settings"
	"github.com/mrjvadi/nilagent/internal/store"
	"github.com/mrjvadi/nilagent/internal/testdb"
	"github.com/mrjvadi/nilagent/internal/tools"
	"github.com/mrjvadi/nilagent/internal/transfer"
	"github.com/mrjvadi/nilagent/internal/webpage"
	"github.com/mrjvadi/platform-sdk-go/netguard"
)

const (
	owner    int64 = 7_000_000_001
	guest    int64 = 7_000_000_002
	group    int64 = -1_007_000_000_003
	botToken       = "77:BOT-TOKEN-SECRET"
	llmKey         = "sk-LLM-KEY-SECRET"
)

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

type world struct {
	t      *testing.T
	bot    *Bot
	tg     *telegram
	model  *model
	bank   *bank.Bank
	store  *store.Store
	web    *httptest.Server
	logs   *syncBuffer
	now    atomic.Int64 // unix seconds
	setMu  sync.Mutex
	set    settings.Settings
	update atomic.Int64
	cdn    *fakeCDN
}

func newWorld(t *testing.T) *world {
	w := &world{t: t, tg: &telegram{refuse: map[string]int{}}, model: &model{}, logs: &syncBuffer{}, set: settings.Default("aiFree")}
	// Most tests read the plain form; the rich one has its own.
	w.set.Features.RichAnswers = false
	// And the model, not the code, answers greetings unless a test says so.
	w.set.Features.LearnedAnswers = false
	// And answers are made for who asks, unless a test is about shared ones.
	w.set.Features.SharedAnswers = false
	w.now.Store(time.Date(2026, 12, 25, 9, 0, 0, 0, time.UTC).Unix())
	now := func() time.Time { return time.Unix(w.now.Load(), 0) }
	tgs, ms := httptest.NewServer(w.tg), httptest.NewServer(w.model)
	w.web = httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, ".zip") {
			_, _ = io.WriteString(rw, "PK\x03\x04 archive")
			return
		}
		rw.Header().Set("Content-Type", "text/html")
		if strings.HasPrefix(r.URL.Path, "/long") {
			_, _ = io.WriteString(rw, longPage())
			return
		}
		_, _ = io.WriteString(rw, "<title>Local page</title><p>"+strings.Repeat("fact ", 80)+"</p>")
	}))
	searx := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(rw).Encode(map[string]any{"results": []any{map[string]any{"title": "Found", "url": w.web.URL + "/page", "content": "x"}}})
	}))
	t.Cleanup(func() { tgs.Close(); ms.Close(); w.web.Close(); searx.Close() })
	st, err := store.Open(context.Background(), testdb.New(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(st.Close)
	w.store = st
	client, err := tg.New(botToken, tg.WithBase(tgs.URL))
	if err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewJSONHandler(w.logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	words, err := lang.New(log)
	if err != nil {
		t.Fatal(err)
	}
	llmc := llm.New(ms.URL, llmKey, 5*time.Second)
	llmc.Pause = time.Millisecond
	guard := &netguard.Guard{Allow: func(a netip.AddrPort) bool { return a.Addr().IsLoopback() }}
	known := &bank.Bank{Store: st, Model: llmc, Now: now, Name: func(context.Context) string { return "aiFree" }}
	box := &tools.Box{Search: search.New(searx.URL), Pages: webpage.NewReader(netguard.NewFetcher(guard, 5*time.Second)), Keep: st, Wishes: st, Leaks: leak.New(botToken, llmKey), Now: now, Zone: time.UTC}
	downloads, err := transfer.NewDownloader(guard, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	downloads.MinFree = 0
	w.cdn = &fakeCDN{}
	links := &transfer.Links{Store: st, CDN: w.cdn, Now: now}
	box.Fetch, box.Links = true, links
	w.bot = New(Config{Hold: time.Hour, Files: downloads, Links: links, TG: client, Store: st, Buttons: seenKeys{recorder}, Model: llmc, Tools: box, Admins: []int64{owner}, Words: words, Bank: known, Leaks: box.Leaks, Now: now, Zone: time.UTC, Log: log,
		Settings: func(context.Context) (settings.Settings, error) { return w.settings(), nil }})
	known.Research = bank.Web{Search: box.Search, Read: box.Pages}
	box.Claims = known
	w.bank = known
	w.bot.me = tg.User{ID: 99, Username: "NilAgent"}
	t.Cleanup(w.bot.lanes.close)
	return w
}

func (w *world) settings() settings.Settings {
	w.setMu.Lock()
	defer w.setMu.Unlock()
	return w.set
}

func (w *world) change(f func(*settings.Settings)) {
	w.setMu.Lock()
	defer w.setMu.Unlock()
	f(&w.set)
}

func privateChat(id int64) tg.Chat { return tg.Chat{ID: id, Type: "private"} }

func (w *world) deliver(u tg.Update) {
	u.UpdateID = w.update.Add(1)
	w.bot.Handle(context.Background(), u)
}

// write delivers a private message and waits for its answer.
func (w *world) write(from int64, text string) {
	w.start(from, text)
	w.bot.Wait()
}

func (w *world) start(from int64, text string) {
	w.deliver(tg.Update{Message: &tg.Message{MessageID: 40, From: &tg.User{ID: from, FirstName: "P"}, Chat: privateChat(from), Text: text}})
}

func (w *world) press(from int64, data string) {
	w.deliver(tg.Update{CallbackQuery: &tg.CallbackQuery{ID: "q", From: tg.User{ID: from}, Data: data,
		Message: &tg.Message{MessageID: 500, Chat: privateChat(from)}}})
	w.bot.Wait()
}

// buttons is the callback data of every button of the last message with any.
func (w *world) buttons() string {
	var out []string
	for _, m := range []string{"sendMessage", "editMessageText"} {
		calls := w.tg.of(m)
		for i := len(calls) - 1; i >= 0; i-- {
			if kb, ok := calls[i].p["reply_markup"]; ok {
				b, _ := json.Marshal(kb)
				out = append(out, string(b))
				break
			}
		}
	}
	return strings.Join(out, " ")
}

func (w *world) runs() []store.Run {
	r, _, err := w.store.Runs(context.Background(), "", 50, 0)
	if err != nil {
		w.t.Fatal(err)
	}
	return r
}
