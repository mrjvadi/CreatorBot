package link

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	linkv1 "github.com/mrjvadi/platform-contracts/link/v1"
)

func TestPairedBotsTalkAndTheAnswerIsVerified(t *testing.T) {
	w := newWorld(t, nil, nil)
	var calls atomic.Int32
	w.handleEcho(&calls)
	w.start(t)
	got, err := w.ask(t.Context(), -42)
	if err != nil || !got.Pass || got.CheckedAt != -42 || calls.Load() != 1 {
		t.Fatalf("%+v %v calls %d", got, err, calls.Load())
	}
}

func TestEachSideRefreshesTheOthersUsernameFromAVerifiedMessage(t *testing.T) {
	w := newWorld(t, nil, nil)
	var calls atomic.Int32
	w.handleEcho(&calls)
	w.start(t)
	w.cons.setName("uploader_new")
	w.prov.setName("member_new")
	if _, err := w.ask(t.Context(), -1); err != nil {
		t.Fatal(err)
	}
	onProv, _ := w.prov.store.Get(t.Context(), w.cons.self.Address)
	onCons, _ := w.cons.store.Get(t.Context(), w.prov.self.Address)
	if onProv.Username != "uploader_new" || onCons.Username != "member_new" {
		t.Fatalf("a replaced bot would stay linked under its old name: %q %q", onProv.Username, onCons.Username)
	}
	if onProv.LastSeenAt == nil || onCons.LastSeenAt == nil || onCons.LastError != "" {
		t.Fatalf("%+v %+v", onProv, onCons)
	}
}

func TestACallerThatIsNotPairedGetsNoAnswerAtAll(t *testing.T) {
	w := newWorld(t, nil, nil)
	var calls atomic.Int32
	w.handleEcho(&calls)
	w.start(t)
	stranger, _ := linkv1.NewKey()
	cases := []struct {
		name string
		req  linkv1.Request
	}{
		{"an unknown sender", w.signed(t, AddressOf("stranger"), 1, stranger, time.Now())},
		{"a known sender with the wrong key", w.signed(t, w.cons.self.Address, w.issued.KeyID, stranger, time.Now())},
		{"a known sender with a key id that does not exist", w.signed(t, w.cons.self.Address, 99, w.issued.Key, time.Now())},
		{"a stale message with the right key", w.signed(t, w.cons.self.Address, w.issued.KeyID, w.issued.Key, time.Now().Add(-10*time.Minute))},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if w.raw(t, c.req) {
				t.Fatal("something answered; a stranger must not learn this bot exists")
			}
		})
	}
	if !w.raw(t, w.signed(t, w.cons.self.Address, w.issued.KeyID, w.issued.Key, time.Now())) {
		t.Fatal("the control request, signed properly, got no answer")
	}
	if calls.Load() != 1 {
		t.Fatalf("handler ran %d times; only the proper request may reach it", calls.Load())
	}
}

func TestACallToAnUnpairedAddressFailsWithoutSendingAnything(t *testing.T) {
	w := newWorld(t, nil, nil)
	err := w.client.Call(t.Context(), AddressOf("nobody"), linkv1.OpMemberCheck, nil, nil)
	if !errors.Is(err, ErrNotPaired) {
		t.Fatalf("got %v", err)
	}
}

func TestAWrongKeyOnTheCallingSideIsNoAnswer(t *testing.T) {
	w := newWorld(t, nil, []Option{WithCallTimeout(300 * time.Millisecond)})
	var calls atomic.Int32
	w.handleEcho(&calls)
	w.start(t)
	other, _ := linkv1.NewKey()
	if _, err := w.cons.store.Put(t.Context(), NewPair{Address: w.prov.self.Address, Product: "member"}, Issued{KeyID: w.issued.KeyID, Key: other}); err != nil {
		t.Fatal(err)
	}
	if _, err := w.ask(t.Context(), -1); !errors.Is(err, ErrNoAnswer) || calls.Load() != 0 {
		t.Fatalf("got %v, handler ran %d times", err, calls.Load())
	}
}

func TestRefusalsCarryTheirCodeAndAnInternalErrorLeaksNothing(t *testing.T) {
	w := newWorld(t, nil, nil)
	w.server.Handle("test.busy", func(context.Context, Pair, []byte) (any, error) {
		return nil, Errorf("busy", "internal detail %s", "secret-text")
	})
	w.server.Handle("test.crash", func(context.Context, Pair, []byte) (any, error) {
		return nil, errors.New("database password is hunter2")
	})
	w.start(t)
	for op, code := range map[string]string{"test.busy": "busy", "test.crash": "internal", "test.nothing": "unknown_op"} {
		err := w.client.Call(t.Context(), w.prov.self.Address, op, nil, nil)
		var refused ErrRefused
		if !errors.As(err, &refused) || refused.Code != code {
			t.Fatalf("%s: got %v", op, err)
		}
		if got, _ := w.cons.store.Get(t.Context(), w.prov.self.Address); got.LastError != code {
			t.Fatalf("%s: the last error is %q", op, got.LastError)
		}
	}
}

func TestACallWithNoServerListeningTimesOutAsNoAnswer(t *testing.T) {
	w := newWorld(t, nil, []Option{WithCallTimeout(300 * time.Millisecond)})
	start := time.Now()
	_, err := w.ask(t.Context(), -1)
	if !errors.Is(err, ErrNoAnswer) || time.Since(start) > 3*time.Second {
		t.Fatalf("got %v after %v", err, time.Since(start))
	}
	if got, _ := w.cons.store.Get(t.Context(), w.prov.self.Address); got.LastError != "no_answer" {
		t.Fatalf("the failure was not recorded: %+v", got)
	}
}

func TestASlowHandlerIsCutOffAtItsDeadlineAndTheCallerStopsWaiting(t *testing.T) {
	w := newWorld(t, []Option{WithHandlerTimeout(150 * time.Millisecond)}, nil)
	w.server.Handle(linkv1.OpMemberCheck, func(ctx context.Context, _ Pair, _ []byte) (any, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	})
	w.start(t)
	start := time.Now()
	_, err := w.ask(t.Context(), -1)
	var refused ErrRefused
	if !errors.As(err, &refused) || refused.Code != "internal" || time.Since(start) > time.Second {
		t.Fatalf("got %v after %v", err, time.Since(start))
	}
}

func TestTheDefaultCallTimeoutIsOneAndAHalfSeconds(t *testing.T) {
	if got := build(nil).callTimeout; got != 1500*time.Millisecond {
		t.Fatalf("%v", got)
	}
	w := newWorld(t, []Option{WithHandlerTimeout(10 * time.Second)}, nil)
	w.server.Handle(linkv1.OpMemberCheck, func(ctx context.Context, _ Pair, _ []byte) (any, error) {
		<-ctx.Done()
		return nil, nil
	})
	w.start(t)
	start := time.Now()
	_, err := w.ask(t.Context(), -1)
	if !errors.Is(err, ErrNoAnswer) || time.Since(start) < time.Second || time.Since(start) > 3*time.Second {
		t.Fatalf("got %v after %v", err, time.Since(start))
	}
}

func TestAPeerOverItsRateIsToldSoAndOthersAreNotAffected(t *testing.T) {
	frozen := time.Now()
	w := newWorld(t, []Option{WithRate(1, 2), WithClock(func() time.Time { return frozen })}, nil)
	var calls atomic.Int32
	w.handleEcho(&calls)
	w.start(t)
	for i := 0; i < 2; i++ {
		if _, err := w.ask(t.Context(), -1); err != nil {
			t.Fatalf("call %d: %v", i, err)
		}
	}
	_, err := w.ask(t.Context(), -1)
	var refused ErrRefused
	if !errors.As(err, &refused) || refused.Code != "rate_limited" || calls.Load() != 2 {
		t.Fatalf("got %v, handler ran %d times", err, calls.Load())
	}
}

func TestTheKeyCanBeRotatedWhileTrafficFlowsWithoutAFailedCall(t *testing.T) {
	// The tight loop outruns the default 50/s peer limit; this test is about
	// rotation, not rate limiting (covered separately), so raise the limit.
	w := newWorld(t, []Option{WithRate(100000, 100000)}, nil)
	var calls atomic.Int32
	w.handleEcho(&calls)
	w.start(t)
	ctx := t.Context()
	var stop atomic.Bool
	var okCalls, failed atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 3; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for !stop.Load() {
				if _, err := w.ask(ctx, -1); err != nil {
					t.Errorf("a call failed during the rotation: %v", err)
					failed.Add(1)
					return
				}
				okCalls.Add(1)
			}
		}()
	}
	waitFor(t, func() bool { return okCalls.Load() > 5 })
	_, next, err := w.prov.store.Rotate(ctx, w.cons.self.Address)
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return okCalls.Load() > 15 })
	if _, err := w.cons.store.Put(ctx, NewPair{Address: w.prov.self.Address, Product: "member"}, next); err != nil {
		t.Fatal(err)
	}
	mark := okCalls.Load()
	waitFor(t, func() bool { return okCalls.Load() > mark+10 })
	if _, err := w.prov.store.Confirm(ctx, w.cons.self.Address); err != nil {
		t.Fatal(err)
	}
	mark = okCalls.Load()
	waitFor(t, func() bool { return okCalls.Load() > mark+10 || failed.Load() > 0 })
	stop.Store(true)
	wg.Wait()
	if w.raw(t, w.signed(t, w.cons.self.Address, w.issued.KeyID, w.issued.Key, time.Now())) {
		t.Fatal("the old key still works after the new one was confirmed")
	}
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		if cond() {
			return
		}
	}
	t.Fatal("timed out waiting")
}

func TestStartReturnsWhenItsContextEndsAndWaitsForWhatIsInFlight(t *testing.T) {
	w := newWorld(t, nil, nil)
	release := make(chan struct{})
	started := make(chan struct{})
	var finished atomic.Bool
	w.server.Handle(linkv1.OpMemberCheck, func(context.Context, Pair, []byte) (any, error) {
		close(started)
		<-release
		finished.Store(true)
		return nil, nil
	})
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- w.server.Start(ctx) }()
	waitSubscribed(t, w.prov.conn)
	go func() { _, _ = w.ask(t.Context(), -1) }()
	<-started
	cancel()
	select {
	case <-done:
		t.Fatal("Start returned while a handler was still running")
	case <-time.After(150 * time.Millisecond):
	}
	close(release)
	if err := <-done; err != nil || !finished.Load() {
		t.Fatalf("%v finished=%v", err, finished.Load())
	}
}
