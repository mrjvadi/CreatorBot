package eventsv1

import (
	"encoding/json"
	"testing"
)

type samplePayload struct {
	Account string `json:"account"`
	Amount  int64  `json:"amount"`
}

func TestNewProducesValidEnvelope(t *testing.T) {
	env, err := New(KindEvent, "event.wallet.balance.credited.v1", "v1", "wallet",
		samplePayload{Account: "acc_1", Amount: 500})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if err := env.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	if env.ID == "" || env.CorrelationID == "" {
		t.Fatal("expected generated id and correlation id")
	}
	if env.ID == env.CorrelationID {
		t.Fatal("id and correlation id must be independently generated")
	}

	var got samplePayload
	if err := env.Decode(&got); err != nil {
		t.Fatalf("Decode: %v", err)
	}
	if got.Account != "acc_1" || got.Amount != 500 {
		t.Fatalf("payload round trip lost data: %+v", got)
	}
}

func TestFollowInheritsCorrelationAndSetsCausation(t *testing.T) {
	first, err := New(KindCommand, "svc.v1.wallet.debit", "v1", "creator", samplePayload{})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	first.TraceID = "trace-abc"

	second, err := first.Follow(KindEvent, "event.wallet.balance.debited.v1", "v1", "wallet", samplePayload{})
	if err != nil {
		t.Fatalf("Follow: %v", err)
	}
	if second.CorrelationID != first.CorrelationID {
		t.Fatal("correlation id must be inherited, not regenerated")
	}
	if second.CausationID != first.ID {
		t.Fatalf("causation id = %q, want %q", second.CausationID, first.ID)
	}
	if second.TraceID != "trace-abc" {
		t.Fatal("trace id must be carried forward")
	}
	if second.ID == first.ID {
		t.Fatal("each message needs its own id")
	}
}

func TestCommandRequiresIdempotencyKey(t *testing.T) {
	env, err := New(KindCommand, "svc.v1.wallet.debit", "v1", "creator", samplePayload{})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if err := env.Validate(); err == nil {
		t.Fatal("a command without an idempotency key must not validate")
	}

	key, err := NewID()
	if err != nil {
		t.Fatalf("NewID: %v", err)
	}
	env.IdempotencyKey = key
	if err := env.Validate(); err != nil {
		t.Fatalf("Validate after setting key: %v", err)
	}
}

func TestEventDoesNotRequireIdempotencyKey(t *testing.T) {
	env, err := New(KindEvent, "event.wallet.balance.credited.v1", "v1", "wallet", samplePayload{})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if err := env.Validate(); err != nil {
		t.Fatalf("an event needs no idempotency key: %v", err)
	}
}

func TestValidateRejectsMissingMetadata(t *testing.T) {
	base := func(t *testing.T) *Envelope {
		t.Helper()
		env, err := New(KindEvent, "event.wallet.x.v1", "v1", "wallet", samplePayload{})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		return env
	}

	cases := map[string]func(*Envelope){
		"no id":          func(e *Envelope) { e.ID = "" },
		"no subject":     func(e *Envelope) { e.Subject = "" },
		"no version":     func(e *Envelope) { e.Version = "" },
		"no producer":    func(e *Envelope) { e.Producer = "" },
		"no correlation": func(e *Envelope) { e.CorrelationID = "" },
		"unknown kind":   func(e *Envelope) { e.Kind = Kind("whatever") },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			env := base(t)
			mutate(env)
			if err := env.Validate(); err == nil {
				t.Fatalf("%s must not validate", name)
			}
		})
	}
}

func TestEnvelopeSurvivesJSONRoundTrip(t *testing.T) {
	env, err := New(KindEvent, "event.wallet.balance.credited.v1", "v1", "wallet",
		samplePayload{Account: "acc_9", Amount: -1})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	raw, err := json.Marshal(env)
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	var back Envelope
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if err := back.Validate(); err != nil {
		t.Fatalf("decoded envelope must validate: %v", err)
	}
	if !back.OccurredAt.Equal(env.OccurredAt) {
		t.Fatal("occurred_at did not survive the round trip")
	}
	var got samplePayload
	if err := back.Decode(&got); err != nil {
		t.Fatalf("Decode: %v", err)
	}
	if got.Amount != -1 {
		t.Fatalf("payload = %+v", got)
	}
}
