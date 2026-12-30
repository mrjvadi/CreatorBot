package panelv1

import (
	"crypto/ed25519"
	"strings"
	"testing"
	"time"
)

var now = time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)

func keys(t *testing.T) (ed25519.PublicKey, ed25519.PrivateKey) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	return pub, priv
}

func identity() Identity {
	return Identity{Instance: "inst_1", TelegramID: 1001, IssuedAt: now, ExpiresAt: now.Add(TokenTTL)}
}

func TestATokenRoundTrips(t *testing.T) {
	pub, priv := keys(t)
	tok, err := Sign(priv, identity())
	if err != nil {
		t.Fatal(err)
	}
	got, err := Verify(pub, tok, "inst_1", now.Add(10*time.Second))
	if err != nil {
		t.Fatalf("verify: %v", err)
	}
	if got.TelegramID != 1001 {
		t.Fatalf("got %+v", got)
	}
}

func TestATokenFromAnotherKeyIsNotFromTheHub(t *testing.T) {
	// Inside a platform network, everything can reach the admin port. Only
	// the holder of the platform's private key can mint this.
	pub, _ := keys(t)
	_, attacker := keys(t)
	tok, _ := Sign(attacker, identity())
	if _, err := Verify(pub, tok, "inst_1", now); err == nil {
		t.Fatal("must not verify")
	}
}

func TestATokenForOneBotDoesNotOpenAnother(t *testing.T) {
	pub, priv := keys(t)
	tok, _ := Sign(priv, identity())
	if _, err := Verify(pub, tok, "inst_2", now); err == nil {
		t.Fatal("a token for inst_1 must not verify for inst_2")
	}
}

func TestATokenExpiresAndCannotBeKept(t *testing.T) {
	pub, priv := keys(t)
	tok, _ := Sign(priv, identity())
	if _, err := Verify(pub, tok, "inst_1", now.Add(TokenTTL)); err == nil {
		t.Fatal("expired")
	}
	if _, err := Verify(pub, tok, "inst_1", now.Add(-2*time.Minute)); err == nil {
		t.Fatal("issued in the future")
	}
}

func TestAHubCannotIssueLongLivedTokens(t *testing.T) {
	// A long token is a bearer credential. The contract refuses to sign one.
	_, priv := keys(t)
	i := identity()
	i.ExpiresAt = now.Add(24 * time.Hour)
	if _, err := Sign(priv, i); err == nil {
		t.Fatal("a day-long token must be refused at signing")
	}
}

func TestTamperingWithThePayloadBreaksIt(t *testing.T) {
	pub, priv := keys(t)
	tok, _ := Sign(priv, identity())
	msg, sig, _ := strings.Cut(tok, ".")
	// Flip a character in the payload.
	b := []byte(msg)
	b[len(b)/2] ^= 1
	if _, err := Verify(pub, string(b)+"."+sig, "inst_1", now); err == nil {
		t.Fatal("a changed payload must not verify")
	}
	for _, bad := range []string{"", "nodot", msg, "." + sig, msg + ".notbase64!"} {
		if _, err := Verify(pub, bad, "inst_1", now); err == nil {
			t.Errorf("token %q must be refused", bad)
		}
	}
}

func TestVerifyingWithNoKeyRefusesEverything(t *testing.T) {
	_, priv := keys(t)
	tok, _ := Sign(priv, identity())
	if _, err := Verify(nil, tok, "inst_1", now); err == nil {
		t.Fatal("no key, no trust")
	}
}
