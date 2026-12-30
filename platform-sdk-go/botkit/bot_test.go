package botkit

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mrjvadi/platform-sdk-go/tg"
)

func TestRouting(t *testing.T) {
	f := newFake(t)
	var mu sync.Mutex
	var got []string
	rec := func(s string) { mu.Lock(); got = append(got, s); mu.Unlock() }
	r := NewRouter().
		Command("start", func(c *Ctx) error { rec("start:" + c.Args); return nil }).
		Callback("m:", func(c *Ctx) error { rec("m:" + c.Data); return nil }).
		Callback("m:deep:", func(c *Ctx) error { rec("deep:" + c.Data); return nil }).
		Text(func(c *Ctx) error { rec("text:" + c.Text()); return nil })
	start(t, f, Config{Router: r})

	f.push(
		msgUpdate(1, 10, "/start abc"),
		msgUpdate(2, 10, "/START@testbot x"),
		msgUpdate(3, 10, "/start@otherbot"),
		cbUpdate(4, 10, "m:home"),
		cbUpdate(5, 10, "m:deep:1"),
		msgUpdate(6, 10, "hello"),
	)
	f.waitFor(func() bool { mu.Lock(); defer mu.Unlock(); return len(got) == 5 })
	want := []string{"start:abc", "start:x", "m:home", "deep:1", "text:hello"}
	mu.Lock()
	defer mu.Unlock()
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %v want %v", got, want)
		}
	}
	// each callback was answered (spinner stopped) exactly once
	if n := len(f.called("answerCallbackQuery")); n != 2 {
		t.Errorf("answerCallbackQuery calls = %d, want 2", n)
	}
}

func TestOnlyPrivateChats(t *testing.T) {
	f := newFake(t)
	var n atomic.Int32
	r := NewRouter().Text(func(c *Ctx) error { n.Add(1); return nil })
	start(t, f, Config{Router: r})
	grp := msgUpdate(1, -100, "hi")
	grp.Message.Chat.Type = "supergroup"
	ch := msgUpdate(2, -200, "hi")
	ch.Message.Chat.Type = "channel"
	f.push(grp, ch, msgUpdate(3, 5, "ok"))
	f.waitFor(func() bool { return n.Load() >= 1 })
	time.Sleep(50 * time.Millisecond)
	if n.Load() != 1 {
		t.Fatalf("handled %d, want only the private one", n.Load())
	}
}

func TestAllowChatTypesOptIn(t *testing.T) {
	f := newFake(t)
	var n atomic.Int32
	r := NewRouter().AllowChatTypes("private", "group").Text(func(c *Ctx) error { n.Add(1); return nil })
	start(t, f, Config{Router: r})
	g := msgUpdate(1, -1, "hi")
	g.Message.Chat.Type = "group"
	f.push(g)
	f.waitFor(func() bool { return n.Load() == 1 })
}

func trackMax(inflight, maxInflight *atomic.Int32) func() {
	n := inflight.Add(1)
	for {
		m := maxInflight.Load()
		if n <= m || maxInflight.CompareAndSwap(m, n) {
			break
		}
	}
	return func() { inflight.Add(-1) }
}

func TestSameChatInOrderDifferentChatsConcurrent(t *testing.T) {
	f := newFake(t)
	var mu sync.Mutex
	order := map[int64][]string{}
	var inflight, maxInflight atomic.Int32
	r := NewRouter().Text(func(c *Ctx) error {
		defer trackMax(&inflight, &maxInflight)()
		time.Sleep(20 * time.Millisecond)
		mu.Lock()
		order[c.ChatID] = append(order[c.ChatID], c.Text())
		mu.Unlock()
		return nil
	})
	start(t, f, Config{Router: r})
	var ups []tg.Update
	id := int64(0)
	for i := 0; i < 5; i++ {
		for chat := int64(1); chat <= 4; chat++ {
			id++
			ups = append(ups, msgUpdate(id, chat, fmt.Sprint(i)))
		}
	}
	t0 := time.Now()
	f.push(ups...)
	f.waitFor(func() bool {
		mu.Lock()
		defer mu.Unlock()
		for chat := int64(1); chat <= 4; chat++ {
			if len(order[chat]) != 5 {
				return false
			}
		}
		return true
	})
	mu.Lock()
	for chat, o := range order {
		for i, s := range o {
			if s != fmt.Sprint(i) {
				t.Errorf("chat %d out of order: %v", chat, o)
			}
		}
	}
	mu.Unlock()
	if maxInflight.Load() < 2 {
		t.Errorf("chats did not run concurrently (max in flight %d)", maxInflight.Load())
	}
	// 20 handlers x 20ms = 400ms serially; 4 chats in parallel ~100ms.
	if d := time.Since(t0); d > 350*time.Millisecond {
		t.Errorf("took %v, chats are not concurrent", d)
	}
}

func TestSlowChatDoesNotBlockOthers(t *testing.T) {
	f := newFake(t)
	release := make(chan struct{})
	var fast atomic.Int32
	r := NewRouter().Text(func(c *Ctx) error {
		if c.ChatID == 1 {
			<-release
		} else {
			fast.Add(1)
		}
		return nil
	})
	start(t, f, Config{Router: r})
	f.push(msgUpdate(1, 1, "slow"), msgUpdate(2, 2, "a"), msgUpdate(3, 3, "b"))
	f.waitFor(func() bool { return fast.Load() == 2 })
	close(release)
}

func TestWorkerBound(t *testing.T) {
	f := newFake(t)
	var inflight, maxInflight, done atomic.Int32
	r := NewRouter().Text(func(c *Ctx) error {
		defer trackMax(&inflight, &maxInflight)()
		time.Sleep(15 * time.Millisecond)
		done.Add(1)
		return nil
	})
	start(t, f, Config{Router: r, MaxWorkers: 3})
	var ups []tg.Update
	for i := int64(1); i <= 20; i++ {
		ups = append(ups, msgUpdate(i, i, "x"))
	}
	f.push(ups...)
	f.waitFor(func() bool { return done.Load() == 20 })
	if maxInflight.Load() > 3 {
		t.Fatalf("max in flight %d exceeds MaxWorkers 3", maxInflight.Load())
	}
}

func TestPanicIsRecoveredAndLoopSurvives(t *testing.T) {
	f := newFake(t)
	var ok atomic.Int32
	r := NewRouter().Text(func(c *Ctx) error {
		if c.Text() == "boom" {
			panic("secret internal detail")
		}
		ok.Add(1)
		return nil
	})
	start(t, f, Config{Router: r})
	f.push(msgUpdate(1, 1, "boom"))
	f.waitFor(func() bool { return len(f.called("sendMessage")) == 1 })
	f.push(msgUpdate(2, 1, "fine"), msgUpdate(3, 2, "fine"))
	f.waitFor(func() bool { return ok.Load() == 2 })
	sent := f.called("sendMessage")[0].Params["text"].(string)
	if contains(sent, "secret") || !contains(sent, ErrIDLabel) {
		t.Errorf("user text leaks the panic or lacks the id: %q", sent)
	}
}

var contains = strings.Contains

func TestHandlerErrorShowsOnlyTableTextAndID(t *testing.T) {
	f := newFake(t)
	r := NewRouter().Text(func(c *Ctx) error { return errors.New("pq: password=hunter2 refused") })
	start(t, f, Config{Router: r})
	f.push(msgUpdate(1, 1, "x"))
	f.waitFor(func() bool { return len(f.called("sendMessage")) == 1 })
	txt := f.called("sendMessage")[0].Params["text"].(string)
	if contains(txt, "hunter2") || !contains(txt, DefaultInternal) {
		t.Errorf("unexpected user text %q", txt)
	}
}

func TestOffsetAcknowledgesAndNoReplayInProcess(t *testing.T) {
	f := newFake(t)
	var n atomic.Int32
	r := NewRouter().Text(func(c *Ctx) error { n.Add(1); return nil })
	start(t, f, Config{Router: r})
	f.push(msgUpdate(5, 1, "a"), msgUpdate(6, 1, "b"))
	f.waitFor(func() bool { return n.Load() == 2 })
	// a redelivered id is dropped
	f.push(msgUpdate(6, 1, "b"))
	time.Sleep(80 * time.Millisecond)
	if n.Load() != 2 {
		t.Fatalf("duplicate handled: %d", n.Load())
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	last := f.offsets[len(f.offsets)-1]
	if last != 7 {
		t.Errorf("last offset %d, want 7", last)
	}
}

func TestGracefulShutdownWaitsForHandlerThenReturns(t *testing.T) {
	f := newFake(t)
	started := make(chan struct{})
	var finished atomic.Bool
	r := NewRouter().Text(func(c *Ctx) error {
		close(started)
		time.Sleep(200 * time.Millisecond)
		finished.Store(true)
		return nil
	})
	_, stop := start(t, f, Config{Router: r})
	f.push(msgUpdate(1, 1, "x"))
	<-started
	d := stop()
	if !finished.Load() {
		t.Error("shutdown did not let the running handler finish")
	}
	if d > 5*time.Second {
		t.Errorf("shutdown took %v", d)
	}
}

func TestShutdownUnderTwentySecondsWithStuckHandler(t *testing.T) {
	f := newFake(t)
	started := make(chan struct{})
	r := NewRouter().Text(func(c *Ctx) error {
		close(started)
		<-c.Context().Done() // honours cancellation, as a NATS call would
		return c.Context().Err()
	})
	_, stop := start(t, f, Config{Router: r, ShutdownTimeout: 300 * time.Millisecond})
	f.push(msgUpdate(1, 1, "x"))
	<-started
	if d := stop(); d > 3*time.Second {
		t.Errorf("shutdown took %v with a stuck handler", d)
	}
}

func TestStepHandlerAndCommandEscapesFlow(t *testing.T) {
	f := newFake(t)
	store := NewMemStore(nil)
	var steps, texts atomic.Int32
	r := NewRouter().
		Command("send", func(c *Ctx) error { return c.SetFlow("transfer", map[string]string{"to": "x"}) }).
		Command("start", func(c *Ctx) error { return nil }).
		Step(func(c *Ctx, fl Flow) error {
			steps.Add(1)
			var d map[string]string
			if err := fl.Decode(&d); err != nil || d["to"] != "x" || fl.Name != "transfer" {
				t.Errorf("bad flow %+v %v", fl, err)
			}
			return nil
		}).
		Text(func(c *Ctx) error { texts.Add(1); return nil })
	start(t, f, Config{Router: r, Store: store})
	f.push(msgUpdate(1, 9, "/send"))
	f.waitFor(func() bool { _, err := store.Get(context.Background(), "flow:testbot:9"); return err == nil })
	f.push(msgUpdate(2, 9, "100"))
	f.waitFor(func() bool { return steps.Load() == 1 })
	f.push(msgUpdate(3, 9, "/start"), msgUpdate(4, 9, "after"))
	f.waitFor(func() bool { return texts.Load() == 1 })
	if steps.Load() != 1 {
		t.Error("flow survived /start")
	}
}

func TestExpiredFlowIsPoliteNotActedOn(t *testing.T) {
	f := newFake(t)
	store := NewMemStore(nil)
	r := NewRouter().Callback("ok:", func(c *Ctx) error {
		if _, err := c.TakeFlow(); err != nil {
			return err
		}
		t.Error("acted on a flow that does not exist")
		return nil
	})
	start(t, f, Config{Router: r, Store: store})
	f.push(cbUpdate(1, 4, "ok:"))
	f.waitFor(func() bool { return len(f.called("answerCallbackQuery")) >= 1 })
	c := f.called("answerCallbackQuery")[0]
	if c.Params["text"] != DefaultMessages.Expired || c.Params["show_alert"] != true {
		t.Errorf("answer %+v", c.Params)
	}
}

func TestRateLimiterDropsHammering(t *testing.T) {
	f := newFake(t)
	var n atomic.Int32
	r := NewRouter().Text(func(c *Ctx) error { n.Add(1); return nil })
	start(t, f, Config{Router: r, Limiter: NewLimiter(0.001, 3)})
	var ups []tg.Update
	for i := int64(1); i <= 10; i++ {
		ups = append(ups, msgUpdate(i, 1, "x"))
	}
	ups = append(ups, msgUpdate(11, 2, "other user"))
	f.push(ups...)
	f.waitFor(func() bool { return n.Load() == 4 })
	time.Sleep(50 * time.Millisecond)
	if n.Load() != 4 {
		t.Fatalf("handled %d, want 3 + 1", n.Load())
	}
}

func TestPollBackoffThenRecovers(t *testing.T) {
	f := newFake(t)
	f.failPolls.Store(1)
	var n atomic.Int32
	r := NewRouter().Text(func(c *Ctx) error { n.Add(1); return nil })
	start(t, f, Config{Router: r})
	f.push(msgUpdate(1, 1, "x"))
	f.waitFor(func() bool { return n.Load() == 1 })
}

func TestBadTokenIsFatal(t *testing.T) {
	f := newFake(t)
	f.srv.Config.Handler = http_unauth{}
	b, err := New(Config{Name: "x", Client: f.cl, Router: NewRouter(), Log: quietLog()})
	if err != nil {
		t.Fatal(err)
	}
	if err := b.Run(context.Background()); err == nil {
		t.Fatal("expected a fatal error for a rejected token")
	}
}
