package secretbox

import (
	"encoding/hex"
	"errors"
	"strings"
	"testing"
)

const testEnv = "KIT_TEST_ENCRYPTION_KEY"

const key = "00112233445566778899aabbccddeeff00112233445566778899aabbccddeeff"

func TestRoundTripAndAAD(t *testing.T) {
	b, err := New(key)
	if err != nil {
		t.Fatal(err)
	}
	ct, err := b.Seal("merchant-123", "inst|zarinpal")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(ct), "merchant-123") {
		t.Fatal("plaintext visible in ciphertext")
	}
	got, err := b.Open(ct, "inst|zarinpal")
	if err != nil || got != "merchant-123" {
		t.Fatalf("open: %q %v", got, err)
	}
	if _, err := b.Open(ct, "other|zarinpal"); err == nil {
		t.Fatal("opened under another aad")
	}
}

func TestNoKeyRefuses(t *testing.T) {
	t.Setenv(testEnv, "")
	b, err := FromEnv(testEnv)
	if err != nil || b.Available() {
		t.Fatalf("keyless env: %v %v", b.Available(), err)
	}
	if _, err := b.Seal("x", "a"); !errors.Is(err, ErrNoKey) {
		t.Fatalf("seal without key: %v", err)
	}
	var nilBox *Box
	if _, err := nilBox.Seal("x", "a"); !errors.Is(err, ErrNoKey) {
		t.Fatal("nil box sealed")
	}
}

func TestBadKey(t *testing.T) {
	if _, err := New("zz"); err == nil {
		t.Fatal("short key accepted")
	}
	t.Setenv(testEnv, "abc")
	if _, err := FromEnv(testEnv); err == nil {
		t.Fatal("malformed env key accepted")
	}
}

// sealedByTheGuardianBeforeTheKit was produced by the guardian's own copy of
// this package (key above, aad "inst|zarinpal"). Rows already in production
// look like this; a change to the format would lock their owners out.
const sealedByTheGuardianBeforeTheKit = "006f97e02cf93cc6275f8ab0ba14a99a64801e8590b98ff2beb58b59e6716d25305a235a88cf5dcd"

func TestAValueSealedBeforeTheKitStillOpens(t *testing.T) {
	b, err := New(key)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := hex.DecodeString(sealedByTheGuardianBeforeTheKit)
	if err != nil {
		t.Fatal(err)
	}
	got, err := b.Open(raw, "inst|zarinpal")
	if err != nil || got != "merchant-123" {
		t.Fatalf("open: %q %v", got, err)
	}
}
