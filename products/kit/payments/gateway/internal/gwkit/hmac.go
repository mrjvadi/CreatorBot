package gwkit

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
)

// SignedSHA256 reports, in constant time, whether sig is the hex HMAC-SHA256 of
// body under secret.
func SignedSHA256(secret string, body []byte, sig string) bool {
	got, err := hex.DecodeString(sig)
	if err != nil || secret == "" {
		return false
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return hmac.Equal(mac.Sum(nil), got)
}

// Same compares two secrets in constant time; an empty one matches nothing.
func Same(a, b string) bool {
	return a != "" && subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}
