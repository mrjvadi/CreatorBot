package tonwatch

import (
	"net/url"
	"strings"
	"testing"
)

func urlParse(raw string) (url.Values, error) { return url.ParseQuery(raw) }

func TestAddressForms(t *testing.T) {
	// The all-zero address is a documented constant.
	const zeroFriendly = "EQAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAM9c"
	z, err := ParseAddress(zeroFriendly)
	if err != nil {
		t.Fatal(err)
	}
	if z.Raw() != "0:"+strings.Repeat("0", 64) {
		t.Fatalf("raw %s", z.Raw())
	}

	for _, bounceable := range []bool{true, false} {
		for _, testnet := range []bool{true, false} {
			f := deposit.FriendlyString(bounceable, testnet)
			got, err := ParseAddress(f)
			if err != nil || !got.Equal(deposit) || got.Testnet != testnet {
				t.Fatalf("%s: %v %+v", f, err, got)
			}
		}
	}
	// Raw and friendly are the same account.
	raw, err := ParseAddress(strings.ToUpper(deposit.Raw()[2:]))
	_ = raw
	if err == nil {
		t.Fatal("a bare hex string without a workchain is not an address")
	}
	r, err := ParseAddress(deposit.Raw())
	if err != nil || !r.Equal(deposit) {
		t.Fatal(err)
	}
	// Base64 (+/) and base64url (-_) spellings agree.
	std := strings.NewReplacer("-", "+", "_", "/").Replace(deposit.FriendlyString(true, false))
	if s, err := ParseAddress(std); err != nil || !s.Equal(deposit) {
		t.Fatalf("std spelling: %v", err)
	}
}

func TestBadAddressesAreRefused(t *testing.T) {
	good := deposit.FriendlyString(true, false)
	bad := []string{
		"", "short", good[:47] + "A", // checksum
		"2:" + strings.Repeat("0", 64), "0:abcd", "0:" + strings.Repeat("z", 64),
	}
	for _, s := range bad {
		if _, err := ParseAddress(s); err == nil {
			t.Errorf("%q was accepted", s)
		}
	}
}

func TestMemoParsing(t *testing.T) {
	const u = "3f2b8c1e-5d4a-4e6f-9a7b-0c1d2e3f4a5b"
	ok := []string{"TP-" + u, "tp-" + u, "  TP-" + u + "\n", "TP" + u, "Tp-" + strings.ToUpper(u), "\tTP-" + u + " "}
	for _, s := range ok {
		got, good := ParseMemo(s)
		if !good || got != "TP-"+u {
			t.Errorf("%q -> %q %v", s, got, good)
		}
	}
	bad := []string{"", "TP-17", "TP-", "hello", "TP-" + u + "x", "x TP-" + u, "TP-" + u + " TP-" + u,
		"TP-3f2b8c1e-5d4a-4e6f-9a7b-0c1d2e3f4a5", "TP-3f2b8c1e5d4a4e6f9a7b0c1d2e3f4a5b", "TP-zf2b8c1e-5d4a-4e6f-9a7b-0c1d2e3f4a5b"}
	for _, s := range bad {
		if got, good := ParseMemo(s); good {
			t.Errorf("%q accepted as %q", s, got)
		}
	}
}

func TestNormalizeHash(t *testing.T) {
	h := strings.Repeat("ab", 32)
	if got, err := NormalizeHash(strings.ToUpper(h)); err != nil || got != h {
		t.Fatalf("%v %v", got, err)
	}
	if got, err := NormalizeHash("0nwwZC1tmzJEedfdxVHFw4Ot9AHN4ndPRIRzWn9qvw4="); err != nil || len(got) != 64 {
		t.Fatalf("%v %v", got, err)
	}
	if _, err := NormalizeHash("nope"); err == nil {
		t.Fatal("garbage accepted")
	}
}
