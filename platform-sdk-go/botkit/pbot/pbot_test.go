package pbot

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	pbotv1 "github.com/mrjvadi/platform-contracts/pbot/v1"
)

type memory struct {
	mu   sync.Mutex
	v    map[string]string
	sets int
}

func (m *memory) Get(_ context.Context, key string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if v, ok := m.v[key]; ok {
		return v, nil
	}
	return "", errors.New("no such key")
}

func (m *memory) Set(_ context.Context, key, value string, _ time.Duration) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.v == nil {
		m.v = map[string]string{}
	}
	m.v[key] = value
	m.sets++
	return nil
}

func away(context.Context) (pbotv1.ConfigReply, error) {
	return pbotv1.ConfigReply{}, errors.New("nobody is serving")
}

func boot(cache Cache, fetch func(context.Context) (pbotv1.ConfigReply, error)) *Client {
	c := New(pbotv1.Wallet, fetch, nil, nil)
	c.Remember(context.Background(), cache)
	c.Refresh(context.Background())
	return c
}

func TestARestartWithTheServiceAwayKeepsWhatWasOff(t *testing.T) {
	m := &memory{}
	up := func(context.Context) (pbotv1.ConfigReply, error) {
		return pbotv1.ConfigReply{Features: map[string]bool{pbotv1.KeyWithdraw: false}}, nil
	}
	first := boot(m, up)
	first.Refresh(context.Background())
	if m.sets != 1 {
		t.Fatalf("kept %d times for one change", m.sets)
	}
	if boot(m, away).On(pbotv1.KeyWithdraw) {
		t.Fatal("a restart reopened withdrawals")
	}
}

func TestAnUnreadableKeptStateFallsBackToTheDefaults(t *testing.T) {
	for _, raw := range []string{"{not json", "{}", "null"} {
		c := boot(&memory{v: map[string]string{cacheKey: raw}}, away)
		if !c.On(pbotv1.KeyWithdraw) || c.On(pbotv1.KeyForceJoin) {
			t.Fatalf("%q: not the defaults", raw)
		}
	}
}

func TestTheFirstStartEverUsesTheDefaults(t *testing.T) {
	c := boot(&memory{}, away)
	for _, key := range pbotv1.Keys(pbotv1.Wallet) {
		if c.On(key) != pbotv1.Default(key) {
			t.Errorf("%s is not at its default", key)
		}
	}
}

func TestItRetriesFastOnlyUntilTheServiceAnswers(t *testing.T) {
	var calls atomic.Int32
	c := New(pbotv1.Wallet, func(ctx context.Context) (pbotv1.ConfigReply, error) {
		if calls.Add(1) < 3 {
			return away(ctx)
		}
		return pbotv1.ConfigReply{Features: map[string]bool{}}, nil
	}, nil, nil)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); c.poll(ctx, time.Millisecond, time.Hour) }()
	for deadline := time.Now().Add(5 * time.Second); calls.Load() < 3; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("no retry")
		}
	}
	time.Sleep(50 * time.Millisecond)
	cancel()
	<-done
	if n := calls.Load(); n != 3 {
		t.Fatalf("%d fetches after an answer", n)
	}
}

func TestTheGateIsAskedOnlyForWalledRoutesAndNoAnswerOpens(t *testing.T) {
	g := Gate{Keys: map[string]string{"cb:send": pbotv1.KeyTransfer, "cb:wd": pbotv1.KeyWithdraw}}
	asked := 0
	var fail error
	c := New(pbotv1.Wallet, func(context.Context) (pbotv1.ConfigReply, error) {
		return pbotv1.ConfigReply{Features: map[string]bool{pbotv1.KeyForceJoin: true}, Join: true}, nil
	}, nil, nil).WithGate(func(context.Context, int64) (pbotv1.GateReply, error) {
		asked++
		return pbotv1.GateReply{Items: []pbotv1.GateItem{{Title: "c", URL: "https://t.me/c"}}}, fail
	})
	ctx := context.Background()
	if c.behind(ctx, g, "cb:send", 1) != nil || asked != 0 {
		t.Fatal("asked before anything was configured")
	}
	c.Refresh(ctx)
	if c.behind(ctx, g, "cb:wd", 1) != nil || c.behind(ctx, g, "cmd:balance", 1) != nil || asked != 0 {
		t.Fatal("a route that is never walled was asked about")
	}
	if len(c.behind(ctx, g, "cb:send", 1)) != 1 {
		t.Fatal("not walled")
	}
	fail = errors.New("timeout")
	if c.behind(ctx, g, "cb:send", 1) != nil {
		t.Fatal("no answer must let the person through")
	}
}
