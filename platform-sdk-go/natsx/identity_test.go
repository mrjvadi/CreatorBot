package natsx_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/nats-io/nats.go"

	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
	"github.com/mrjvadi/platform-sdk-go/identity"
	"github.com/mrjvadi/platform-sdk-go/natsx"
)

type claimReq struct {
	Caller struct {
		ServiceID string `json:"service_id"`
	} `json:"caller"`
	Say string `json:"say"`
}

func identityRig(t *testing.T) (panel, wallet, inst *identity.Signer, reg identity.Registry) {
	t.Helper()
	var err error
	if panel, _, _, err = identity.Generate("panel"); err != nil {
		t.Fatal(err)
	}
	if wallet, _, _, err = identity.Generate("wallet"); err != nil {
		t.Fatal(err)
	}
	if inst, _, _, err = identity.Generate("inst_1"); err != nil {
		t.Fatal(err)
	}
	reg = identity.Registry{"panel": panel.Public(), "wallet": wallet.Public(), "inst_1": inst.Public()}
	return panel, wallet, inst, reg
}

// A signed request reaches the handler with the verified signer in context,
// and the signed reply is believed.
func TestSignedRequestAndReply(t *testing.T) {
	url := broker(t)
	panel, wallet, _, reg := identityRig(t)
	server := dial(t, url, natsx.WithIdentity(wallet, reg))
	var seenSigner string
	err := server.QueueRespond("svc.v1.test.echo", "q", func(ctx context.Context, body []byte) (any, error) {
		seenSigner, _ = identity.SignerOf(ctx)
		var req claimReq
		if err := json.Unmarshal(body, &req); err != nil {
			return nil, err
		}
		return errorsv1.Ok(echoRes{Heard: req.Say}), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	client := dial(t, url, natsx.WithIdentity(panel, reg))
	var req claimReq
	req.Caller.ServiceID = "panel"
	req.Say = "hi"
	res, err := natsx.Request[claimReq, echoRes](context.Background(), client, "svc.v1.test.echo", req)
	if err != nil || res.Heard != "hi" || seenSigner != "panel" {
		t.Fatalf("signed round trip: %+v signer=%q err=%v", res, seenSigner, err)
	}
}

// Unsigned, forged-claim and replayed deliveries never reach the handler.
func TestUnsignedForgedAndReplayedAreRefused(t *testing.T) {
	url := broker(t)
	panel, wallet, inst, reg := identityRig(t)
	server := dial(t, url, natsx.WithIdentity(wallet, reg))
	handled := 0
	err := server.QueueRespond("svc.v1.test.money", "q", func(ctx context.Context, body []byte) (any, error) {
		handled++
		return errorsv1.Ok(echoRes{Heard: "ok"}), nil
	})
	if err != nil {
		t.Fatal(err)
	}

	raw, err := nats.Connect(url)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	ask := func(data []byte) {
		t.Helper()
		msg, err := raw.Request("svc.v1.test.money", data, 3*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		// The refusal reply is itself signed; unwrap it the way a client
		// with the registry would, and require an unauthenticated failure.
		var env identity.Envelope
		if err := json.Unmarshal(msg.Data, &env); err != nil {
			t.Fatalf("refusal reply is not an envelope: %v", err)
		}
		if _, err := identity.Verify(reg, identity.ReplySubject("svc.v1.test.money"), env,
			identity.NewReplayCache(), time.Now()); err != nil {
			t.Fatalf("refusal reply does not verify: %v", err)
		}
		var reply errorsv1.Reply[echoRes]
		if err := json.Unmarshal(env.Payload, &reply); err != nil {
			t.Fatal(err)
		}
		if _, err := reply.Unpack(); err == nil {
			t.Fatal("refused delivery answered as success")
		}
	}

	// Unsigned plain payload claiming to be panel.
	ask([]byte(`{"caller":{"service_id":"panel"},"say":"x"}`))
	// An instance signing a claim to be panel.
	env, err := inst.Sign("svc.v1.test.money", []byte(`{"caller":{"service_id":"panel"},"say":"x"}`),
		time.Minute, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(env)
	ask(data)
	if handled != 0 {
		t.Fatalf("handler ran %d times for refused deliveries", handled)
	}

	// A genuine envelope, then the exact same bytes again: replay refused.
	env, err = panel.Sign("svc.v1.test.money", []byte(`{"caller":{"service_id":"panel"},"say":"x"}`),
		time.Minute, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	data, _ = json.Marshal(env)
	msg, err := raw.Request("svc.v1.test.money", data, 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	_ = msg
	if handled != 1 {
		t.Fatalf("genuine delivery handled %d times", handled)
	}
	ask(data)
	if handled != 1 {
		t.Fatalf("replay reached the handler: %d", handled)
	}
}
