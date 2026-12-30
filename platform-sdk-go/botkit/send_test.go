package botkit

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
	"github.com/mrjvadi/platform-sdk-go/tg"
)

func TestSendUsesHTMLAndSplitsLongText(t *testing.T) {
	f := newFake(t)
	s := &Sender{API: f.cl}
	kb := NewKb().Row(Btn("x", "y"))
	if _, err := s.Send(context.Background(), 1, strings.Repeat("a", 5000), kb); err != nil {
		t.Fatal(err)
	}
	calls := f.called("sendMessage")
	if len(calls) != 2 {
		t.Fatalf("sent %d messages", len(calls))
	}
	for _, c := range calls {
		if c.Params["parse_mode"] != "HTML" {
			t.Errorf("parse_mode %v", c.Params["parse_mode"])
		}
	}
	if calls[0].Params["reply_markup"] != nil || calls[1].Params["reply_markup"] == nil {
		t.Error("keyboard must be on the last piece only")
	}
}

func TestSendHonoursRetryAfter(t *testing.T) {
	f := newFake(t)
	var n int
	var mu sync.Mutex
	f.hook = func(m string, _ map[string]any) (int, string) {
		mu.Lock()
		defer mu.Unlock()
		if m == "sendMessage" {
			n++
			if n == 1 {
				return 429, `{"ok":false,"error_code":429,"description":"Too Many Requests","parameters":{"retry_after":1}}`
			}
		}
		return 0, ""
	}
	s := &Sender{API: f.cl}
	t0 := time.Now()
	if _, err := s.Send(context.Background(), 1, "hi", nil); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(t0); d < 900*time.Millisecond {
		t.Errorf("did not wait retry_after: %v", d)
	}
	if len(f.called("sendMessage")) != 2 {
		t.Error("expected exactly one retry")
	}
}

func TestSendDoesNotWaitForeverOn429(t *testing.T) {
	f := newFake(t)
	f.hook = func(string, map[string]any) (int, string) {
		return 429, `{"ok":false,"error_code":429,"description":"Too Many Requests","parameters":{"retry_after":300}}`
	}
	s := &Sender{API: f.cl}
	t0 := time.Now()
	_, err := s.Send(context.Background(), 1, "hi", nil)
	var ae *tg.APIError
	if !errors.As(err, &ae) || !ae.IsTooManyRequests() || time.Since(t0) > time.Second {
		t.Errorf("err %v after %v", err, time.Since(t0))
	}
}

func TestSendRetryStopsOnContextCancel(t *testing.T) {
	f := newFake(t)
	f.hook = func(string, map[string]any) (int, string) {
		return 429, `{"ok":false,"error_code":429,"description":"x","parameters":{"retry_after":5}}`
	}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	t0 := time.Now()
	if _, err := (&Sender{API: f.cl}).Send(ctx, 1, "hi", nil); err == nil || time.Since(t0) > time.Second {
		t.Errorf("err %v after %v", err, time.Since(t0))
	}
}

func editHook(code int, desc string) func(string, map[string]any) (int, string) {
	return func(m string, _ map[string]any) (int, string) {
		if m == "editMessageText" {
			return code, fmt.Sprintf(`{"ok":false,"error_code":%d,"description":%q}`, code, desc)
		}
		return 0, ""
	}
}

func TestEditOrSendFallbacks(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name      string
		code      int
		desc      string
		wantSend  bool
		wantError bool
	}{
		{"not modified is success, nothing sent", 400, "Bad Request: message is not modified: specified new message content and reply markup are exactly the same", false, false},
		{"deleted message is resent", 400, "Bad Request: message to edit not found", true, false},
		{"too old to edit is resent", 400, "Bad Request: message can't be edited", true, false},
		{"real failure is returned", 500, "Internal", false, true},
		{"blocked is returned", 403, "Forbidden: bot was blocked by the user", false, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newFake(t)
			f.hook = editHook(c.code, c.desc)
			err := (&Sender{API: f.cl}).EditOrSend(ctx, 1, 55, "screen", NewKb().Row(Btn("a", "b")))
			if (err != nil) != c.wantError {
				t.Errorf("err = %v", err)
			}
			if sent := len(f.called("sendMessage")) == 1; sent != c.wantSend {
				t.Errorf("sent = %v", sent)
			}
		})
	}
}

func TestEditOrSendHappyPathAndSendCases(t *testing.T) {
	f := newFake(t)
	s := &Sender{API: f.cl}
	ctx := context.Background()
	if err := s.EditOrSend(ctx, 1, 55, "x", nil); err != nil {
		t.Fatal(err)
	}
	if len(f.called("editMessageText")) != 1 || len(f.called("sendMessage")) != 0 {
		t.Error("should have edited")
	}
	_ = s.EditOrSend(ctx, 1, 0, "x", nil) // no message to edit
	_ = s.EditOrSend(ctx, 1, 55, "x", NewReplyKb().Row(TextBtn("a")))
	_ = s.EditOrSend(ctx, 1, 55, strings.Repeat("a", 5000), nil)
	if n := len(f.called("sendMessage")); n != 4 { // 1 + 1 + 2 pieces
		t.Errorf("sendMessage calls = %d, want 4", n)
	}
}

func TestSendReplyKeyboardAndRemove(t *testing.T) {
	f := newFake(t)
	s := &Sender{API: f.cl}
	ctx := context.Background()
	_, _ = s.Send(ctx, 1, "pick", NewReplyKb().Row(PickUserBtn("who", 1)))
	_, _ = s.Send(ctx, 1, "done", RemoveKb())
	var nilKb *tg.InlineKeyboardMarkup
	_, _ = s.Send(ctx, 1, "plain", nilKb)
	var noRows *Kb = NewKb()
	_, _ = s.Send(ctx, 1, "plain2", noRows)
	c := f.called("sendMessage")
	rm := c[0].Params["reply_markup"].(map[string]any)
	btn := rm["keyboard"].([]any)[0].([]any)[0].(map[string]any)
	if btn["request_users"].(map[string]any)["request_id"].(float64) != 1 {
		t.Errorf("%v", btn)
	}
	if c[1].Params["reply_markup"].(map[string]any)["remove_keyboard"] != true {
		t.Error("remove_keyboard missing")
	}
	if c[2].Params["reply_markup"] != nil || c[3].Params["reply_markup"] != nil {
		t.Error("nil markups must send no reply_markup")
	}
}

func TestHumanize(t *testing.T) {
	table := ErrTable{
		"insufficient_funds":                  "موجودی کافی نیست.",
		string(errorsv1.CodePermissionDenied): "دسترسی ندارید.",
		"":                                    "خطای عمومی.",
	}
	byReason := errorsv1.New(errorsv1.CodeFailedPrecondition, "balance 3 < 5 for acct 77").WithReason("insufficient_funds")
	byCode := errorsv1.New(errorsv1.CodePermissionDenied, "internal stack info")
	other := errors.New("dial tcp 10.0.0.5: refused")

	var logged strings.Builder
	log := newBufLogger(&logged)
	for _, c := range []struct {
		err  error
		want string
	}{{byReason, "موجودی کافی نیست."}, {byCode, "دسترسی ندارید."}, {other, "خطای عمومی."}} {
		text, id := Humanize(log, table, c.err)
		if !strings.HasPrefix(text, c.want) {
			t.Errorf("text %q, want prefix %q", text, c.want)
		}
		if !strings.Contains(text, id) || len(id) != 8 {
			t.Errorf("id %q not shown in %q", id, text)
		}
		for _, leak := range []string{"balance 3", "acct 77", "stack info", "10.0.0.5"} {
			if strings.Contains(text, leak) {
				t.Errorf("internal text %q leaked to the user", leak)
			}
		}
		if !strings.Contains(logged.String(), id) {
			t.Errorf("id %s not in the log", id)
		}
	}
	if !strings.Contains(logged.String(), "balance 3") {
		t.Error("the detail must be logged")
	}
	if text, _ := Humanize(nil, nil, other); !strings.HasPrefix(text, DefaultInternal) {
		t.Errorf("no table: %q", text)
	}
}

func TestLimiter(t *testing.T) {
	l := NewLimiter(1, 2)
	now := time.Unix(0, 0)
	l.now = func() time.Time { return now }
	if !l.Allow(1) || !l.Allow(1) || l.Allow(1) {
		t.Error("burst of 2 then deny")
	}
	if !l.Allow(2) {
		t.Error("another user has their own bucket")
	}
	now = now.Add(1500 * time.Millisecond)
	if !l.Allow(1) || l.Allow(1) {
		t.Error("refill is 1/s")
	}
	now = now.Add(time.Hour)
	l.Allow(3)
	if len(l.m) != 1 {
		t.Errorf("idle buckets not swept: %d", len(l.m))
	}
	if !(*Limiter)(nil).Allow(1) || !NewLimiter(0, 0).Allow(1) {
		t.Error("nil / disabled limiter allows")
	}
}

func TestHealth(t *testing.T) {
	bad := errors.New("nats down: secret")
	ok := httptest.NewRecorder()
	HealthHandler(func(context.Context) error { return nil }).ServeHTTP(ok, httptest.NewRequest("GET", "/healthz", nil))
	if ok.Code != 200 || ok.Body.String() != "ok" {
		t.Errorf("%d %q", ok.Code, ok.Body.String())
	}
	down := httptest.NewRecorder()
	HealthHandler(func(context.Context) error { return bad }).ServeHTTP(down, httptest.NewRequest("GET", "/healthz", nil))
	if down.Code != http.StatusServiceUnavailable || strings.Contains(down.Body.String(), "secret") {
		t.Errorf("%d %q", down.Code, down.Body.String())
	}
}

func TestServeHealthStopsOnCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- ServeHealth(ctx, "127.0.0.1:0") }()
	time.Sleep(50 * time.Millisecond)
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Error(err)
		}
	case <-time.After(5 * time.Second):
		t.Error("did not stop")
	}
}
