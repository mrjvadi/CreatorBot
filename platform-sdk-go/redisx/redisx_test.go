package redisx_test

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/mrjvadi/platform-sdk-go/redisx"
)

// Tests run against a real server: REDIS_TEST_URL if set, else a
// redis-server started on a free port for the test's lifetime, else skip.
func serverURL(t *testing.T) string {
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
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if c, err := redisx.Open(context.Background(), url, "probe"); err == nil {
			_ = c.Close()
			return url
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("redis-server did not come up")
	return ""
}

func open(t *testing.T, ns string) *redisx.Client {
	t.Helper()
	c, err := redisx.Open(context.Background(), serverURL(t), ns)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

// unique keeps a run apart from the keys an earlier one left on a shared
// server (REDIS_TEST_URL).
func unique(ns string) string { return fmt.Sprintf("%s-%d", ns, time.Now().UnixNano()) }

func TestOpenValidates(t *testing.T) {
	if _, err := redisx.Open(context.Background(), "redis://127.0.0.1:1/0", ""); err == nil {
		t.Fatal("empty namespace accepted")
	}
	if _, err := redisx.Open(context.Background(), "not a url", "x"); err == nil {
		t.Fatal("bad url accepted")
	}
	if _, err := redisx.Open(context.Background(), "redis://127.0.0.1:1/0", "x"); err == nil {
		t.Fatal("unreachable server accepted")
	}
}

func TestStringsAndNamespaces(t *testing.T) {
	a := open(t, "svc:a")
	b := open(t, "svc:b")
	ctx := context.Background()

	if _, err := a.Get(ctx, "k"); !errors.Is(err, redisx.ErrNil) {
		t.Fatalf("missing key: %v", err)
	}
	if err := a.Set(ctx, "k", "v", 0); err != nil {
		t.Fatal(err)
	}
	if v, err := a.Get(ctx, "k"); err != nil || v != "v" {
		t.Fatalf("get: %q %v", v, err)
	}
	// The same key name in another namespace is another key.
	if _, err := b.Get(ctx, "k"); !errors.Is(err, redisx.ErrNil) {
		t.Fatalf("namespace leaked: %v", err)
	}
	if a.Key("k") != "svc:a:k" {
		t.Fatalf("key %q", a.Key("k"))
	}
	if err := a.Del(ctx, "k", "nope"); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Get(ctx, "k"); !errors.Is(err, redisx.ErrNil) {
		t.Fatal("not deleted")
	}
	if err := a.Ping(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestSetWithTTL(t *testing.T) {
	c := open(t, "ttl")
	ctx := context.Background()
	if err := c.Set(ctx, "short", "1", time.Second); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Get(ctx, "short"); err != nil {
		t.Fatal("should still be there")
	}
	time.Sleep(1300 * time.Millisecond)
	if _, err := c.Get(ctx, "short"); !errors.Is(err, redisx.ErrNil) {
		t.Fatalf("should have expired: %v", err)
	}
}

func TestCountersAndSum(t *testing.T) {
	c := open(t, unique("ctr"))
	ctx := context.Background()
	for i := 1; i <= 3; i++ {
		n, err := c.Incr(ctx, "m:1", 1, time.Hour)
		if err != nil || n != int64(i) {
			t.Fatalf("incr %d: %d %v", i, n, err)
		}
	}
	if _, err := c.Incr(ctx, "m:2", 5, time.Hour); err != nil {
		t.Fatal(err)
	}
	if n, err := c.Sum(ctx, "m:1", "m:2", "m:missing"); err != nil || n != 8 {
		t.Fatalf("sum: %d %v", n, err)
	}
	if n, err := c.Sum(ctx); err != nil || n != 0 {
		t.Fatalf("empty sum: %d %v", n, err)
	}
}

func TestHash(t *testing.T) {
	c := open(t, unique("h"))
	ctx := context.Background()
	if m, err := c.HGetAll(ctx, "status"); err != nil || len(m) != 0 {
		t.Fatalf("missing hash: %v %v", m, err)
	}
	if err := c.HSet(ctx, "status", map[string]string{"a": "1", "b": "x"}, time.Minute); err != nil {
		t.Fatal(err)
	}
	if err := c.HSet(ctx, "status", map[string]string{"a": "2"}, time.Minute); err != nil {
		t.Fatal(err)
	}
	m, err := c.HGetAll(ctx, "status")
	if err != nil || m["a"] != "2" || m["b"] != "x" {
		t.Fatalf("hash: %v %v", m, err)
	}
	if err := c.HSet(ctx, "status", nil, time.Minute); err != nil {
		t.Fatal("empty hset should be a no-op")
	}
}

func TestGetDelIsAtomicAndSingleUse(t *testing.T) {
	c := open(t, "getdel")
	ctx := context.Background()
	if _, err := c.GetDel(ctx, "nope"); !errors.Is(err, redisx.ErrNil) {
		t.Fatalf("missing key: %v", err)
	}
	if err := c.Set(ctx, "k", "v", time.Minute); err != nil {
		t.Fatal(err)
	}
	wins := make(chan string, 8)
	for i := 0; i < 8; i++ {
		go func() {
			v, err := c.GetDel(ctx, "k")
			if err == nil {
				wins <- v
			} else {
				wins <- ""
			}
		}()
	}
	got := 0
	for i := 0; i < 8; i++ {
		if v := <-wins; v == "v" {
			got++
		}
	}
	if got != 1 {
		t.Fatalf("%d callers got the value, want 1", got)
	}
	if _, err := c.Get(ctx, "k"); !errors.Is(err, redisx.ErrNil) {
		t.Error("key must be gone")
	}
}
