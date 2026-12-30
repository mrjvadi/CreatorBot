// Package status is what "how is the bot doing right now" means: updates in
// flight, whether Telegram is rate-limiting us, the last error, and what the
// process costs in CPU and memory.
//
// The bot writes; the panel reads. They may be different replicas, so the
// snapshot goes through Redis (G-21): a heartbeat hash with a short TTL — a
// bot that stops heartbeating disappears from the panel within half a
// minute, which is exactly the news the panel should carry — and per-minute
// counters for throughput. Nothing here is authoritative business data; if
// Redis is away the bot keeps serving and the panel says "no signal".
package status

import (
	"context"
	"errors"
	"fmt"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/mrjvadi/platform-sdk-go/redisx"
)

// Keys under the instance namespace.
const (
	keyStatus  = "status" // hash, the heartbeat
	keyUpdate  = "upd:"   // + unix minute: updates handled that minute
	keyLimit   = "rl:"    // + unix minute: 429s that minute
	heartbeat  = 5 * time.Second
	statusTTL  = 30 * time.Second
	counterTTL = 2 * time.Hour
)

// Collector gathers and publishes.
type Collector struct {
	redis   *redisx.Client // nil: in-process only (tests, or Redis unset)
	now     func() time.Time
	version string
	started time.Time

	inFlight   atomic.Int64
	handled    atomic.Int64 // since start
	lastUpdate atomic.Int64 // unix seconds
	retryUntil atomic.Int64 // unix seconds; 0 when not limited
	limited    atomic.Int64 // 429s since start

	errMu   sync.Mutex
	lastErr string
	errAt   time.Time

	// cpu sampling
	cpuMu       sync.Mutex
	lastTicks   uint64
	lastSample  time.Time
	cpuPercent  float64
	rssBytes    uint64
	ticksPerSec float64
}

// New builds a collector. redis may be nil.
func New(r *redisx.Client, version string, now func() time.Time) *Collector {
	if now == nil {
		now = time.Now
	}
	c := &Collector{redis: r, now: now, version: version, started: now(), ticksPerSec: 100}
	c.sampleProcess() // prime the CPU delta
	return c
}

// ── what the bot reports ───────────────────────────────────────────────────

// Begin marks one update as in flight and counts it. The returned func ends
// it; call it with defer.
func (c *Collector) Begin(ctx context.Context) func() {
	c.inFlight.Add(1)
	c.handled.Add(1)
	c.lastUpdate.Store(c.now().Unix())
	if c.redis != nil {
		_, _ = c.redis.Incr(ctx, keyUpdate+minute(c.now()), 1, counterTTL)
	}
	return func() { c.inFlight.Add(-1) }
}

// RateLimited records a 429 from Telegram and how long it asked us to wait.
func (c *Collector) RateLimited(ctx context.Context, retryAfter time.Duration) {
	c.limited.Add(1)
	until := c.now().Add(retryAfter).Unix()
	if until > c.retryUntil.Load() {
		c.retryUntil.Store(until)
	}
	if c.redis != nil {
		_, _ = c.redis.Incr(ctx, keyLimit+minute(c.now()), 1, counterTTL)
	}
}

// Error records the most recent thing that went wrong. Not every error —
// a user who blocked the bot is not the bot's problem — only what the
// caller decided an operator should see.
func (c *Collector) Error(err error) {
	if err == nil {
		return
	}
	c.errMu.Lock()
	c.lastErr, c.errAt = err.Error(), c.now()
	c.errMu.Unlock()
}

// ── heartbeat ──────────────────────────────────────────────────────────────

// Run publishes the heartbeat until ctx ends. With no Redis it only samples
// the process, so Snapshot still has numbers.
func (c *Collector) Run(ctx context.Context) {
	t := time.NewTicker(heartbeat)
	defer t.Stop()
	for {
		c.sampleProcess()
		c.publish(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (c *Collector) publish(ctx context.Context) {
	if c.redis == nil {
		return
	}
	_ = c.redis.HSet(ctx, keyStatus, c.fields(), statusTTL)
}

func (c *Collector) fields() map[string]string {
	c.errMu.Lock()
	lastErr, errAt := c.lastErr, c.errAt
	c.errMu.Unlock()
	c.cpuMu.Lock()
	cpu, rss := c.cpuPercent, c.rssBytes
	c.cpuMu.Unlock()
	host, _ := os.Hostname()
	f := map[string]string{
		"version":     c.version,
		"host":        host,
		"pid":         strconv.Itoa(os.Getpid()),
		"started_at":  strconv.FormatInt(c.started.Unix(), 10),
		"seen_at":     strconv.FormatInt(c.now().Unix(), 10),
		"in_flight":   strconv.FormatInt(c.inFlight.Load(), 10),
		"handled":     strconv.FormatInt(c.handled.Load(), 10),
		"last_update": strconv.FormatInt(c.lastUpdate.Load(), 10),
		"retry_until": strconv.FormatInt(c.retryUntil.Load(), 10),
		"limited":     strconv.FormatInt(c.limited.Load(), 10),
		"cpu_percent": strconv.FormatFloat(cpu, 'f', 1, 64),
		"rss_bytes":   strconv.FormatUint(rss, 10),
		"goroutines":  strconv.Itoa(runtime.NumGoroutine()),
		"go":          runtime.Version(),
		"last_error":  lastErr,
	}
	if !errAt.IsZero() {
		f["last_error_at"] = strconv.FormatInt(errAt.Unix(), 10)
	}
	return f
}

// ── process ────────────────────────────────────────────────────────────────

// sampleProcess reads CPU time and RSS from /proc. Off Linux (or in a
// container without /proc) it falls back to the Go runtime's own numbers,
// which know memory but not CPU.
func (c *Collector) sampleProcess() {
	c.cpuMu.Lock()
	defer c.cpuMu.Unlock()
	now := c.now()
	if ticks, rss, ok := readProc(); ok {
		if !c.lastSample.IsZero() {
			if dt := now.Sub(c.lastSample).Seconds(); dt > 0 && ticks >= c.lastTicks {
				c.cpuPercent = float64(ticks-c.lastTicks) / c.ticksPerSec / dt * 100
			}
		}
		c.lastTicks, c.lastSample, c.rssBytes = ticks, now, rss
		return
	}
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	c.rssBytes = m.Sys
	c.lastSample = now
}

// readProc returns (utime+stime in clock ticks, RSS in bytes).
func readProc() (ticks uint64, rss uint64, ok bool) {
	stat, err := os.ReadFile("/proc/self/stat")
	if err != nil {
		return 0, 0, false
	}
	// The command name is in parentheses and may contain spaces; fields
	// are counted after the closing one.
	s := string(stat)
	i := strings.LastIndexByte(s, ')')
	if i < 0 {
		return 0, 0, false
	}
	fields := strings.Fields(s[i+1:])
	if len(fields) < 13 {
		return 0, 0, false
	}
	// fields[0] is state (field 3 in proc(5)); utime is field 14, stime 15.
	ut, err1 := strconv.ParseUint(fields[11], 10, 64)
	st, err2 := strconv.ParseUint(fields[12], 10, 64)
	if err1 != nil || err2 != nil {
		return 0, 0, false
	}
	statm, err := os.ReadFile("/proc/self/statm")
	if err == nil {
		if f := strings.Fields(string(statm)); len(f) >= 2 {
			if pages, err := strconv.ParseUint(f[1], 10, 64); err == nil {
				rss = pages * uint64(os.Getpagesize()) //nolint:gosec // the page size is a small positive number
			}
		}
	}
	return ut + st, rss, true
}

// ── what the panel reads ───────────────────────────────────────────────────

// Snapshot is the bot as last heard from.
type Snapshot struct {
	Signal      bool      `json:"signal"` // false: no heartbeat within TTL
	Version     string    `json:"version"`
	Host        string    `json:"host"`
	PID         int       `json:"pid"`
	StartedAt   time.Time `json:"started_at"`
	SeenAt      time.Time `json:"seen_at"`
	UptimeS     int64     `json:"uptime_s"`
	InFlight    int64     `json:"in_flight"`
	Handled     int64     `json:"handled"`
	LastUpdate  time.Time `json:"last_update"`
	UpdatesMin  int64     `json:"updates_last_minute"`
	UpdatesHour int64     `json:"updates_last_hour"`

	RateLimited bool      `json:"rate_limited"`
	RetryUntil  time.Time `json:"retry_until"`
	LimitsHour  int64     `json:"limits_last_hour"`
	LimitsTotal int64     `json:"limits_total"`
	LastError   string    `json:"last_error"`
	LastErrorAt time.Time `json:"last_error_at"`
	CPUPercent  float64   `json:"cpu_percent"`
	RSSBytes    uint64    `json:"rss_bytes"`
	Goroutines  int       `json:"goroutines"`
	GoVersion   string    `json:"go_version"`
}

// Snapshot reads the heartbeat and counters from Redis. Without Redis it
// reports this process, which is right when panel and bot are one process.
func (c *Collector) Snapshot(ctx context.Context) (Snapshot, error) {
	var f map[string]string
	if c.redis != nil {
		var err error
		if f, err = c.redis.HGetAll(ctx, keyStatus); err != nil {
			return Snapshot{}, err
		}
		if len(f) == 0 {
			return Snapshot{Signal: false}, nil
		}
	} else {
		c.sampleProcess()
		f = c.fields()
	}
	s := Snapshot{Signal: true, Version: f["version"], Host: f["host"], GoVersion: f["go"], LastError: f["last_error"]}
	s.PID, _ = strconv.Atoi(f["pid"])
	s.StartedAt = unix(f["started_at"])
	s.SeenAt = unix(f["seen_at"])
	s.LastUpdate = unix(f["last_update"])
	s.LastErrorAt = unix(f["last_error_at"])
	s.RetryUntil = unix(f["retry_until"])
	s.InFlight, _ = strconv.ParseInt(f["in_flight"], 10, 64)
	s.Handled, _ = strconv.ParseInt(f["handled"], 10, 64)
	s.LimitsTotal, _ = strconv.ParseInt(f["limited"], 10, 64)
	s.CPUPercent, _ = strconv.ParseFloat(f["cpu_percent"], 64)
	s.RSSBytes, _ = strconv.ParseUint(f["rss_bytes"], 10, 64)
	s.Goroutines, _ = strconv.Atoi(f["goroutines"])
	now := c.now()
	if !s.StartedAt.IsZero() {
		s.UptimeS = int64(now.Sub(s.StartedAt).Seconds())
	}
	s.RateLimited = !s.RetryUntil.IsZero() && s.RetryUntil.After(now)
	if !s.RateLimited {
		s.RetryUntil = time.Time{}
	}

	if c.redis != nil {
		var err error
		if s.UpdatesMin, err = c.redis.Sum(ctx, keyUpdate+minute(now)); err != nil {
			return s, err
		}
		hour := make([]string, 0, 60)
		limits := make([]string, 0, 60)
		for i := 0; i < 60; i++ {
			m := minute(now.Add(-time.Duration(i) * time.Minute))
			hour = append(hour, keyUpdate+m)
			limits = append(limits, keyLimit+m)
		}
		if s.UpdatesHour, err = c.redis.Sum(ctx, hour...); err != nil {
			return s, err
		}
		if s.LimitsHour, err = c.redis.Sum(ctx, limits...); err != nil {
			return s, err
		}
	} else {
		s.UpdatesHour, s.UpdatesMin = s.Handled, 0
		s.LimitsHour = s.LimitsTotal
	}
	return s, nil
}

func minute(t time.Time) string { return strconv.FormatInt(t.Unix()/60, 10) }

func unix(s string) time.Time {
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n == 0 {
		return time.Time{}
	}
	return time.Unix(n, 0).UTC()
}

// Describe is a one-line summary for logs.
func (s Snapshot) Describe() string {
	if !s.Signal {
		return "no signal"
	}
	return fmt.Sprintf("in_flight=%d upd/min=%d cpu=%.1f%% rss=%dMB limited=%v", s.InFlight, s.UpdatesMin, s.CPUPercent, s.RSSBytes>>20, s.RateLimited)
}

// ErrNoSignal is what a panel may show when the bot has not heartbeat.
var ErrNoSignal = errors.New("status: no heartbeat from the bot")
