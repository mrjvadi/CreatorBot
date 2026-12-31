package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	agentv1 "github.com/mrjvadi/platform-contracts/agent/v1"
	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
	monitorv1 "github.com/mrjvadi/platform-contracts/monitor/v1"

	"github.com/mrjvadi/monitor/internal/testdb"
)

const (
	loadBots   = 100
	memoryMax  = 64 * 1024 // kB
	loadLength = 20 * time.Second
)

// TestMemoryWith100Bots runs the real binary with a hundred bots that all log
// new errors at every look, and holds it under 64 MB at its peak.
func TestMemoryWith100Bots(t *testing.T) {
	db := testdb.New(t)
	url := testdb.NATS(t)
	bus := connect(t, url, "load")
	var looks, messages atomic.Int64

	telegram := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprintf(w, `{"ok":true,"result":{"message_id":%d}}`, messages.Add(1))
	}))
	t.Cleanup(telegram.Close)
	err := bus.QueueRespond(monitorv1.ObserveSubject("s1"), monitorv1.ObserveQueue, func(context.Context, []byte) (any, error) {
		return errorsv1.Ok(loadReply(int(looks.Add(1)))), nil
	})
	if err != nil {
		t.Fatal(err)
	}

	bin := filepath.Join(t.TempDir(), "monitord")
	if out, err := exec.Command("go", "build", "-trimpath", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("build: %v %s", err, out)
	}
	cmd := exec.Command(bin)
	cmd.Env = append([]string{
		"NATS_URL=" + url, "MONITOR_DSN=" + db.AppDSN,
		"MONITOR_OWNER_ID=42", "MONITOR_BOT_TOKEN=123456:test-token", "TELEGRAM_API_BASE=" + telegram.URL,
		"HEALTH_ADDR=127.0.0.1:0", "HEALTH_TARGETS=walletd=" + telegram.URL,
		"JUDGE_EVERY=200ms", "OBSERVE_EVERY=500ms", "PROBE_EVERY=500ms",
	}, identityEnv("monitor")...)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Signal(syscall.SIGTERM); _ = cmd.Wait() })

	for end := time.Now().Add(loadLength); time.Now().Before(end); time.Sleep(time.Second) {
		if err := bus.Publish(context.Background(), agentv1.SubjHeartbeat, loadBeat()); err != nil {
			t.Fatal(err)
		}
	}
	rss, peak := memory(t, cmd.Process.Pid, "VmRSS:"), memory(t, cmd.Process.Pid, "VmHWM:")
	t.Logf("monitord with %d bots: %d kB resident, %d kB peak, %d observations, %d Telegram calls",
		loadBots, rss, peak, looks.Load(), messages.Load())
	if looks.Load() < 4 || messages.Load() == 0 {
		t.Fatal("the load did not reach monitord")
	}
	if peak > memoryMax {
		t.Fatalf("peak %d kB is over %d kB", peak, memoryMax)
	}
}

func instanceID(i int) string { return fmt.Sprintf("inst:%03d", i) }

func loadBeat() agentv1.Heartbeat {
	hb := agentv1.Heartbeat{Server: "s1", At: time.Now(), MemTotalMB: 8000, MemAvailableMB: 4000, CPUCount: 4}
	for i := range loadBots {
		hb.Instances = append(hb.Instances, agentv1.InstanceStatus{Instance: instanceID(i), Observed: agentv1.ObservedRunning})
	}
	return hb
}

// loadReply is a bad moment: every bot logs five errors of a kilobyte each.
func loadReply(look int) monitorv1.ObserveReply {
	now := time.Now()
	reply := monitorv1.ObserveReply{Server: "s1", At: now, Disk: monitorv1.Disk{TotalMB: 100_000, FreeMB: 50_000}}
	for i := range loadBots {
		c := monitorv1.Container{
			Name: fmt.Sprintf("inst-%024x", i), Kind: monitorv1.KindInstance, Instance: instanceID(i),
			Product: "uploader", Version: "1.0.0", State: "running", Mark: now,
		}
		for k := range 5 {
			c.Events = append(c.Events, monitorv1.LogEvent{
				Kind: monitorv1.EventError, Message: fmt.Sprintf("job %c failed", 'a'+k+(look%3)*5),
				Error: strings.Repeat("upstream refused ", 60), Count: 1, First: now, Last: now,
			})
		}
		reply.Containers = append(reply.Containers, c)
	}
	return reply
}

func memory(t *testing.T, pid int, field string) int {
	t.Helper()
	raw, err := os.ReadFile(fmt.Sprintf("/proc/%d/status", pid))
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(raw), "\n") {
		if f := strings.Fields(line); len(f) > 1 && f[0] == field {
			n, _ := strconv.Atoi(f[1])
			return n
		}
	}
	t.Fatal("no " + field)
	return 0
}
