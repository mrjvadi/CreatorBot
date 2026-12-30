package productv1

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
)

// OutgoingPassword is an instance's credential at the outgoing proxy (the
// user name is the instance id). The control plane puts it in the instance's
// environment and the proxy derives it again, so neither keeps a list of
// secrets. It is a secret: never logged.
func OutgoingPassword(key []byte, instance string) string {
	m := hmac.New(sha256.New, key)
	_, _ = m.Write([]byte("outgoing\n" + instance))
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

// How the outgoing proxy marks "no edge can take this", so an instance can
// tell it from a panel that does not answer.
const (
	HeaderOutgoingReason = "X-Outgoing-Reason"
	OutgoingNoExit       = "no-exit"
)
