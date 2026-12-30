package membership

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	linkv1 "github.com/mrjvadi/platform-contracts/link/v1"
	"github.com/mrjvadi/platform-sdk-go/redisx"
)

var _ Cache = (*redisx.Client)(nil)

type fakeCaller struct {
	mu       sync.Mutex
	channels []linkv1.Channel
	check    linkv1.CheckResult
	err      error
	ops      []string
	last     any
}

func (f *fakeCaller) Call(_ context.Context, _, op string, req, resp any) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ops = append(f.ops, op)
	f.last = req
	if f.err != nil {
		return f.err
	}
	switch out := resp.(type) {
	case *linkv1.ChannelsResult:
		out.Channels = f.channels
	case *linkv1.CheckResult:
		*out = f.check
	}
	return nil
}

type mapCache struct {
	m   map[string]string
	ttl map[string]time.Duration
}

func newMapCache() *mapCache {
	return &mapCache{m: map[string]string{}, ttl: map[string]time.Duration{}}
}

func (c *mapCache) Get(_ context.Context, k string) (string, error) {
	if v, ok := c.m[k]; ok {
		return v, nil
	}
	return "", errors.New("nil")
}

func (c *mapCache) Set(_ context.Context, k, v string, ttl time.Duration) error {
	c.m[k], c.ttl[k] = v, ttl
	return nil
}

func channels(ids ...int64) []linkv1.Channel {
	var out []linkv1.Channel
	for _, id := range ids {
		out = append(out, linkv1.Channel{ChatID: id, Title: "c", OK: true})
	}
	return out
}

func TestCoverageComesFromTheMemberBotAndIsRefreshed(t *testing.T) {
	clk, call := newClock(), &fakeCaller{channels: channels(-1, -2)}
	p := NewMemberPeer(call, "addr", nil, clk.now, quiet())
	if p.Covers(t.Context(), -1) {
		t.Fatal("nothing is covered before the first fetch")
	}
	if err := p.Refresh(t.Context()); err != nil {
		t.Fatal(err)
	}
	if !p.Covers(t.Context(), -1) || p.Covers(t.Context(), -3) {
		t.Fatal("coverage does not match the list")
	}
	call.channels = channels(-3)
	if err := p.Refresh(t.Context()); err != nil {
		t.Fatal(err)
	}
	if p.Covers(t.Context(), -1) || !p.Covers(t.Context(), -3) {
		t.Fatal("a refresh must replace the list")
	}
}

func TestAChannelTheMemberBotLostIsNotCovered(t *testing.T) {
	call := &fakeCaller{channels: []linkv1.Channel{{ChatID: -1, OK: false}}}
	p := NewMemberPeer(call, "addr", nil, newClock().now, quiet())
	_ = p.Refresh(t.Context())
	if p.Covers(t.Context(), -1) {
		t.Fatal("a channel that lost its rights answers unknown, so it must not count as covered")
	}
}

func TestAFailedRefreshKeepsTheOldListUntilItExpires(t *testing.T) {
	clk, call := newClock(), &fakeCaller{channels: channels(-1)}
	p := NewMemberPeer(call, "addr", nil, clk.now, quiet())
	_ = p.Refresh(t.Context())
	call.err = errors.New("down")
	if err := p.Refresh(t.Context()); err == nil {
		t.Fatal("the failure was hidden")
	}
	clk.advance(CoverageTTL - time.Minute)
	if !p.Covers(t.Context(), -1) {
		t.Fatal("the list must stay usable within 24 h")
	}
	clk.advance(2 * time.Minute)
	if p.Covers(t.Context(), -1) {
		t.Fatal("a list older than 24 h must not be used")
	}
}

func TestCoverageIsCachedFor24HoursAndSurvivesARestart(t *testing.T) {
	clk, call, cache := newClock(), &fakeCaller{channels: channels(-1)}, newMapCache()
	p := NewMemberPeer(call, "addr", cache, clk.now, quiet())
	_ = p.Refresh(t.Context())
	if ttl := cache.ttl["membership:coverage:addr"]; ttl != 24*time.Hour {
		t.Fatalf("ttl %v", ttl)
	}
	clk.advance(time.Hour)
	again := NewMemberPeer(&fakeCaller{err: errors.New("down")}, "addr", cache, clk.now, quiet())
	again.load(t.Context())
	if !again.Covers(t.Context(), -1) {
		t.Fatal("a restarted bot lost its coverage while the member bot is down")
	}
}

func TestACachedListAlreadyOlderThan24HoursIsNotUsed(t *testing.T) {
	clk, cache := newClock(), newMapCache()
	p := NewMemberPeer(&fakeCaller{channels: channels(-1)}, "addr", cache, clk.now, quiet())
	_ = p.Refresh(t.Context())
	clk.advance(CoverageTTL + time.Minute)
	again := NewMemberPeer(&fakeCaller{}, "addr", cache, clk.now, quiet())
	again.load(t.Context())
	if again.Covers(t.Context(), -1) {
		t.Fatal("expired coverage was used")
	}
}

func TestChannelsFetchesWhenNothingIsHeldAndFailsWhenThereIsNothingToShow(t *testing.T) {
	call := &fakeCaller{channels: channels(-1, -2)}
	p := NewMemberPeer(call, "addr", nil, newClock().now, quiet())
	got, err := p.Channels(t.Context())
	if err != nil || len(got) != 2 {
		t.Fatalf("%v %v", got, err)
	}
	if _, err := p.Channels(t.Context()); err != nil || len(call.ops) != 1 {
		t.Fatalf("a fresh list must not be fetched again: ops %v", call.ops)
	}
	down := NewMemberPeer(&fakeCaller{err: errors.New("down")}, "addr", nil, newClock().now, quiet())
	if _, err := down.Channels(t.Context()); err == nil {
		t.Fatal("an empty answer would look like 'you have no channels'")
	}
}

func TestCheckAsksMemberCheckAndRefusesAQuestionThatCannotBeRight(t *testing.T) {
	call := &fakeCaller{check: member(linkv1.StateMember, true)}
	p := NewMemberPeer(call, "addr", nil, newClock().now, quiet())
	res, err := p.Check(t.Context(), -5, 9)
	if err != nil || !res.Pass || call.ops[0] != linkv1.OpMemberCheck {
		t.Fatalf("%+v %v %v", res, err, call.ops)
	}
	if call.last != (linkv1.CheckBody{ChatID: -5, UserID: 9}) {
		t.Fatalf("sent %v", call.last)
	}
	if _, err := p.Check(t.Context(), 5, 9); err == nil || len(call.ops) != 1 {
		t.Fatal("a bad question was sent")
	}
}

func TestRunRefreshesEveryFiveMinutesOnTheRealClock(t *testing.T) {
	if RefreshEvery != 5*time.Minute {
		t.Fatal("the spec says 5 minutes")
	}
	call := &fakeCaller{channels: channels(-1)}
	p := NewMemberPeer(call, "addr", newMapCache(), newClock().now, quiet())
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { p.Run(ctx); close(done) }()
	deadline := time.Now().Add(5 * time.Second)
	for !p.Covers(ctx, -1) && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	<-done
	if !p.Covers(t.Context(), -1) {
		t.Fatal("Run did not fetch at start")
	}
}
