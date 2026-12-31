package identity

import (
	"context"
	"encoding/base64"
	"errors"
	"strings"
	"testing"
	"time"
)

func rig(t *testing.T) (panel, inst, other *Signer, reg Registry) {
	t.Helper()
	var err error
	panel, _, _, err = Generate("panel")
	if err != nil {
		t.Fatal(err)
	}
	inst, _, _, err = Generate("inst_1")
	if err != nil {
		t.Fatal(err)
	}
	other, _, _, err = Generate("inst_2")
	if err != nil {
		t.Fatal(err)
	}
	reg = Registry{"panel": panel.Public(), "inst_1": inst.Public(), "inst_2": other.Public()}
	return panel, inst, other, reg
}

func TestSignedEnvelopeVerifiesAndNamesTheSigner(t *testing.T) {
	panel, _, _, reg := rig(t)
	now := time.Unix(1_800_000_000, 0)
	env, err := panel.Sign("svc.v1.wallet.balance", []byte(`{"caller":{"service_id":"panel"}}`), time.Minute, now)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := Verify(reg, "svc.v1.wallet.balance", env, NewReplayCache(), now)
	if err != nil || signer != "panel" {
		t.Fatalf("Verify = %q, %v", signer, err)
	}
	if err := CheckClaim(signer, env.Payload); err != nil {
		t.Fatal(err)
	}
}

func TestForgedAndForeignIdentitiesAreRefused(t *testing.T) {
	panel, inst, other, reg := rig(t)
	now := time.Unix(1_800_000_000, 0)
	subject := "svc.v1.wallet.transfer"

	// Another instance's key signing a claim to be inst_1.
	env, err := other.Sign(subject, []byte(`{"instance":"inst_1"}`), time.Minute, now)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := Verify(reg, subject, env, NewReplayCache(), now)
	if err != nil {
		t.Fatal(err)
	}
	if err := CheckClaim(signer, env.Payload); !errors.Is(err, ErrClaimMismatch) {
		t.Fatalf("foreign instance claim: %v", err)
	}

	// A bot claiming to be the panel operator.
	env, err = inst.Sign(subject, []byte(`{"caller":{"service_id":"panel"}}`), time.Minute, now)
	if err != nil {
		t.Fatal(err)
	}
	signer, err = Verify(reg, subject, env, NewReplayCache(), now)
	if err != nil {
		t.Fatal(err)
	}
	if err := CheckClaim(signer, env.Payload); !errors.Is(err, ErrClaimMismatch) {
		t.Fatalf("operator claim by instance: %v", err)
	}

	// Tampered payload after signing.
	env, err = panel.Sign(subject, []byte(`{"amount":1}`), time.Minute, now)
	if err != nil {
		t.Fatal(err)
	}
	env.Payload = []byte(`{"amount":999}`)
	if _, err := Verify(reg, subject, env, NewReplayCache(), now); !errors.Is(err, ErrBadSignature) {
		t.Fatalf("tampered: %v", err)
	}

	// Unsigned, unknown signer, wrong subject, expired.
	env.Signature = ""
	if _, err := Verify(reg, subject, env, NewReplayCache(), now); !errors.Is(err, ErrUnsigned) {
		t.Fatalf("unsigned: %v", err)
	}
	stranger, _, _, _ := Generate("stranger")
	env, _ = stranger.Sign(subject, []byte(`{}`), time.Minute, now)
	if _, err := Verify(reg, subject, env, NewReplayCache(), now); !errors.Is(err, ErrUnknownSigner) {
		t.Fatalf("unknown signer: %v", err)
	}
	env, _ = panel.Sign(subject, []byte(`{}`), time.Minute, now)
	if _, err := Verify(reg, "svc.v1.wallet.pay", env, NewReplayCache(), now); !errors.Is(err, ErrSubjectMismatch) {
		t.Fatalf("wrong subject: %v", err)
	}
	if _, err := Verify(reg, subject, env, NewReplayCache(), now.Add(2*time.Minute)); !errors.Is(err, ErrExpired) {
		t.Fatalf("expired: %v", err)
	}
}

func TestReplayIsRefused(t *testing.T) {
	panel, _, _, reg := rig(t)
	now := time.Unix(1_800_000_000, 0)
	env, err := panel.Sign("svc.v1.creator.purchase", []byte(`{"caller":{"service_id":"panel"}}`), time.Minute, now)
	if err != nil {
		t.Fatal(err)
	}
	cache := NewReplayCache()
	if _, err := Verify(reg, "svc.v1.creator.purchase", env, cache, now); err != nil {
		t.Fatal(err)
	}
	if _, err := Verify(reg, "svc.v1.creator.purchase", env, cache, now); !errors.Is(err, ErrReplay) {
		t.Fatalf("replay: %v", err)
	}
	// A forged envelope must not poison the cache for the real one.
	forged := env
	forged.Nonce = base64.RawURLEncoding.EncodeToString(make([]byte, 16))
	if _, err := Verify(reg, "svc.v1.creator.purchase", forged, cache, now); err == nil {
		t.Fatal("forged nonce accepted")
	}
}

func TestRegistryRoundTripAndRefusals(t *testing.T) {
	_, _, _, reg := rig(t)
	got, err := ParseRegistry(reg.Format())
	if err != nil || len(got) != 3 {
		t.Fatalf("round trip: %v %d", err, len(got))
	}
	for _, bad := range []string{"", "panel", "panel=zzz", "pan el=" + strings.Repeat("A", 43), reg.Format() + reg.Format()} {
		if _, err := ParseRegistry(bad); err == nil {
			t.Fatalf("bad registry accepted: %q", bad)
		}
	}
}

func TestLoadFromEnvFailsClosed(t *testing.T) {
	t.Setenv(EnvID, "")
	t.Setenv(EnvInstanceID, "")
	t.Setenv(EnvSigningKey, "")
	t.Setenv(EnvInstanceKey, "")
	if _, err := LoadSignerFromEnv(); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("missing signer: %v", err)
	}
	_, seed, _, err := Generate("walletbot")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(EnvID, "walletbot")
	t.Setenv(EnvSigningKey, base64.RawURLEncoding.EncodeToString(seed))
	s, err := LoadSignerFromEnv()
	if err != nil || s.ID != "walletbot" {
		t.Fatalf("load signer: %v", err)
	}
	t.Setenv(EnvPublicKeys, "")
	t.Setenv(EnvPublicFile, "")
	if _, err := LoadRegistryFromEnv(); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("missing registry: %v", err)
	}
}

func TestMatchesOnlyTheVerifiedSigner(t *testing.T) {
	ctx := WithSigner(context.Background(), "inst_1")
	if !Matches(ctx, "inst_1") || Matches(ctx, "inst_2") || Matches(ctx, "panel") {
		t.Fatal("Matches")
	}
}
