package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	agentv1 "github.com/mrjvadi/platform-contracts/agent/v1"
	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
	"github.com/mrjvadi/platform-sdk-go/natsx"

	"github.com/mrjvadi/agentmanager/internal/agent"
	"github.com/mrjvadi/agentmanager/internal/runtime"
	"github.com/mrjvadi/agentmanager/internal/runtime/fake"
)

const (
	fakeDigest = "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	fakeRef    = "registry.example/uploader@" + fakeDigest
	fakeID     = "sha256:1111111111111111111111111111111111111111111111111111111111111111"
)

func TestIntegrationNATSWithFakeRuntime(t *testing.T) {
	url := startNATS(t)
	root := t.TempDir()
	rt := fake.New()
	rt.AddImage(runtime.Image{ID: fakeID, RepoDigests: []string{fakeRef}})
	s := startStack(t, url, rt, agent.Config{
		ServerID: "s1", Region: "eu", Capacity: 3, AllowedImages: []string{fakeRef},
		DataRoot: root, EnvDir: filepath.Join(t.TempDir(), "env"), Network: "pn", User: "65532:65532",
		DefaultMemoryMB: 256, MaxMemoryMB: 512, MemoryBudgetMB: 2048, CPUs: 1, PidsLimit: 64, MaxRestarts: 5,
		StartupGrace: time.Minute, HealthProbe: false, ChownData: false, TickEvery: 100 * time.Millisecond,
	})
	ctx := context.Background()

	s.flow(t, "s1", "inst1", fakeRef, 5*time.Second, 5*time.Second)

	if _, err := os.Stat(filepath.Join(root, "inst1")); !os.IsNotExist(err) {
		t.Errorf("data dir after teardown: %v", err)
	}

	// A wrong key is an error envelope, not silence.
	bad := agentv1.StatusRequest{Caller: agentv1.Caller{ServiceID: "creator", ServiceKey: "nope"}, Instance: "inst1"}
	_, err := natsx.Request[agentv1.StatusRequest, agentv1.StatusReply](ctx, s.client,
		agentv1.Subject("s1", agentv1.CmdStatus), bad)
	if errorsv1.CodeOf(err) != errorsv1.CodeUnauthenticated {
		t.Errorf("wrong key: code %q (%v), want unauthenticated", errorsv1.CodeOf(err), err)
	}

	// Malformed body is answered as invalid_argument.
	_, err = natsx.Request[string, agentv1.StatusReply](ctx, s.client, agentv1.Subject("s1", agentv1.CmdStatus), "not an object")
	if errorsv1.CodeOf(err) != errorsv1.CodeInvalidArgument {
		t.Errorf("malformed: code %q (%v)", errorsv1.CodeOf(err), err)
	}

	// Another server's subject has no responder here.
	_, err = s.status(ctx, "s2", "inst1")
	if errorsv1.CodeOf(err) != errorsv1.CodeUnavailable {
		t.Errorf("other server: code %q (%v), want unavailable", errorsv1.CodeOf(err), err)
	}
}
