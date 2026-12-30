package botkit

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mrjvadi/platform-sdk-go/redisx"
)

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *clock) add(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

// redis-server like redisx's tests: REDIS_TEST_URL, else a local server, else skip.
func redisURL(t *testing.T) string {
	t.Helper()
	if u := os.Getenv("REDIS_TEST_URL"); u != "" {
		return u
	}
	bin, err := exec.LookPath("redis-server")
	if err != nil {
		t.Skip("REDIS_TEST_URL not set and no redis-server on PATH")
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	_ = l.Close()
	cmd := exec.Command(bin, "--port", fmt.Sprint(port), "--save", "", "--appendonly", "no", "--loglevel", "warning")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _, _ = cmd.Process.Wait() })
	url := fmt.Sprintf("redis://127.0.0.1:%d/0", port)
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if c, err := redisx.Open(context.Background(), url, "probe"); err == nil {
			_ = c.Close()
			return url
		}
	}
	t.Fatal("redis-server did not come up")
	return ""
}

// stores runs fn against the in-memory store and, when available, Redis.
func stores(t *testing.T, fn func(t *testing.T, s Store, clk *clock)) {
	t.Run("mem", func(t *testing.T) {
		clk := &clock{t: time.Unix(1_000_000, 0)}
		fn(t, NewMemStore(clk.now), clk)
	})
	t.Run("redis", func(t *testing.T) {
		c, err := redisx.Open(context.Background(), redisURL(t), "botkit-test-"+strings.ReplaceAll(t.Name(), "/", "-"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = c.Close() })
		// Redis expires in real time: TTL tests use short real TTLs there.
		fn(t, NewRedisStore(c), nil)
	})
}

func TestStateRoundTripAndTTL(t *testing.T) {
	stores(t, func(t *testing.T, s Store, clk *clock) {
		ctx := context.Background()
		ttl := 15 * time.Minute
		if clk == nil {
			ttl = 1100 * time.Millisecond
		}
		st := NewStates(s, "b", ttl)
		if err := st.Set(ctx, 7, "send", map[string]int{"amount": 5}); err != nil {
			t.Fatal(err)
		}
		f, err := st.Get(ctx, 7)
		if err != nil || f.Name != "send" {
			t.Fatalf("get: %+v %v", f, err)
		}
		var d map[string]int
		if err := f.Decode(&d); err != nil || d["amount"] != 5 {
			t.Fatalf("decode: %v %v", d, err)
		}
		// another user and another bot are separate
		if _, err := st.Get(ctx, 8); !errors.Is(err, ErrExpired) {
			t.Errorf("other user saw the flow: %v", err)
		}
		if _, err := NewStates(s, "other", ttl).Get(ctx, 7); !errors.Is(err, ErrExpired) {
			t.Errorf("other bot saw the flow: %v", err)
		}
		if clk != nil {
			clk.add(ttl - time.Second)
			if _, err := st.Get(ctx, 7); err != nil {
				t.Errorf("expired early: %v", err)
			}
			clk.add(2 * time.Second)
		} else {
			time.Sleep(ttl + 1100*time.Millisecond)
		}
		if _, err := st.Get(ctx, 7); !errors.Is(err, ErrExpired) {
			t.Errorf("stale flow still readable: %v", err)
		}
	})
}

func TestDefaultTTLs(t *testing.T) {
	if NewStates(NewMemStore(nil), "b", 0).ttl != 15*time.Minute {
		t.Error("state default TTL must be 15m")
	}
}

func TestTakeIsSingleUseUnderConcurrency(t *testing.T) {
	stores(t, func(t *testing.T, s Store, _ *clock) {
		ctx := context.Background()
		st := NewStates(s, "b", time.Minute)
		for round := 0; round < 20; round++ {
			if err := st.Set(ctx, 1, "confirm", map[string]int{"amount": 100}); err != nil {
				t.Fatal(err)
			}
			var won atomic.Int32
			var wg sync.WaitGroup
			start := make(chan struct{})
			for i := 0; i < 16; i++ {
				wg.Add(1)
				go func() {
					defer wg.Done()
					<-start
					if _, err := st.Take(ctx, 1); err == nil {
						won.Add(1)
					} else if !errors.Is(err, ErrExpired) {
						t.Errorf("unexpected %v", err)
					}
				}()
			}
			close(start)
			wg.Wait()
			if won.Load() != 1 {
				t.Fatalf("round %d: %d callers got the flow, want exactly 1", round, won.Load())
			}
		}
	})
}

func TestTokenBoundToUser(t *testing.T) {
	stores(t, func(t *testing.T, s Store, _ *clock) {
		ctx := context.Background()
		tk := NewTokens(s, "b", time.Minute)
		tok, err := tk.Issue(ctx, 10, "transfer", map[string]any{"to": 99, "amount": "5"})
		if err != nil {
			t.Fatal(err)
		}
		if len(tok) != 16 {
			t.Errorf("token %q is %d chars", tok, len(tok))
		}
		if d, err := Data("cf:", tok); err != nil || len(d) > 64 {
			t.Errorf("callback data %q %v", d, err)
		}
		// another user is refused, and the owner's token survives it
		if _, err := tk.Redeem(ctx, 11, tok); !errors.Is(err, ErrWrongUser) {
			t.Fatalf("other user: %v", err)
		}
		r, err := tk.Redeem(ctx, 10, tok)
		if err != nil {
			t.Fatalf("owner after a stranger's attempt: %v", err)
		}
		var p map[string]any
		if err := r.Decode(&p); err != nil || p["to"].(float64) != 99 || r.Action != "transfer" {
			t.Errorf("payload %v action %q %v", p, r.Action, err)
		}
	})
}

func TestTokenSingleUseAndConcurrent(t *testing.T) {
	stores(t, func(t *testing.T, s Store, _ *clock) {
		ctx := context.Background()
		tk := NewTokens(s, "b", time.Minute)
		tok, _ := tk.Issue(ctx, 1, "w", 1)
		var won atomic.Int32
		var wg sync.WaitGroup
		for i := 0; i < 16; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				if _, err := tk.Redeem(ctx, 1, tok); err == nil {
					won.Add(1)
				} else if !errors.Is(err, ErrExpired) {
					t.Errorf("unexpected %v", err)
				}
			}()
		}
		wg.Wait()
		if won.Load() != 1 {
			t.Fatalf("%d redemptions, want 1", won.Load())
		}
		if _, err := tk.Redeem(ctx, 1, tok); !errors.Is(err, ErrExpired) {
			t.Errorf("second use: %v", err)
		}
		if _, err := tk.Redeem(ctx, 1, "nonsense"); !errors.Is(err, ErrExpired) {
			t.Errorf("unknown token: %v", err)
		}
	})
}

func TestTokenExpiresAndRestoreKeepsTheIdempotencyKey(t *testing.T) {
	ctx := context.Background()
	clk := &clock{t: time.Unix(1_000_000, 0)}
	tk := NewTokens(NewMemStore(clk.now), "b", 10*time.Minute)
	tok, _ := tk.Issue(ctx, 1, "w", "x")
	r1, err := tk.Redeem(ctx, 1, tok)
	if err != nil {
		t.Fatal(err)
	}
	if r1.Key != tk.IdemKey(1, tok) || len(r1.Key) != 32 {
		t.Errorf("key %q", r1.Key)
	}
	// the command timed out: give the button back; the retry has the same key
	if err := tk.Restore(ctx, r1); err != nil {
		t.Fatal(err)
	}
	r2, err := tk.Redeem(ctx, 1, tok)
	if err != nil || r2.Key != r1.Key {
		t.Fatalf("retry: %v key %q vs %q", err, r2.Key, r1.Key)
	}
	// a different token (a new confirm screen) is a different command
	tok2, _ := tk.Issue(ctx, 1, "w", "x")
	if tk.IdemKey(1, tok2) == r1.Key {
		t.Error("two tokens share an idempotency key")
	}
	// and it expires
	clk.add(11 * time.Minute)
	if _, err := tk.Redeem(ctx, 1, tok2); !errors.Is(err, ErrExpired) {
		t.Errorf("expired token: %v", err)
	}
}

func TestDataLimit(t *testing.T) {
	if _, err := Data(strings.Repeat("p", 60), "abcdefghijklmnop"); err == nil {
		t.Error("over 64 bytes must be refused")
	}
}
