package botkit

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

	"github.com/mrjvadi/platform-sdk-go/tg"
)

const testToken = "123456:TESTTOKEN"

type call struct {
	Method string
	Params map[string]any
}

// fakeTG is a Bot API: getUpdates serves a queue, everything else is recorded
// and answered by hook (or with a generic ok).
type fakeTG struct {
	t   *testing.T
	srv *httptest.Server
	cl  *tg.Client

	mu      sync.Mutex
	queue   []tg.Update
	calls   []call
	offsets []int64
	hook    func(method string, p map[string]any) (int, string)
	nextMsg int64

	failPolls atomic.Int32
}

func newFake(t *testing.T) *fakeTG {
	f := &fakeTG{t: t}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	cl, err := tg.New(testToken, tg.WithBase(f.srv.URL))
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
		fmt.Fprint(w, `{"ok":true,"result":{"id":1,"is_bot":true,"first_name":"b","username":"testbot"}}`)
		return
	case "getUpdates":
		if f.failPolls.Add(-1) >= 0 {
			w.WriteHeader(500)
			fmt.Fprint(w, "boom")
			return
		}
		f.failPolls.Store(0)
		f.mu.Lock()
		if off, ok := p["offset"].(float64); ok {
			f.offsets = append(f.offsets, int64(off))
		}
		ups := f.queue
		f.queue = nil
		f.mu.Unlock()
		if len(ups) == 0 {
			select {
			case <-time.After(20 * time.Millisecond):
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
	hook := f.hook
	f.mu.Unlock()
	if hook != nil {
		if code, resp := hook(method, p); code != 0 {
			w.WriteHeader(code)
			fmt.Fprint(w, resp)
			return
		}
	}
	fmt.Fprintf(w, `{"ok":true,"result":{"message_id":%d,"chat":{"id":1,"type":"private"}}}`, id)
}

func (f *fakeTG) push(u ...tg.Update) {
	f.mu.Lock()
	f.queue = append(f.queue, u...)
	f.mu.Unlock()
}

func (f *fakeTG) called(method string) []call {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []call
	for _, c := range f.calls {
		if c.Method == method {
			out = append(out, c)
		}
	}
	return out
}

func (f *fakeTG) waitFor(cond func() bool) {
	f.t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	f.t.Fatal("condition not met in time")
}

func msgUpdate(id, chat int64, text string) tg.Update {
	return tg.Update{UpdateID: id, Message: &tg.Message{
		MessageID: id, Text: text,
		From: &tg.User{ID: chat, FirstName: "u"},
		Chat: tg.Chat{ID: chat, Type: "private"},
	}}
}

func cbUpdate(id, chat int64, data string) tg.Update {
	return tg.Update{UpdateID: id, CallbackQuery: &tg.CallbackQuery{
		ID: fmt.Sprintf("cb%d", id), From: tg.User{ID: chat}, Data: data,
		Message: &tg.Message{MessageID: 77, Chat: tg.Chat{ID: chat, Type: "private"}},
	}}
}

func quietLog() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

// start runs a bot until the test ends and returns it with a stop function.
func start(t *testing.T, f *fakeTG, cfg Config) (*Bot, func() time.Duration) {
	t.Helper()
	cfg.Name = "testbot"
	cfg.Client = f.cl
	cfg.Log = quietLog()
	if cfg.PollTimeout == 0 {
		cfg.PollTimeout = time.Second
	}
	b, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- b.Run(ctx) }()
	stopped := false
	stop := func() time.Duration {
		if stopped {
			return 0
		}
		stopped = true
		t0 := time.Now()
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("Run: %v", err)
			}
		case <-time.After(25 * time.Second):
			t.Error("Run did not return")
		}
		return time.Since(t0)
	}
	t.Cleanup(func() { stop() })
	return b, stop
}

type http_unauth struct{}

func (http_unauth) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.WriteHeader(401)
	fmt.Fprint(w, `{"ok":false,"error_code":401,"description":"Unauthorized"}`)
}

func newBufLogger(w io.Writer) *slog.Logger { return slog.New(slog.NewTextHandler(w, nil)) }
