package main

import (
	"context"
	"io"
	"log/slog"
	"net"
	"os/exec"
	"strconv"
	"sync"
	"testing"
	"time"

	agentv1 "github.com/mrjvadi/platform-contracts/agent/v1"
	"github.com/mrjvadi/platform-sdk-go/natsx"

	"github.com/mrjvadi/agentmanager/internal/agent"
	"github.com/mrjvadi/agentmanager/internal/auth"
	"github.com/mrjvadi/agentmanager/internal/runtime"
)

const testSecret = "test-master-secret"

func quietLog() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

// startNATS runs a throwaway nats-server on a free port, or skips.
func startNATS(t *testing.T) string {
	t.Helper()
	bin, err := exec.LookPath("nats-server")
	if err != nil {
		t.Skip("nats-server is not on PATH")
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	l.Close()
	cmd := exec.Command(bin, "-a", "127.0.0.1", "-p", strconv.Itoa(port))
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	url := "nats://127.0.0.1:" + strconv.Itoa(port)
	deadline := time.Now().Add(10 * time.Second)
	for {
		c, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), time.Second)
		if err == nil {
			c.Close()
			return url
		}
		if time.Now().After(deadline) {
			t.Fatal("nats-server did not start")
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// stack is a running agentd (minus the process): the real serve and tick code
// on a real NATS server, with whatever runtime the test gives it.
type stack struct {
	client *natsx.Conn
	agent  *agent.Agent

	mu  sync.Mutex
	hbs []agentv1.Heartbeat
}

func startStack(t *testing.T, natsURL string, rt runtime.Runtime, cfg agent.Config) *stack {
	t.Helper()
	log := quietLog()
	ag, err := agent.New(cfg, agent.Deps{Runtime: rt, Auth: auth.New(testSecret, "creator"), Logger: log})
	if err != nil {
		t.Fatal(err)
	}
	srvConn, err := natsx.Connect(natsURL, "agentd-test", log)
	if err != nil {
		t.Fatal(err)
	}
	client, err := natsx.Connect(natsURL, "creator-test", log)
	if err != nil {
		t.Fatal(err)
	}
	s := &stack{client: client, agent: ag}
	if err := client.QueueRespond(agentv1.SubjHeartbeat, "test", func(_ context.Context, body []byte) (any, error) {
		hb, err := natsx.Decode[agentv1.Heartbeat](body)
		if err == nil {
			s.mu.Lock()
			s.hbs = append(s.hbs, hb)
			s.mu.Unlock()
		}
		return nil, nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := serve(srvConn, ag, cfg.ServerID, log); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		tickLoop(ctx, ag, srvConn, cfg.TickEvery, log)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
		srvConn.Close()
		ag.Close()
		client.Close()
	})
	return s
}

func (s *stack) caller() agentv1.Caller {
	return agentv1.Caller{ServiceID: "creator", ServiceKey: auth.ComputeServiceKey(testSecret, "creator")}
}

// heartbeatWith waits for a heartbeat that satisfies ok.
func (s *stack) heartbeatWith(t *testing.T, within time.Duration, ok func(agentv1.Heartbeat) bool) agentv1.Heartbeat {
	t.Helper()
	deadline := time.Now().Add(within)
	for time.Now().Before(deadline) {
		s.mu.Lock()
		for i := len(s.hbs) - 1; i >= 0; i-- {
			if ok(s.hbs[i]) {
				hb := s.hbs[i]
				s.mu.Unlock()
				return hb
			}
		}
		s.mu.Unlock()
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("no matching heartbeat within %s", within)
	return agentv1.Heartbeat{}
}

func (s *stack) status(ctx context.Context, server, instance string) (agentv1.StatusReply, error) {
	return natsx.Request[agentv1.StatusRequest, agentv1.StatusReply](ctx, s.client,
		agentv1.Subject(server, agentv1.CmdStatus), agentv1.StatusRequest{Caller: s.caller(), Instance: instance})
}

// waitStatus polls until the instance is in want.
func (s *stack) waitStatus(t *testing.T, server, instance string, want agentv1.Observed, within time.Duration) agentv1.StatusReply {
	t.Helper()
	deadline := time.Now().Add(within)
	var last agentv1.StatusReply
	for time.Now().Before(deadline) {
		st, err := s.status(context.Background(), server, instance)
		if err != nil {
			t.Fatalf("status: %v", err)
		}
		if st.Observed == want {
			return st
		}
		last = st
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("instance %s: want %s within %s, last %s (%s)", instance, want, within, last.Observed, last.Reason)
	return last
}

// flow runs the whole lifecycle through NATS and is shared by the fake and
// the real-Docker test.
func (s *stack) flow(t *testing.T, server, instance, ref string, runWithin, goneWithin time.Duration, mid ...func()) {
	t.Helper()
	ctx := context.Background()
	req := agentv1.ProvisionRequest{
		Caller: s.caller(), Key: "k-" + instance, Instance: instance, Server: server, ArtifactRef: ref,
		Owner: "tg:42", Product: "uploader", Version: "1.0.0", Subscription: "sub-1",
		PlatformSlots: 1, Title: "x", MemoryMB: 128,
	}
	prov := agentv1.Subject(server, agentv1.CmdProvision)

	rep, err := natsx.Request[agentv1.ProvisionRequest, agentv1.ProvisionReply](ctx, s.client, prov, req)
	if err != nil {
		t.Fatalf("provision: %v", err)
	}
	if rep.Instance != instance || rep.Observed != agentv1.ObservedProvisioning || rep.Duplicate {
		t.Fatalf("provision reply = %+v", rep)
	}

	s.waitStatus(t, server, instance, agentv1.ObservedRunning, runWithin)

	hb := s.heartbeatWith(t, 10*time.Second, func(h agentv1.Heartbeat) bool {
		for _, in := range h.Instances {
			if in.Instance == instance && in.Observed == agentv1.ObservedRunning {
				return true
			}
		}
		return false
	})
	if err := hb.Validate(); err != nil {
		t.Errorf("heartbeat invalid: %v", err)
	}
	if hb.Server != server || !hb.Holds(ref) || hb.Used < 1 {
		t.Errorf("heartbeat = %+v", hb)
	}

	dup, err := natsx.Request[agentv1.ProvisionRequest, agentv1.ProvisionReply](ctx, s.client, prov, req)
	if err != nil || !dup.Duplicate {
		t.Fatalf("repeated provision = %+v, %v; want duplicate", dup, err)
	}

	for _, f := range mid {
		f()
	}

	td := agentv1.TeardownRequest{Caller: s.caller(), Key: "t-" + instance, Instance: instance}
	trep, err := natsx.Request[agentv1.TeardownRequest, agentv1.TeardownReply](ctx, s.client,
		agentv1.Subject(server, agentv1.CmdTeardown), td)
	if err != nil {
		t.Fatalf("teardown: %v", err)
	}
	if trep.Observed != agentv1.ObservedStopped && trep.Observed != agentv1.ObservedGone {
		t.Fatalf("teardown reply = %+v", trep)
	}
	s.waitStatus(t, server, instance, agentv1.ObservedGone, goneWithin)
}

func testAuth() *auth.Authorizer { return auth.New(testSecret, "creator") }
