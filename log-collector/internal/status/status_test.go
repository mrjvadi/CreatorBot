package status

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/mrjvadi/creatorbot/shared/pkg/logger"
)

// Negative: sender clock never decides liveness; zero/future started_at is
// unknown, not 1970 uptime.
func TestHeartbeatClampsSenderClock(t *testing.T) {
	m := NewMonitor()
	data, _ := json.Marshal(logger.HeartbeatEvent{
		Service: "walletd", Timestamp: time.Now().Add(72 * time.Hour).Unix(), StartedAt: 0,
	})
	m.Handle(data)
	seen, ok := m.LastSeen("walletd")
	if !ok || time.Since(seen) > time.Minute {
		t.Fatalf("lastSeen from sender clock: %v", seen)
	}
	if started, _ := m.StartedAt("walletd"); !started.IsZero() {
		t.Fatalf("startedAt not unknown: %v", started)
	}
	data, _ = json.Marshal(logger.HeartbeatEvent{Service: "", Timestamp: 1})
	m.Handle(data) // dropped, no panic
	if humanizeDuration(-time.Hour) != "0 ثانیه" {
		t.Fatal("negative duration not clamped")
	}
}
