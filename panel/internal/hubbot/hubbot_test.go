package hubbot

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mrjvadi/platform-sdk-go/tg"

	"github.com/mrjvadi/panel/internal/loginlink"
)

type fakeAPI struct {
	mu      sync.Mutex
	pending []map[string]any
	sent    []map[string]any
	served  bool
}

func (f *fakeAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	w.Header().Set("Content-Type", "application/json")
	switch {
	case strings.HasSuffix(r.URL.Path, "/getUpdates"):
		f.mu.Lock()
		out := f.pending
		f.pending = nil
		f.mu.Unlock()
		if out == nil {
			time.Sleep(20 * time.Millisecond)
			out = []map[string]any{}
		}
		json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": out})
	case strings.HasSuffix(r.URL.Path, "/sendMessage"):
		var m map[string]any
		json.Unmarshal(body, &m)
		f.mu.Lock()
		f.sent = append(f.sent, m)
		f.mu.Unlock()
		w.Write([]byte(`{"ok":true,"result":{"message_id":1,"chat":{"id":1,"type":"private"}}}`))
	default:
		w.Write([]byte(`{"ok":true,"result":{}}`))
	}
}

func upd(id int, chatType string, uid int64, text string) map[string]any {
	return map[string]any{"update_id": id, "message": map[string]any{
		"message_id": id, "text": text,
		"from": map[string]any{"id": uid, "first_name": "x"},
		"chat": map[string]any{"id": uid, "type": chatType},
	}}
}

func run(t *testing.T, ups ...map[string]any) (*fakeAPI, *loginlink.Service) {
	t.Helper()
	f := &fakeAPI{pending: ups}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	bot, err := tg.New("1:abc", tg.WithBase(srv.URL))
	if err != nil {
		t.Fatal(err)
	}
	links, _ := loginlink.New([]byte(strings.Repeat("s", 32)), 0, 0, nil)
	p := &Poller{Bot: bot, Links: links, PublicURL: "https://panel.example", Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Wait: time.Second, Backoff: 10 * time.Millisecond}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { p.Run(ctx); close(done) }()
	time.Sleep(300 * time.Millisecond)
	cancel()
	<-done
	return f, links
}

func button(t *testing.T, m map[string]any) string {
	t.Helper()
	rm := m["reply_markup"].(map[string]any)["inline_keyboard"].([]any)[0].([]any)[0].(map[string]any)
	if rm["text"] != "ورود به پنل" {
		t.Fatalf("button text %v", rm["text"])
	}
	return rm["url"].(string)
}

func TestStartLoginAndLoginCommand(t *testing.T) {
	f, links := run(t, upd(1, "private", 555, "/start login"), upd(2, "private", 555, "/login@hubbot"))
	if len(f.sent) != 2 {
		t.Fatalf("sent %d", len(f.sent))
	}
	for _, m := range f.sent {
		if m["chat_id"].(float64) != 555 {
			t.Fatalf("chat %v", m["chat_id"])
		}
		u, err := url.Parse(button(t, m))
		if err != nil || u.Host != "panel.example" || u.Path != "/auth/link" {
			t.Fatalf("url %v %v", u, err)
		}
		id, err := links.Redeem(u.Query().Get("t"))
		if err != nil || id != 555 {
			t.Fatalf("token: %d %v", id, err)
		}
	}
}

func TestGroupIgnoredAndHelp(t *testing.T) {
	f, _ := run(t, upd(1, "supergroup", 555, "/login"), upd(2, "group", 555, "/start login"), upd(3, "private", 9, "/start"), upd(4, "private", 9, "hello"))
	if len(f.sent) != 1 {
		t.Fatalf("sent %d: %v", len(f.sent), f.sent)
	}
	m := f.sent[0]
	if m["chat_id"].(float64) != 9 || !strings.Contains(m["text"].(string), "/login") || m["reply_markup"] != nil {
		t.Fatalf("help: %v", m)
	}
}

func TestRateLimitedReply(t *testing.T) {
	var ups []map[string]any
	for i := 1; i <= 7; i++ {
		ups = append(ups, upd(i, "private", 5, "/login"))
	}
	f, _ := run(t, ups...)
	withBtn := 0
	for _, m := range f.sent {
		if m["reply_markup"] != nil {
			withBtn++
		}
	}
	if len(f.sent) != 7 || withBtn != 5 {
		t.Fatalf("sent %d, with link %d", len(f.sent), withBtn)
	}
}
