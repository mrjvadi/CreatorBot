// Package panelv1 is how a rented product's web settings are reached.
//
// # The shape
//
// Every product serves its own admin pages, on an address only the platform's
// network can reach (productv1.EnvAdminAddr). A single public service — the
// hub — does the login, knows which instances a person administers, and
// reverse-proxies /bots/<instance>/... to that instance's admin address. One
// public URL, one login, every product owning its own pages.
//
// The product never sees a session, a cookie or a password. What it sees, on
// every proxied request, is one header carrying a short-lived token signed by
// the platform's Ed25519 key: "this request is from Telegram user N, for
// instance I, and I vouch for it until T". The product verifies the token
// with productv1.EnvPlatformKey — the same key it already holds for sponsored
// slots — and then decides, from its own admin table, what that user may do.
//
// # Why a signed token and not a header the hub sets
//
// A bare header can be set by anything that reaches the product's admin
// port. Inside a platform network that is every other container. The token
// can be set only by the holder of the platform's private key, which the
// products do not have and the hub does. It is also bound to one instance
// and expires in a minute, so a token captured from one request cannot be
// replayed against another bot or kept for later.
//
// # Why the bot's "open panel" link is a jump, not a login
//
// A product cannot mint a link that logs someone in: it has no key, and
// asking the hub for one over the bus would let anyone on the bus obtain a
// login link for any user (G-31). So /panel in a bot hands out the address of
// that bot's page on the hub, and the hub authenticates with Telegram's Login
// Widget — one click for a user already in Telegram. The link saves finding
// the bot in a list; it does not skip the door.
package panelv1

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// Headers the hub sets on every proxied request.
const (
	// HeaderIdentity carries the signed token. A product refuses any request
	// without a valid one.
	HeaderIdentity = "X-Panel-Identity"

	// HeaderPrefix is the public path prefix the product is mounted under,
	// e.g. "/bots/inst_1", so the product can render links that go back
	// through the hub.
	HeaderPrefix = "X-Panel-Prefix"
)

// TokenTTL is how long a token is good for. One request's worth, with room
// for a slow page. Short, because the token is the whole authorization.
const TokenTTL = 60 * time.Second

// Identity is what the hub vouches for.
type Identity struct {
	// Instance the request is for. A product compares it with its own id:
	// a token for another bot does not verify here, however genuine.
	Instance string `json:"instance"`

	// TelegramID is the person. The product looks them up in its own admin
	// table; the hub vouches for who they are, not for what they may do.
	TelegramID int64 `json:"telegram_id"`

	IssuedAt  time.Time `json:"issued_at"`
	ExpiresAt time.Time `json:"expires_at"`
}

// Validate checks the identity is well formed.
func (i Identity) Validate() error {
	switch {
	case strings.TrimSpace(i.Instance) == "":
		return fmt.Errorf("panelv1: identity carries no instance")
	case i.TelegramID == 0:
		return fmt.Errorf("panelv1: identity carries no telegram id")
	case i.ExpiresAt.IsZero() || !i.ExpiresAt.After(i.IssuedAt):
		return fmt.Errorf("panelv1: identity expiry is not after issue")
	case i.ExpiresAt.Sub(i.IssuedAt) > 10*time.Minute:
		// A hub that issued long tokens would be issuing bearer credentials.
		return fmt.Errorf("panelv1: identity lives too long (%s)", i.ExpiresAt.Sub(i.IssuedAt))
	}
	return nil
}

func canonical(i Identity) ([]byte, error) {
	i.IssuedAt = i.IssuedAt.UTC().Truncate(time.Second)
	i.ExpiresAt = i.ExpiresAt.UTC().Truncate(time.Second)
	return json.Marshal(i)
}

// Sign produces the header value: base64(json).base64(signature).
func Sign(key ed25519.PrivateKey, i Identity) (string, error) {
	if err := i.Validate(); err != nil {
		return "", err
	}
	msg, err := canonical(i)
	if err != nil {
		return "", fmt.Errorf("panelv1: encode: %w", err)
	}
	enc := base64.RawURLEncoding
	return enc.EncodeToString(msg) + "." + enc.EncodeToString(ed25519.Sign(key, msg)), nil
}

// Verify checks a header value is from the platform, for this instance, and
// current. It returns the identity.
func Verify(key ed25519.PublicKey, token, instance string, now time.Time) (Identity, error) {
	if len(key) != ed25519.PublicKeySize {
		return Identity{}, fmt.Errorf("panelv1: no platform key to verify with")
	}
	msgPart, sigPart, ok := strings.Cut(token, ".")
	if !ok {
		return Identity{}, fmt.Errorf("panelv1: token is not in the expected form")
	}
	enc := base64.RawURLEncoding
	msg, err := enc.DecodeString(msgPart)
	if err != nil {
		return Identity{}, fmt.Errorf("panelv1: token payload is not base64")
	}
	sig, err := enc.DecodeString(sigPart)
	if err != nil || len(sig) != ed25519.SignatureSize {
		return Identity{}, fmt.Errorf("panelv1: token signature is malformed")
	}
	if !ed25519.Verify(key, msg, sig) {
		return Identity{}, fmt.Errorf("panelv1: signature does not verify: this request is not from the hub")
	}
	var i Identity
	if err := json.Unmarshal(msg, &i); err != nil {
		return Identity{}, fmt.Errorf("panelv1: token payload does not decode")
	}
	if err := i.Validate(); err != nil {
		return Identity{}, err
	}
	// Re-encode and compare: what was signed must be exactly what we parsed,
	// so a payload with extra fields or different formatting cannot ride in
	// on a signature made for a canonical one.
	again, _ := canonical(i)
	if string(again) != string(msg) {
		return Identity{}, fmt.Errorf("panelv1: token payload is not canonical")
	}
	switch {
	case i.Instance != instance:
		return Identity{}, fmt.Errorf("panelv1: token is for instance %q, not %q", i.Instance, instance)
	case !now.Before(i.ExpiresAt):
		return Identity{}, fmt.Errorf("panelv1: token expired at %s", i.ExpiresAt.Format(time.RFC3339))
	case now.Before(i.IssuedAt.Add(-time.Minute)):
		// Issued in the future: a clock that is badly off, or a forged
		// timestamp. Either way, not now.
		return Identity{}, fmt.Errorf("panelv1: token is issued in the future")
	}
	return i, nil
}

// PathFor is the hub path that reaches an instance's pages.
func PathFor(instance string) string { return "/bots/" + instance }
