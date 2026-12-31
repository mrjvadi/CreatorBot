package signedenvelope

import (
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"testing"
	"time"
)

func fixture(t *testing.T) (ed25519.PrivateKey, KeyResolver, Envelope, time.Time) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	resolve := func(s string) (ed25519.PublicKey, bool) {
		if s == "wallet" {
			return pub, true
		}
		return nil, false
	}
	now := time.Unix(1_800_000_000, 0)
	env, err := Sign(priv, "wallet", "svc.v1.wallet.transfer",
		json.RawMessage(`{"amount_nanoton":1000,"to":"u2"}`), time.Minute, now)
	if err != nil {
		t.Fatal(err)
	}
	return priv, resolve, env, now
}

func TestVerifyOK(t *testing.T) {
	_, resolve, env, now := fixture(t)
	if err := Verify(resolve, env.Subject, env, NewReplayCache(), now); err != nil {
		t.Fatal(err)
	}
}

func TestTamperRejected(t *testing.T) {
	_, resolve, env, now := fixture(t)
	env.Payload = json.RawMessage(`{"amount_nanoton":999999,"to":"attacker"}`)
	if err := Verify(resolve, env.Subject, env, NewReplayCache(), now); !errors.Is(err, ErrBadSignature) {
		t.Fatalf("tamper: %v", err)
	}
}

func TestForgeWrongKeyRejected(t *testing.T) {
	_, resolve, _, now := fixture(t)
	_, attacker, _ := ed25519.GenerateKey(nil)
	forged, err := Sign(attacker, "wallet", "svc.v1.wallet.transfer",
		json.RawMessage(`{"amount_nanoton":1000}`), time.Minute, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := Verify(resolve, forged.Subject, forged, NewReplayCache(), now); !errors.Is(err, ErrBadSignature) {
		t.Fatalf("forge: %v", err)
	}
}

func TestReplayRejected(t *testing.T) {
	_, resolve, env, now := fixture(t)
	cache := NewReplayCache()
	if err := Verify(resolve, env.Subject, env, cache, now); err != nil {
		t.Fatal(err)
	}
	if err := Verify(resolve, env.Subject, env, cache, now); !errors.Is(err, ErrReplay) {
		t.Fatalf("replay: %v", err)
	}
}

func TestExpiredRejected(t *testing.T) {
	_, resolve, env, now := fixture(t)
	if err := Verify(resolve, env.Subject, env, NewReplayCache(), now.Add(2*time.Minute)); !errors.Is(err, ErrExpired) {
		t.Fatalf("expired: %v", err)
	}
}

func TestWrongSubjectRejected(t *testing.T) {
	_, resolve, env, now := fixture(t)
	if err := Verify(resolve, "svc.v1.wallet.withdraw.request", env, NewReplayCache(), now); !errors.Is(err, ErrSubjectMismatch) {
		t.Fatalf("wrong subject: %v", err)
	}
	// Re-labelling the envelope subject breaks the signature too.
	env.Subject = "svc.v1.wallet.withdraw.request"
	if err := Verify(resolve, env.Subject, env, NewReplayCache(), now); !errors.Is(err, ErrBadSignature) {
		t.Fatalf("relabelled subject: %v", err)
	}
}

func TestUnknownSignerAndUnsignedRejected(t *testing.T) {
	priv, resolve, env, now := fixture(t)
	other, err := Sign(priv, "mallory", env.Subject, env.Payload, time.Minute, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := Verify(resolve, other.Subject, other, NewReplayCache(), now); !errors.Is(err, ErrUnknownSigner) {
		t.Fatalf("unknown signer: %v", err)
	}
	env.Signature = ""
	if err := Verify(resolve, env.Subject, env, NewReplayCache(), now); !errors.Is(err, ErrUnsigned) {
		t.Fatalf("unsigned: %v", err)
	}
}

func TestRequireSignedMoneyAdminFailClosed(t *testing.T) {
	_, resolve, env, now := fixture(t)
	// Money subject with no envelope (static bearer only) is rejected.
	if err := RequireSigned(resolve, "svc.v1.wallet.transfer", nil, NewReplayCache(), now); !errors.Is(err, ErrStaticBearer) {
		t.Fatalf("bearer-only money: %v", err)
	}
	if err := RequireSigned(resolve, "svc.v1.ads.settlement.release", nil, NewReplayCache(), now); !errors.Is(err, ErrStaticBearer) {
		t.Fatalf("bearer-only ads settle: %v", err)
	}
	if err := RequireSigned(resolve, "pay.deduct", nil, NewReplayCache(), now); !errors.Is(err, ErrStaticBearer) {
		t.Fatalf("bearer-only legacy pay: %v", err)
	}
	// Signed money envelope passes; replay of it does not.
	cache := NewReplayCache()
	if err := RequireSigned(resolve, env.Subject, &env, cache, now); err != nil {
		t.Fatal(err)
	}
	if err := RequireSigned(resolve, env.Subject, &env, cache, now); !errors.Is(err, ErrReplay) {
		t.Fatalf("replay via guard: %v", err)
	}
}
