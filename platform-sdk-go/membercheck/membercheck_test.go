package membercheck

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mrjvadi/platform-sdk-go/tg"
)

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *clock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

type fakeTG struct {
	calls atomic.Int64
	fn    func(ctx context.Context, chat, user int64) (tg.ChatMember, error)
}

func (f *fakeTG) GetChatMember(ctx context.Context, chat, user int64) (tg.ChatMember, error) {
	f.calls.Add(1)
	return f.fn(ctx, chat, user)
}

func always(status string) *fakeTG {
	return &fakeTG{fn: func(_ context.Context, _, u int64) (tg.ChatMember, error) {
		return tg.ChatMember{Status: status, User: tg.User{ID: u}}, nil
	}}
}

func failing(err error) *fakeTG {
	return &fakeTG{fn: func(context.Context, int64, int64) (tg.ChatMember, error) { return tg.ChatMember{}, err }}
}

func apiErr(code int, desc string) error {
	return &tg.APIError{Method: "getChatMember", Code: code, Description: desc}
}

func setup(f Telegram, cfg Config) (*Checker, *clock) {
	clk := &clock{t: time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)}
	return New(f, cfg, clk.now, nil), clk
}

func check(t *testing.T, c *Checker, chat, user int64) Result {
	t.Helper()
	res, err := c.Check(context.Background(), "ads", chat, user)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func TestTelegramStatusesMapToInOutAndOnlyRestrictedNeedsIsMember(t *testing.T) {
	no, yes := false, true
	for _, tc := range []struct {
		name string
		cm   tg.ChatMember
		want Status
		v    Verdict
	}{
		{"creator", tg.ChatMember{Status: "creator"}, StatusCreator, In},
		{"administrator", tg.ChatMember{Status: "administrator"}, StatusAdministrator, In},
		{"member", tg.ChatMember{Status: "member"}, StatusMember, In},
		{"left", tg.ChatMember{Status: "left"}, StatusLeft, Out},
		{"kicked", tg.ChatMember{Status: "kicked"}, StatusKicked, Out},
		{"restricted and in", tg.ChatMember{Status: "restricted", IsMember: &yes}, StatusRestricted, In},
		{"restricted and gone", tg.ChatMember{Status: "restricted", IsMember: &no}, StatusLeft, Out},
		{"restricted without the field", tg.ChatMember{Status: "restricted"}, StatusRestricted, In},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := setup(&fakeTG{fn: func(context.Context, int64, int64) (tg.ChatMember, error) { return tc.cm, nil }}, Config{})
			if got := check(t, c, -100, 5); got.Status != tc.want || got.Verdict != tc.v {
				t.Fatalf("got %+v", got)
			}
		})
	}
}

func TestAnUnknownAnswerNeverLetsAUserIn(t *testing.T) {
	var zero Answer
	if zero.Verdict != Unknown {
		t.Fatal("the zero verdict must be Unknown")
	}
	for name, f := range map[string]*fakeTG{
		"new status":     always("something_new"),
		"network":        failing(errors.New("boom")),
		"429":            failing(&tg.APIError{Code: 429, Description: "Too Many Requests", RetryAfter: 5 * time.Second}),
		"bot not member": failing(apiErr(400, "Bad Request: bot is not a member of the channel chat")),
		"other refusal":  failing(apiErr(400, "Bad Request: something")),
		"fake not found": failing(errors.New("boom user not found")),
	} {
		c, _ := setup(f, Config{})
		got := check(t, c, -100, 5)
		if got.Verdict != Unknown || got.Status != StatusUnknown || got.CheckedAt.IsZero() {
			t.Errorf("%s: %+v", name, got)
		}
	}
	c, _ := setup(nil, Config{})
	if got := check(t, c, -100, 5); got.Verdict != Unknown {
		t.Fatalf("no token: %+v", got)
	}
}

func TestAUserTelegramDoesNotKnowIsOutAndCached(t *testing.T) {
	f := failing(apiErr(400, "Bad Request: user not found"))
	c, _ := setup(f, Config{})
	if got := check(t, c, -100, 5); got.Verdict != Out || got.Status != StatusLeft {
		t.Fatalf("%+v", got)
	}
	if got := check(t, c, -100, 5); !got.Cached || f.calls.Load() != 1 {
		t.Fatalf("cached=%v calls=%d", got.Cached, f.calls.Load())
	}
}

func TestMembersAreBelievedLongerThanNonMembers(t *testing.T) {
	f := always("member")
	c, clk := setup(f, Config{MemberTTL: 10 * time.Minute, NonMemberTTL: time.Minute})
	check(t, c, -1, 1)
	clk.advance(9 * time.Minute)
	if !check(t, c, -1, 1).Cached {
		t.Fatal("member answer must still be cached")
	}
	clk.advance(2 * time.Minute)
	if got := check(t, c, -1, 1); got.Cached || f.calls.Load() != 2 {
		t.Fatalf("expired: %+v calls=%d", got, f.calls.Load())
	}
	g := always("left")
	c, clk = setup(g, Config{})
	check(t, c, -1, 1)
	clk.advance(61 * time.Second)
	if check(t, c, -1, 1).Cached {
		t.Fatal("a non-member answer lapses after a minute")
	}
}

func TestCheckedAtIsWhenTelegramWasAsked(t *testing.T) {
	c, clk := setup(always("member"), Config{})
	first := check(t, c, -1, 1)
	clk.advance(time.Minute)
	if again := check(t, c, -1, 1); !again.CheckedAt.Equal(first.CheckedAt) {
		t.Fatalf("%v != %v", again.CheckedAt, first.CheckedAt)
	}
}

func TestConcurrentIdenticalChecksMakeOneTelegramCall(t *testing.T) {
	release := make(chan struct{})
	f := &fakeTG{fn: func(context.Context, int64, int64) (tg.ChatMember, error) {
		<-release
		return tg.ChatMember{Status: "member"}, nil
	}}
	c, _ := setup(f, Config{})
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if got, err := c.Check(context.Background(), "ads", -1, 1); err != nil || got.Verdict != In {
				t.Errorf("%+v %v", got, err)
			}
		}()
	}
	for f.calls.Load() == 0 {
		time.Sleep(time.Millisecond)
	}
	close(release)
	wg.Wait()
	if f.calls.Load() != 1 {
		t.Fatalf("%d calls", f.calls.Load())
	}
}

func TestACallerWhoGivesUpDoesNotCancelTheCallOthersWaitOn(t *testing.T) {
	release := make(chan struct{})
	f := &fakeTG{fn: func(ctx context.Context, _, _ int64) (tg.ChatMember, error) {
		select {
		case <-release:
			return tg.ChatMember{Status: "member"}, nil
		case <-ctx.Done():
			return tg.ChatMember{}, ctx.Err()
		}
	}}
	c, _ := setup(f, Config{})
	impatient, cancel := context.WithCancel(context.Background())
	done := make(chan Result, 1)
	go func() { r, _ := c.Check(context.Background(), "b", -1, 1); done <- r }()
	for f.calls.Load() == 0 {
		time.Sleep(time.Millisecond)
	}
	cancel()
	if got, _ := c.Check(impatient, "a", -1, 1); got.Verdict != Unknown {
		t.Fatalf("the impatient caller got %+v", got)
	}
	close(release)
	if got := <-done; got.Verdict != In {
		t.Fatalf("the patient caller got %+v", got)
	}
}

func TestATelegram429PausesEveryCallForRetryAfter(t *testing.T) {
	var limited atomic.Bool
	limited.Store(true)
	f := &fakeTG{fn: func(context.Context, int64, int64) (tg.ChatMember, error) {
		if limited.Load() {
			return tg.ChatMember{}, &tg.APIError{Code: 429, RetryAfter: 10 * time.Second}
		}
		return tg.ChatMember{Status: "member"}, nil
	}}
	c, clk := setup(f, Config{})
	check(t, c, -1, 1)
	limited.Store(false)
	if got := check(t, c, -1, 2); got.Verdict != Unknown || f.calls.Load() != 1 {
		t.Fatalf("during the pause: %+v calls=%d", got, f.calls.Load())
	}
	clk.advance(11 * time.Second)
	if got := check(t, c, -1, 2); got.Verdict != In {
		t.Fatalf("after the pause: %+v", got)
	}
}

func TestTheGlobalBudgetIsUnknownNotQueued(t *testing.T) {
	f := always("member")
	c, clk := setup(f, Config{TGRate: 1, TGBurst: 2})
	for u := int64(1); u <= 3; u++ {
		check(t, c, -1, u)
	}
	if f.calls.Load() != 2 {
		t.Fatalf("%d calls past a burst of 2", f.calls.Load())
	}
	clk.advance(time.Second)
	if got := check(t, c, -1, 4); got.Verdict != In {
		t.Fatalf("the budget refills: %+v", got)
	}
}

func TestPerCallerLimitsAreOptionalAndIndependent(t *testing.T) {
	c, _ := setup(always("member"), Config{})
	for i := 0; i < 500; i++ {
		if _, err := c.Check(context.Background(), "ads", -1, 1); err != nil {
			t.Fatalf("no limit configured but refused: %v", err)
		}
	}
	c, _ = setup(always("member"), Config{CallerRate: 1, CallerBurst: 3, CallerRates: map[string]float64{"vip": 10}})
	count := func(caller string) (ok int) {
		for i := 0; i < 100; i++ {
			if _, err := c.Check(context.Background(), caller, -1, 1); err == nil {
				ok++
			} else if !errors.Is(err, ErrCallerLimited) {
				t.Fatal(err)
			}
		}
		return ok
	}
	if got := count("noisy"); got != 3 {
		t.Fatalf("noisy got %d", got)
	}
	if got := count("quiet"); got != 3 {
		t.Fatalf("another caller is unaffected: %d", got)
	}
	if got := count("vip"); got != 30 {
		t.Fatalf("vip burst scales 10x: %d", got)
	}
}

func TestAChatTheBotCannotSeeIsUnknownWithoutAskingTelegram(t *testing.T) {
	f := always("member")
	c, _ := setup(f, Config{})
	c.OnMyChatMember(tg.ChatMemberUpdated{Chat: tg.Chat{ID: -7}, NewChatMember: tg.ChatMember{Status: "member"}})
	if got := check(t, c, -7, 1); got.Verdict != Unknown || f.calls.Load() != 0 {
		t.Fatalf("%+v calls=%d", got, f.calls.Load())
	}
	c.OnMyChatMember(tg.ChatMemberUpdated{Chat: tg.Chat{ID: -7}, NewChatMember: tg.ChatMember{Status: "administrator"}})
	if got := check(t, c, -7, 1); got.Verdict != In {
		t.Fatalf("after being made admin: %+v", got)
	}
}

func TestAPrivateChatUpdateIsNotAChannel(t *testing.T) {
	c, _ := setup(always("member"), Config{})
	c.OnMyChatMember(tg.ChatMemberUpdated{Chat: tg.Chat{ID: 55, Type: "private"}, NewChatMember: tg.ChatMember{Status: "kicked"}})
	if c.IsKnownNotAdmin(55) {
		t.Fatal("a user blocking the bot must not enter the chat map")
	}
}

func TestALostMarkFromAnErrorLapses(t *testing.T) {
	var gone atomic.Bool
	gone.Store(true)
	f := &fakeTG{fn: func(context.Context, int64, int64) (tg.ChatMember, error) {
		if gone.Load() {
			return tg.ChatMember{}, apiErr(403, "Forbidden: bot was kicked from the channel chat")
		}
		return tg.ChatMember{Status: "member"}, nil
	}}
	c, clk := setup(f, Config{LostTTL: time.Minute})
	check(t, c, -1, 1)
	gone.Store(false)
	if check(t, c, -1, 1).Verdict != Unknown {
		t.Fatal("believed lost for a minute")
	}
	clk.advance(2 * time.Minute)
	if got := check(t, c, -1, 1); got.Verdict != In {
		t.Fatalf("re-added bot is noticed: %+v", got)
	}
}

func TestAChatMemberUpdateReplacesTheCacheAndALateOneDoesNot(t *testing.T) {
	c, clk := setup(always("member"), Config{})
	check(t, c, -1, 5)
	later := clk.now().Add(time.Second)
	c.OnChatMember(tg.ChatMemberUpdated{
		Chat: tg.Chat{ID: -1}, Date: later.Unix(),
		NewChatMember: tg.ChatMember{Status: "left", User: tg.User{ID: 5}},
	})
	if got := check(t, c, -1, 5); got.Verdict != Out || !got.Cached {
		t.Fatalf("event must win over the cache: %+v", got)
	}
	c.OnChatMember(tg.ChatMemberUpdated{
		Chat: tg.Chat{ID: -1}, Date: clk.now().Add(-time.Hour).Unix(),
		NewChatMember: tg.ChatMember{Status: "member", User: tg.User{ID: 5}},
	})
	if got := check(t, c, -1, 5); got.Verdict != Out {
		t.Fatalf("a late update overwrote a newer answer: %+v", got)
	}
}

func TestTheCacheDropsTheOldestOverItsLimit(t *testing.T) {
	c, _ := setup(always("member"), Config{CacheMax: 3})
	for u := int64(1); u <= 5; u++ {
		check(t, c, -1, u)
	}
	if c.CacheLen() != 3 || !check(t, c, -1, 5).Cached || check(t, c, -1, 1).Cached {
		t.Fatalf("len=%d", c.CacheLen())
	}
}

func TestTheTelegramCallHasItsOwnDeadline(t *testing.T) {
	f := &fakeTG{fn: func(ctx context.Context, _, _ int64) (tg.ChatMember, error) {
		<-ctx.Done()
		return tg.ChatMember{}, tg.ErrTimeout
	}}
	c := New(f, Config{TelegramTimeout: 30 * time.Millisecond}, nil, nil)
	start := time.Now()
	got, _ := c.Check(context.Background(), "a", -1, 1)
	if got.Verdict != Unknown || time.Since(start) > time.Second {
		t.Fatalf("%+v after %v", got, time.Since(start))
	}
}

// After an outage an answer from before it says nothing: the cache is skipped.
func TestCheckSinceDoesNotUseAnOlderAnswer(t *testing.T) {
	status := "member"
	f := &fakeTG{fn: func(context.Context, int64, int64) (tg.ChatMember, error) {
		return tg.ChatMember{Status: status}, nil
	}}
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	c := New(f, Config{}, func() time.Time { return now }, nil)
	ctx := context.Background()
	check := func(since time.Time) Result {
		r, err := c.CheckSince(ctx, "ads", -1, 7, since)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	check(time.Time{})
	status = "left"
	now = now.Add(time.Minute)
	if r := check(time.Time{}); !r.Cached || r.Verdict != In {
		t.Fatalf("%+v", r)
	}
	if r := check(now); r.Cached || r.Verdict != Out || f.calls.Load() != 2 {
		t.Fatalf("%+v", r)
	}
	if r := check(now); !r.Cached {
		t.Fatalf("a new enough answer is used: %+v", r)
	}
}
