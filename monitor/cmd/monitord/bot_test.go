package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/mrjvadi/monitor/internal/store"
	"github.com/mrjvadi/monitor/internal/testdb"
)

// TestTheGroupBotReadsTelegramAndAnswers runs the wired bot against a fake
// Telegram: it finds its name, polls, and answers a command.
func TestTheGroupBotReadsTelegramAndAnswers(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	st, err := store.Open(ctx, testdb.New(t).AppDSN)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(st.Close)
	sent := make(chan string, 4)
	update := `[{"update_id":1,"message":{"message_id":2,"text":"/help@watch_bot","from":{"id":42},"chat":{"id":42,"type":"private"}}}]`
	telegram := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		result := "true"
		switch r.URL.Path[strings.LastIndexByte(r.URL.Path, '/')+1:] {
		case "getMe":
			result = `{"id":1,"is_bot":true,"username":"watch_bot"}`
		case "getUpdates":
			result, update = update, "[]"
			time.Sleep(20 * time.Millisecond)
		case "sendMessage":
			var body struct {
				Text string `json:"text"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			sent <- body.Text
			result = `{"message_id":3}`
		}
		_, _ = io.WriteString(w, `{"ok":true,"result":`+result+`}`)
	}))
	t.Cleanup(telegram.Close)

	cfg := config{Secret: secret, Owner: 42, BotToken: "123456:test-token", APIBase: telegram.URL, Lang: "en"}
	bot, err := newTelegramBot(cfg, quiet())
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		bot.run(ctx, cfg, st, connect(t, testdb.NATS(t), "monitord"), quiet())
	}()
	select {
	case text := <-sent:
		if !strings.Contains(text, "/check") {
			t.Fatal(text)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("no answer")
	}
	cancel()
	<-done
}

func TestTheForgetCommandAndAForgottenHealthAddress(t *testing.T) {
	r := newRig(t)
	r.health.Store(http.StatusServiceUnavailable)
	r.pass()
	if err := r.store.Forget(context.Background(), "walletd", r.clock.now()); err != nil {
		t.Fatal(err)
	}
	listed := func() int {
		r.clock.add(2 * time.Minute)
		r.pass()
		components, err := r.store.Components(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		return len(components)
	}
	if listed() != 0 || len(r.chat.sent) != 0 {
		t.Fatalf("a removed service is still watched: %q", r.chat.sent)
	}
	r.health.Store(http.StatusOK)
	if listed() != 1 {
		t.Fatal("a service that came back is not watched")
	}
	r.health.Store(http.StatusServiceUnavailable)
	if listed() != 1 {
		t.Fatal("it is forgotten again")
	}

	if err := dispatch(context.Background(), []string{"forget"}, quiet()); err == nil {
		t.Fatal("no usage error")
	}
}
