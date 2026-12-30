// probe provisions an uploader instance on agentd directly, bypassing creator.
// It isolates the agent + product half of the stack (image allow-list, env
// files, fake Telegram, product database role) from the purchase saga.
package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"time"

	agentv1 "github.com/mrjvadi/platform-contracts/agent/v1"
	"github.com/mrjvadi/platform-sdk-go/natsx"
	"github.com/mrjvadi/platform-sdk-go/servicekey"
)

func main() {
	secret, ref, nurl := os.Getenv("SERVICE_HMAC_SECRET"), os.Getenv("ARTIFACT_REF"), os.Getenv("NATS_URL")
	id := "probe-1"
	if len(os.Args) > 1 {
		id = os.Args[1]
	}
	c, err := natsx.Connect(nurl, "devstack-probe", slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn})), natsx.WithEnvAuth())
	if err != nil {
		die(err)
	}
	defer c.Close()
	ctx := context.Background()
	caller := agentv1.Caller{ServiceID: "creator", ServiceKey: servicekey.Derive(secret, "creator")}
	_, err = natsx.Request[agentv1.ProvisionRequest, agentv1.ProvisionReply](ctx, c, agentv1.Subject("dev1", agentv1.CmdProvision),
		agentv1.ProvisionRequest{Caller: caller, Key: "probe-" + id, Instance: id, Server: "dev1", ArtifactRef: ref,
			Owner: "user:900000002", Product: "uploader", Version: "1.0.0", Subscription: "sub-" + id,
			Settings: []byte(`{"bot_token":"123456:devstack-fake"}`), PlatformSlots: 0, Title: "probe", MemoryMB: 128})
	if err != nil {
		die(fmt.Errorf("provision: %w", err))
	}
	fmt.Println("provision accepted")
	last := ""
	for end := time.Now().Add(2 * time.Minute); time.Now().Before(end); time.Sleep(2 * time.Second) {
		st, err := natsx.Request[agentv1.StatusRequest, agentv1.StatusReply](ctx, c, agentv1.Subject("dev1", agentv1.CmdStatus),
			agentv1.StatusRequest{Caller: caller, Instance: id})
		if err != nil {
			die(fmt.Errorf("status: %w", err))
		}
		if s := fmt.Sprintf("observed=%s reason=%q admin=%s", st.Observed, st.Reason, st.AdminURL); s != last {
			fmt.Println(s)
			last = s
		}
		if st.Observed == "running" {
			fmt.Println("PROBE PASS")
			return
		}
		if st.Observed == "failed" {
			die(fmt.Errorf("instance failed"))
		}
	}
	die(fmt.Errorf("not running after 2m"))
}

func die(err error) { fmt.Println("PROBE FAIL:", err); os.Exit(1) }
