package status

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

func redisURL(t *testing.T) string {
	t.Helper()
	if u := os.Getenv("REDIS_TEST_URL"); u != "" {
		return u
	}
	bin, err := exec.LookPath("redis-server")
	if err != nil {
		t.Skip("no redis")
	}
	l, _ := net.Listen("tcp", "127.0.0.1:0")
	port := l.Addr().(*net.TCPAddr).Port
	_ = l.Close()
	cmd := exec.Command(bin, "--port", fmt.Sprint(port), "--save", "", "--appendonly", "no", "--loglevel", "warning")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _, _ = cmd.Process.Wait() })
	url := fmt.Sprintf("redis://127.0.0.1:%d/0", port)
	for i := 0; i < 100; i++ {
		if c, err := redisx.Open(context.Background(), url, "probe"); err == nil {
			_ = c.Close()
			return url
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("redis did not start")
	return ""
}

func TestInProcessSnapshot(t *testing.T) {
	now := time.Date(2026, 9, 21, 12, 0, 0, 0, time.UTC)
	c := New(nil, "v1", func() time.Time { return now })
	done := c.Begin(context.Background())
	c.RateLimited(context.Background(), 30*time.Second)
	c.Error(errors.New("boom"))
	s, err := c.Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !s.Signal || s.InFlight != 1 || s.Handled != 1 || !s.RateLimited || s.LastError != "boom" || s.Version != "v1" || s.LimitsTotal != 1 {
		t.Fatalf("%+v", s)
	}
	if s.RSSBytes == 0 || s.Goroutines == 0 || s.GoVersion == "" {
		t.Fatalf("process numbers missing: %+v", s)
	}
	done()
	now = now.Add(time.Minute)
	s, _ = c.Snapshot(context.Background())
	if s.InFlight != 0 || s.RateLimited || !s.RetryUntil.IsZero() || s.UptimeS != 60 {
		t.Fatalf("after: %+v", s)
	}
}

func TestRedisRoundTrip(t *testing.T) {
	r, err := redisx.Open(context.Background(), redisURL(t), "uploader:test")
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	ctx := context.Background()
	now := time.Now()
	bot := New(r, "v2", func() time.Time { return now })

	// The panel side, with its own collector, sees nothing until the bot
	// heartbeats.
	panel := New(r, "", func() time.Time { return now })
	if s, err := panel.Snapshot(ctx); err != nil || s.Signal {
		t.Fatalf("before heartbeat: %+v %v", s, err)
	}

	for i := 0; i < 3; i++ {
		bot.Begin(ctx)()
	}
	bot.RateLimited(ctx, 10*time.Second)
	bot.Error(errors.New("telegram: 500"))
	bot.publish(ctx)

	s, err := panel.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !s.Signal || s.Version != "v2" || s.Handled != 3 || s.UpdatesMin != 3 || s.UpdatesHour != 3 || s.LimitsHour != 1 || !s.RateLimited || s.LastError != "telegram: 500" || s.PID != os.Getpid() {
		t.Fatalf("%+v", s)
	}
	// A minute later the rate limit has passed and the counter is in the
	// hour but not the minute.
	now = now.Add(61 * time.Second)
	s, _ = panel.Snapshot(ctx)
	if s.RateLimited || s.UpdatesMin != 0 || s.UpdatesHour != 3 {
		t.Fatalf("later: %+v", s)
	}
}

func TestReadProc(t *testing.T) {
	if _, err := os.Stat("/proc/self/stat"); err != nil {
		t.Skip("no /proc")
	}
	ticks, rss, ok := readProc()
	if !ok || rss == 0 {
		t.Fatalf("readProc: %d %d %v", ticks, rss, ok)
	}
}
