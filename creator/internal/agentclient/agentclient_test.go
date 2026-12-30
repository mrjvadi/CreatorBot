package agentclient_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os/exec"
	"sync"
	"testing"
	"time"

	agentv1 "github.com/mrjvadi/platform-contracts/agent/v1"
	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
	"github.com/mrjvadi/platform-sdk-go/natsx"

	"github.com/mrjvadi/creator/internal/agentclient"
	"github.com/mrjvadi/creator/internal/instance"
	"github.com/mrjvadi/creator/internal/purchase"
)

// Against a real nats-server and a stub agent on one server's subjects: what
// is tested is the wire, the addressing, and what the answers turn into.

func broker(t *testing.T) string {
	t.Helper()
	bin, err := exec.LookPath("nats-server")
	if err != nil {
		t.Skip("nats-server is not on PATH")
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	cmd := exec.Command(bin, "-a", "127.0.0.1", "-p", fmt.Sprint(port))
	cmd.Stdout, cmd.Stderr = io.Discard, io.Discard
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	url := fmt.Sprintf("nats://127.0.0.1:%d", port)
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		c, err := natsx.Connect(url, "probe", quiet())
		if err == nil {
			c.Close()
			return url
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("nats-server did not come up")
	return ""
}

func quiet() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func dial(t *testing.T, url string) *natsx.Conn {
	t.Helper()
	c, err := natsx.Connect(url, "test", quiet(), natsx.WithTimeout(2*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)
	return c
}

type stubAgent struct {
	mu         sync.Mutex
	server     string
	provisions []agentv1.ProvisionRequest
	teardowns  []agentv1.TeardownRequest
	known      map[string]agentv1.InstanceStatus
	reconfigs  []agentv1.ReconfigureRequest
}

func (a *stubAgent) serve(t *testing.T, conn *natsx.Conn) {
	t.Helper()
	must := func(err error) {
		if err != nil {
			t.Fatal(err)
		}
	}
	must(conn.QueueRespond(agentv1.Subject(a.server, agentv1.CmdProvision), agentv1.SubjQueue,
		func(_ context.Context, body []byte) (any, error) {
			r, err := natsx.Decode[agentv1.ProvisionRequest](body)
			if err != nil {
				return errorsv1.Fail[agentv1.ProvisionReply](errorsv1.New(errorsv1.CodeInvalidArgument, err.Error())), nil
			}
			a.mu.Lock()
			defer a.mu.Unlock()
			a.provisions = append(a.provisions, r)
			a.known[r.Instance] = agentv1.InstanceStatus{Instance: r.Instance, Observed: agentv1.ObservedProvisioning}
			return errorsv1.Ok(agentv1.ProvisionReply{Instance: r.Instance, Observed: agentv1.ObservedProvisioning}), nil
		}))
	must(conn.QueueRespond(agentv1.Subject(a.server, agentv1.CmdTeardown), agentv1.SubjQueue,
		func(_ context.Context, body []byte) (any, error) {
			r, _ := natsx.Decode[agentv1.TeardownRequest](body)
			a.mu.Lock()
			defer a.mu.Unlock()
			a.teardowns = append(a.teardowns, r)
			delete(a.known, r.Instance)
			return errorsv1.Ok(agentv1.TeardownReply{Instance: r.Instance, Observed: agentv1.ObservedGone}), nil
		}))
	must(conn.QueueRespond(agentv1.Subject(a.server, agentv1.CmdReconfigure), agentv1.SubjQueue,
		func(_ context.Context, body []byte) (any, error) {
			r, err := natsx.Decode[agentv1.ReconfigureRequest](body)
			if err != nil {
				return errorsv1.Fail[agentv1.ReconfigureReply](errorsv1.New(errorsv1.CodeInvalidArgument, err.Error())), nil
			}
			a.mu.Lock()
			defer a.mu.Unlock()
			a.reconfigs = append(a.reconfigs, r)
			return errorsv1.Ok(agentv1.ReconfigureReply{Instance: r.Instance, Observed: agentv1.ObservedProvisioning}), nil
		}))
	must(conn.QueueRespond(agentv1.Subject(a.server, agentv1.CmdStatus), agentv1.SubjQueue,
		func(_ context.Context, body []byte) (any, error) {
			r, _ := natsx.Decode[agentv1.StatusRequest](body)
			a.mu.Lock()
			defer a.mu.Unlock()
			st, ok := a.known[r.Instance]
			if !ok {
				return errorsv1.Fail[agentv1.StatusReply](errorsv1.New(errorsv1.CodeNotFound, "no such instance")), nil
			}
			return errorsv1.Ok(st), nil
		}))
}

func setup(t *testing.T) (*agentclient.Client, *stubAgent) {
	t.Helper()
	url := broker(t)
	a := &stubAgent{server: "srv-1", known: map[string]agentv1.InstanceStatus{}}
	a.serve(t, dial(t, url))
	c, err := agentclient.New(dial(t, url), "creator", "key")
	if err != nil {
		t.Fatal(err)
	}
	return c, a
}

func req() purchase.ProvisionRequest {
	return purchase.ProvisionRequest{
		InstanceID: "inst:1", ServerID: "srv-1", ArtifactRef: "registry/echo@sha256:abc", Owner: "user:1",
		Product: "echo", Version: "1.0.0", Subscription: "sub:1",
		Settings: json.RawMessage(`{"bot_token":"t"}`), Free: true, PlatformSlots: 1, Title: "Mine", MemoryMB: 512,
	}
}

func TestProvisionStatusTeardownRoundTrip(t *testing.T) {
	c, a := setup(t)
	ctx := context.Background()

	if err := c.Provision(ctx, "k1", req()); err != nil {
		t.Fatal(err)
	}
	got := a.provisions[0]
	if got.Key != "k1" || got.Server != "srv-1" || got.Caller.ServiceID != "creator" || got.PlatformSlots != 1 || got.MemoryMB != 512 || !got.Free || got.Title != "Mine" || string(got.Settings) != `{"bot_token":"t"}` {
		t.Fatalf("wire: %+v", got)
	}

	st, err := c.Status(ctx, "srv-1", "inst:1")
	if err != nil || st.Observed != instance.ObservedProvisioning {
		t.Fatalf("status: %+v %v", st, err)
	}

	a.mu.Lock()
	agentClock := time.Date(2026, 9, 19, 12, 30, 0, 0, time.UTC)
	a.known["inst:1"] = agentv1.InstanceStatus{Instance: "inst:1", Observed: agentv1.ObservedRunning, AdminURL: "http://10.0.0.5:8081", ObservedAt: agentClock}
	a.mu.Unlock()
	st, err = c.Status(ctx, "srv-1", "inst:1")
	if err != nil || st.Observed != instance.ObservedRunning || st.AdminURL != "http://10.0.0.5:8081" {
		t.Fatalf("status: %+v %v", st, err)
	}
	if !st.ObservedAt.Equal(agentClock) {
		t.Fatalf("observed_at must be the agent's clock, got %v", st.ObservedAt)
	}

	if err := c.Teardown(ctx, "k1:teardown", "srv-1", "inst:1"); err != nil {
		t.Fatal(err)
	}
	if len(a.teardowns) != 1 || a.teardowns[0].Key != "k1:teardown" {
		t.Fatalf("teardowns: %+v", a.teardowns)
	}
}

func TestUnknownInstanceIsUnknownNotAnError(t *testing.T) {
	c, _ := setup(t)
	st, err := c.Status(context.Background(), "srv-1", "never")
	if err != nil || st.Observed != instance.ObservedUnknown {
		t.Fatalf("%+v %v", st, err)
	}
}

func TestASilentServerIsAnError(t *testing.T) {
	c, _ := setup(t)
	_, err := c.Status(context.Background(), "srv-9", "inst:1")
	if err == nil || errorsv1.CodeOf(err) != errorsv1.CodeUnavailable {
		t.Fatalf("want unavailable, got %v", err)
	}
	if err := c.Provision(context.Background(), "k", func() purchase.ProvisionRequest { r := req(); r.ServerID = "srv-9"; return r }()); err == nil {
		t.Fatal("provision to a silent server succeeded")
	}
}

func TestMalformedRequestsNeverLeave(t *testing.T) {
	c, a := setup(t)
	r := req()
	r.ArtifactRef = "registry/echo:latest"
	if err := c.Provision(context.Background(), "k", r); err == nil {
		t.Fatal("unpinned artifact accepted")
	}
	if len(a.provisions) != 0 {
		t.Fatal("the request went over the wire")
	}
	if err := c.Teardown(context.Background(), "k", "", "inst:1"); err == nil {
		t.Fatal("teardown without a server accepted")
	}
}

func TestTheProvisionRequestCarriesThePublicURL(t *testing.T) {
	c, a := setup(t)
	r := req()
	r.PublicURL = "https://abcde23456.examplebots.com"
	if err := c.Provision(context.Background(), "k1", r); err != nil {
		t.Fatal(err)
	}
	if got := a.provisions[0].PublicURL; got != r.PublicURL {
		t.Fatalf("public url on the wire: %q", got)
	}
	r.PublicURL = "ftp://nope"
	if err := c.Provision(context.Background(), "k2", r); err == nil {
		t.Fatal("a malformed public URL left")
	}
}

func TestStatusCarriesThePublicUpstream(t *testing.T) {
	c, a := setup(t)
	a.known["inst:1"] = agentv1.InstanceStatus{Instance: "inst:1", Observed: agentv1.ObservedRunning, PublicUpstream: "http://inst-abc:8082"}
	st, err := c.Status(context.Background(), "srv-1", "inst:1")
	if err != nil || st.PublicUpstream != "http://inst-abc:8082" {
		t.Fatalf("%+v %v", st, err)
	}
}

func TestReconfigureAddressesTheServerWithTheKeyAndTheURL(t *testing.T) {
	c, a := setup(t)
	ctx := context.Background()
	if err := c.Reconfigure(ctx, "domain:inst:1:vpn.customer.com:1", "srv-1", "inst:1", "https://vpn.customer.com"); err != nil {
		t.Fatal(err)
	}
	if len(a.reconfigs) != 1 {
		t.Fatalf("reconfigs: %+v", a.reconfigs)
	}
	got := a.reconfigs[0]
	if got.Key != "domain:inst:1:vpn.customer.com:1" || got.Instance != "inst:1" || got.PublicURL != "https://vpn.customer.com" || got.Caller.ServiceID != "creator" {
		t.Fatalf("wire: %+v", got)
	}
	// An empty URL removes the setting; it is allowed.
	if err := c.Reconfigure(ctx, "k2", "srv-1", "inst:1", ""); err != nil {
		t.Fatal(err)
	}
	// Malformed things never leave.
	for name, fn := range map[string]func() error{
		"no server": func() error { return c.Reconfigure(ctx, "k", "", "inst:1", "https://x.com") },
		"no key":    func() error { return c.Reconfigure(ctx, "", "srv-1", "inst:1", "https://x.com") },
		"bad url":   func() error { return c.Reconfigure(ctx, "k", "srv-1", "inst:1", "x.com/path?q=1") },
		"silent":    func() error { return c.Reconfigure(ctx, "k", "srv-9", "inst:1", "https://x.com") },
	} {
		if fn() == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	if len(a.reconfigs) != 2 {
		t.Fatalf("a malformed reconfigure reached the agent: %d", len(a.reconfigs))
	}
}
