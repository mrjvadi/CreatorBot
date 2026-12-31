package nats

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net"
	"os/exec"
	"testing"
	"time"

	"github.com/nats-io/nats.go"

	"github.com/mrjvadi/platform-sdk-go/identity"
)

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
	addr := ln.Addr().String()
	_ = ln.Close()
	host, port, _ := net.SplitHostPort(addr)
	cmd := exec.Command(bin, "-a", host, "-p", port)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	url := "nats://" + addr
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
		if nc, err := nats.Connect(url); err == nil {
			nc.Close()
			return url
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("broker never came up")
	return ""
}

func provision(t *testing.T, id string, all map[string]*identity.Signer, seeds map[string][]byte) {
	t.Helper()
	t.Setenv("SERVICE_IDENTITY_ID", id)
	t.Setenv("SERVICE_SIGNING_KEY", base64.StdEncoding.EncodeToString(seeds[id]))
	raw := ""
	for k, sg := range all {
		if raw != "" {
			raw += ","
		}
		raw += k + "=" + base64.StdEncoding.EncodeToString(sg.Public())
	}
	t.Setenv("SERVICE_PUBLIC_KEYS", raw)
}

func TestAdapterRefusesUnsignedForgedAndReplayedDeliveries(t *testing.T) {
	url := broker(t)
	signers := map[string]*identity.Signer{}
	seeds := map[string][]byte{}
	for _, id := range []string{"botmanager", "wallet"} {
		sg, seed, _, err := identity.Generate(id)
		if err != nil {
			t.Fatal(err)
		}
		signers[id], seeds[id] = sg, seed
	}
	provision(t, "wallet", signers, seeds)
	responder, err := New(Config{URL: url, Name: "wallet"})
	if err != nil {
		t.Fatal(err)
	}
	defer responder.Close()
	handled := make(chan []byte, 4)
	if err := responder.QueueRespond("svc.test", "q", func(data []byte) (any, error) {
		handled <- data
		return map[string]bool{"ok": true}, nil
	}); err != nil {
		t.Fatal(err)
	}
	raw, err := nats.Connect(url)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()

	// Unsigned delivery: handler must not run.
	if _, err := raw.Request("svc.test", []byte(`{"caller":{"service_id":"botmanager"}}`), time.Second); err != nil {
		t.Fatal(err)
	}
	// Forged claim: signed by wallet, claiming botmanager.
	env, err := signers["wallet"].Sign("svc.test", []byte(`{"caller":{"service_id":"botmanager"}}`), time.Minute, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	forged, _ := json.Marshal(env)
	if _, err := raw.Request("svc.test", forged, time.Second); err != nil {
		t.Fatal(err)
	}
	select {
	case body := <-handled:
		t.Fatalf("handler ran for a refused delivery: %s", body)
	case <-time.After(200 * time.Millisecond):
	}

	// A genuine signed request runs once; replaying the same bytes does not.
	env, err = signers["botmanager"].Sign("svc.test", []byte(`{"caller":{"service_id":"botmanager"}}`), time.Minute, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	good, _ := json.Marshal(env)
	msg, err := raw.Request("svc.test", good, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	// The reply is signed by the responder identity.
	var replyEnv identity.Envelope
	if err := json.Unmarshal(msg.Data, &replyEnv); err != nil || replyEnv.Signer != "wallet" {
		t.Fatalf("reply not signed by wallet: %s", msg.Data)
	}
	if _, err := raw.Request("svc.test", good, time.Second); err != nil {
		t.Fatal(err)
	}
	select {
	case <-handled:
	case <-time.After(time.Second):
		t.Fatal("genuine delivery never handled")
	}
	select {
	case body := <-handled:
		t.Fatalf("replay handled twice: %s", body)
	case <-time.After(200 * time.Millisecond):
	}
	_ = context.Background
}
