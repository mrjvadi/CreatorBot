package docker

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/mrjvadi/agentmanager/internal/runtime"
)

// TestIntegrationLifecycle runs the whole lifecycle against the local daemon.
// It creates, and removes, only its own uniquely named container.
func TestIntegrationLifecycle(t *testing.T) {
	if os.Getenv("AGENT_TEST_DOCKER") != "1" {
		t.Skip("set AGENT_TEST_DOCKER=1 to run against a real Docker daemon")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	c, err := New("")
	if err != nil {
		t.Fatal(err)
	}

	imgs, err := c.Images(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var id string
	for _, im := range imgs {
		for _, d := range im.RepoDigests {
			if strings.HasPrefix(d, "nats@sha256:") {
				id = im.ID
			}
		}
	}
	if id == "" {
		t.Skip("no local nats image")
	}

	var rnd [4]byte
	rand.Read(rnd[:])
	suffix := hex.EncodeToString(rnd[:])
	name := "agentmanager-it-" + suffix
	data := t.TempDir()
	if err := os.Chmod(data, 0o777); err != nil {
		t.Fatal(err)
	}
	spec := runtime.Spec{
		Name:         name,
		Image:        id,
		Labels:       map[string]string{"platform.managed": "true", "agentmanager.it": suffix},
		User:         "65532:65532",
		MemoryBytes:  128 << 20,
		NanoCPUs:     500_000_000,
		PidsLimit:    64,
		Network:      "bridge",
		DataHostPath: data,
		DataPath:     "/data",
		MaxRestarts:  2,
		StopTimeout:  5 * time.Second,
	}

	t.Cleanup(func() {
		cctx, cc := context.WithTimeout(context.Background(), 30*time.Second)
		defer cc()
		if err := c.Remove(cctx, name); err != nil && !errors.Is(err, runtime.ErrNotFound) {
			t.Errorf("cleanup remove: %v", err)
		}
	})

	cid, err := c.Create(ctx, spec)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Create(ctx, spec); !errors.Is(err, runtime.ErrConflict) {
		t.Errorf("second create: %v", err)
	}

	st, err := c.Inspect(ctx, name)
	if err != nil {
		t.Fatal(err)
	}
	if st.ID != cid || st.Name != name || st.Status != "created" || st.MemoryBytes != 128<<20 || st.Image != id {
		t.Errorf("created state = %+v", st)
	}
	if !st.StartedAt.IsZero() {
		t.Errorf("never started but StartedAt = %v", st.StartedAt)
	}

	if err := c.Start(ctx, cid); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(15 * time.Second)
	for {
		st, err = c.Inspect(ctx, cid)
		if err != nil {
			t.Fatal(err)
		}
		if st.Status == "running" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("not running after 15s: %+v", st)
		}
		time.Sleep(200 * time.Millisecond)
	}
	if st.StartedAt.IsZero() {
		t.Error("running but StartedAt is zero")
	}
	if err := c.Start(ctx, cid); err != nil {
		t.Errorf("start of a running container: %v", err)
	}

	list, err := c.List(ctx, "agentmanager.it", suffix)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].ID != cid || list[0].MemoryBytes != 128<<20 {
		t.Errorf("list = %+v", list)
	}

	// Rename, as an upgrade moves the old container aside while it runs.
	if err := c.Rename(ctx, cid, name+"-prev"); err != nil {
		t.Fatalf("rename: %v", err)
	}
	if st, err = c.Inspect(ctx, name+"-prev"); err != nil || st.ID != cid || st.Name != name+"-prev" || st.Status != "running" {
		t.Errorf("after rename: %+v, %v", st, err)
	}
	if _, err := c.Inspect(ctx, name); !errors.Is(err, runtime.ErrNotFound) {
		t.Errorf("old name after rename: %v", err)
	}
	if err := c.Rename(ctx, "agentmanager-it-no-such", name); !errors.Is(err, runtime.ErrNotFound) {
		t.Errorf("rename of a missing container: %v", err)
	}
	if err := c.Rename(ctx, cid, name+"-prev2"); err != nil {
		t.Fatal(err)
	}
	if err := c.Rename(ctx, cid, name); err != nil {
		t.Fatal(err)
	}

	if err := c.Stop(ctx, cid, 5*time.Second); err != nil {
		t.Fatal(err)
	}
	if err := c.Stop(ctx, cid, 5*time.Second); err != nil {
		t.Errorf("stop of a stopped container: %v", err)
	}
	if st, _ = c.Inspect(ctx, cid); st.Status != "exited" {
		t.Errorf("after stop: %+v", st)
	}

	if err := c.Remove(ctx, cid); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Inspect(ctx, cid); !errors.Is(err, runtime.ErrNotFound) {
		t.Errorf("inspect after remove: %v", err)
	}
}
