package lookup

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
)

func computeKey(secret, id string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(id))
	return hex.EncodeToString(mac.Sum(nil))
}
