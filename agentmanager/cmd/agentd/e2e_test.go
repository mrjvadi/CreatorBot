package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	agentv1 "github.com/mrjvadi/platform-contracts/agent/v1"
	productv1 "github.com/mrjvadi/platform-contracts/product/v1"
	"github.com/mrjvadi/platform-sdk-go/natsx"

	"github.com/mrjvadi/agentmanager/internal/agent"
	"github.com/mrjvadi/agentmanager/internal/docker"
	"github.com/mrjvadi/agentmanager/internal/runtime"
)

// TestE2EDocker runs the same flow against the local Docker daemon with a
// real container. It touches only the container it creates (named after a
// random instance id) and removes it on every path.
func TestE2EDocker(t *testing.T) {
	if os.Getenv("AGENT_TEST_DOCKER") != "1" {
		t.Skip("set AGENT_TEST_DOCKER=1 to run against a real Docker daemon")
	}
	url := startNATS(t)
	eng, err := docker.New("")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	out, err := exec.CommandContext(ctx, "docker", "image", "inspect", "-f", "{{.Id}}", "nats:2.10-alpine").Output()
	if err != nil {
		t.Skip("nats:2.10-alpine is not on this machine")
	}
	wantID := strings.TrimSpace(string(out))
	imgs, err := eng.Images(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var ref string
	for _, im := range imgs {
		if im.ID == wantID && len(im.RepoDigests) > 0 {
			ref = im.RepoDigests[0]
		}
	}
	if ref == "" {
		t.Skip("nats:2.10-alpine has no RepoDigest")
	}

	var rnd [4]byte
	_, _ = rand.Read(rnd[:])
	instance := "inst:e2e_" + hex.EncodeToString(rnd[:])
	name := agent.LocalName(instance)
	t.Cleanup(func() {
		_ = exec.Command("docker", "rm", "-f", "-v", name).Run()
	})

	root := t.TempDir()
	if err := os.Chmod(root, 0o777); err != nil {
		t.Fatal(err)
	}
	s := startStack(t, url, eng, agent.Config{
		ServerID: "e2e", Region: "test", Capacity: 2, AllowedImages: []string{ref},
		DataRoot: root, EnvDir: filepath.Join(t.TempDir(), "env"), Network: "agent-test-net", User: "65532:65532",
		DefaultMemoryMB: 128, MaxMemoryMB: 128, MemoryBudgetMB: 256, CPUs: 0.5, PidsLimit: 64, MaxRestarts: 2,
		StartupGrace: time.Minute, HealthProbe: false, ChownData: false, TickEvery: time.Second,
	})

	s.flow(t, "e2e", instance, ref, 20*time.Second, 40*time.Second, func() {
		const newURL = "https://bot.example.com"
		dataDir := filepath.Join(root, name)
		marker := filepath.Join(dataDir, "marker.txt")
		if err := os.WriteFile(marker, []byte("keep"), 0o666); err != nil {
			t.Fatal(err)
		}
		before, err := eng.Inspect(ctx, name)
		if err != nil {
			t.Fatal(err)
		}
		rep, err := natsx.Request[agentv1.ReconfigureRequest, agentv1.ReconfigureReply](ctx, s.client,
			agentv1.Subject("e2e", agentv1.CmdReconfigure),
			agentv1.ReconfigureRequest{Caller: s.caller(), Key: "r-" + instance, Instance: instance, PublicURL: newURL})
		if err != nil || rep.Observed != agentv1.ObservedProvisioning || rep.Duplicate {
			t.Fatalf("reconfigure = %+v, %v", rep, err)
		}
		deadline := time.Now().Add(60 * time.Second)
		var after runtime.State
		for {
			after, err = eng.Inspect(ctx, name)
			if err == nil && after.ID != before.ID && after.Status == "running" {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("container not recreated: %+v, %v", after, err)
			}
			time.Sleep(200 * time.Millisecond)
		}
		env := map[string]string{}
		for _, kv := range after.Env {
			k, v, _ := strings.Cut(kv, "=")
			env[k] = v
		}
		if env[productv1.EnvPublicURL] != newURL || env[productv1.EnvPublicAddr] != ":8082" {
			t.Errorf("env after reconfigure: url=%q addr=%q", env[productv1.EnvPublicURL], env[productv1.EnvPublicAddr])
		}
		if after.Image != before.Image || after.MemoryBytes != before.MemoryBytes ||
			after.Labels[agent.LabelPublicURL] != newURL || after.Labels[agent.LabelProvisionKey] != before.Labels[agent.LabelProvisionKey] {
			t.Errorf("spec drifted: before %+v after %+v", before.Labels, after.Labels)
		}
		if b, err := os.ReadFile(marker); err != nil || string(b) != "keep" {
			t.Errorf("data marker lost: %v", err)
		}
	})

	if out, _ := exec.Command("docker", "ps", "-a", "-q", "--filter", "name="+name).Output(); strings.TrimSpace(string(out)) != "" {
		t.Errorf("container %s still exists", name)
	}
	if _, err := os.Stat(filepath.Join(root, name)); !os.IsNotExist(err) {
		t.Errorf("data dir still there: %v", err)
	}
}
