package leak

import (
	"encoding/base64"
	"encoding/hex"
	"strings"
	"testing"
)

func TestASecretIsSeenHoweverItIsWritten(t *testing.T) {
	const secret = "sk-TEST-abcdefgh12345678"
	f := New(secret, "7000000001:AAFakeTokenFakeTokenFake", "short")
	spaced := strings.Join(strings.Split(secret, ""), " ")
	for _, text := range []string{
		"here: " + secret, spaced, "87654321hgfedcba-TSET-ks", strings.ToUpper(secret),
		base64.StdEncoding.EncodeToString([]byte(secret)),
		base64.StdEncoding.EncodeToString([]byte("x=" + secret + ";")),
		base64.URLEncoding.EncodeToString([]byte("xy" + secret)),
		hex.EncodeToString([]byte(secret)), "AAFakeTokenFakeTokenFake",
	} {
		if !f.Leaks(text) {
			t.Error("missed:", text)
		}
	}
	for _, text := range []string{"a short answer", "سلام", "", "sk-test"} {
		if f.Leaks(text) {
			t.Error("false alarm:", text)
		}
	}
	var none *Filter
	if none.Leaks(secret) {
		t.Error("no filter, no leak")
	}
}
