// Package servicekey derives a service's key from the platform's master
// secret: HMAC-SHA256(master, service id), hex. The wallet, creator and every
// caller compute the same thing, so there is nothing to distribute and one
// secret to rotate. The wallet and creator keep their own copy of this
// function in their auth packages on purpose (they verify; a shared package
// they depend on would be a shared place to get it wrong); callers use this.
package servicekey

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
)

// Derive returns the key serviceID presents.
func Derive(masterSecret, serviceID string) string {
	mac := hmac.New(sha256.New, []byte(masterSecret))
	mac.Write([]byte(serviceID))
	return hex.EncodeToString(mac.Sum(nil))
}
