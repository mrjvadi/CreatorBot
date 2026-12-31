// Package signedenvelope is the one shared signed NATS envelope
// (LAW-NATS-09): every NATS message is signed with a per-service or
// per-instance Ed25519 key, bound to subject + payload + nonce +
// issued-at + expiry + signer. Receivers verify signature, subject
// binding, expiry and nonce replay, and fail closed. A static bearer
// (ServiceKey derived from a shared secret) is never authentication
// for money/admin subjects. This file is byte-identical in both kit
// trees; change it once and copy it, never fork it.
package signedenvelope

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
)

const Version = 1

// MaxTTL caps envelope lifetime; money/admin callers should use far less.
const MaxTTL = 5 * time.Minute

// MaxClockSkew tolerates small clock drift on issued-at.
const MaxClockSkew = 30 * time.Second

var (
	ErrUnsigned        = errors.New("kit/signedenvelope: unsigned envelope")
	ErrBadSignature    = errors.New("kit/signedenvelope: bad signature")
	ErrUnknownSigner   = errors.New("kit/signedenvelope: unknown signer")
	ErrExpired         = errors.New("kit/signedenvelope: envelope expired or not yet valid")
	ErrReplay          = errors.New("kit/signedenvelope: nonce replay")
	ErrSubjectMismatch = errors.New("kit/signedenvelope: subject mismatch")
	ErrStaticBearer    = errors.New("kit/signedenvelope: static bearer/shared secret forbidden for money/admin subject")
	ErrBadEnvelope     = errors.New("kit/signedenvelope: bad envelope")
)

// Envelope is the wire form. Payload is the original JSON, untouched.
type Envelope struct {
	Version   int             `json:"v"`
	Signer    string          `json:"signer"` // per-service or per-instance id
	Subject   string          `json:"subject"`
	Nonce     string          `json:"nonce"`      // base64url, 16 random bytes
	IssuedAt  int64           `json:"issued_at"`  // unix seconds
	ExpiresAt int64           `json:"expires_at"` // unix seconds
	Payload   json.RawMessage `json:"payload"`
	Signature string          `json:"signature"` // base64url Ed25519
}

// KeyResolver returns the trusted public key for a signer id. It must
// be backed by the registry/ACL, never by data inside the message.
type KeyResolver func(signer string) (ed25519.PublicKey, bool)

func canonical(env Envelope) []byte {
	h := sha256.Sum256(env.Payload)
	var b []byte
	put := func(s string) {
		var n [4]byte
		binary.BigEndian.PutUint32(n[:], uint32(len(s)))
		b = append(b, n[:]...)
		b = append(b, s...)
	}
	put("creatorbot/nats-signed-envelope/v1") // domain separation
	put(env.Signer)
	put(env.Subject)
	put(env.Nonce)
	put(fmt.Sprint(env.IssuedAt))
	put(fmt.Sprint(env.ExpiresAt))
	b = append(b, h[:]...)
	return b
}

// Sign builds and signs an envelope. priv is the signer's own
// per-service/per-instance key; there is no shared-secret path.
func Sign(priv ed25519.PrivateKey, signer, subject string, payload json.RawMessage, ttl time.Duration, now time.Time) (Envelope, error) {
	if len(priv) != ed25519.PrivateKeySize || signer == "" || subject == "" || len(payload) == 0 {
		return Envelope{}, ErrBadEnvelope
	}
	if ttl <= 0 || ttl > MaxTTL {
		return Envelope{}, fmt.Errorf("%w: ttl out of range", ErrBadEnvelope)
	}
	raw := make([]byte, 16)
	if _, err := rand.Read(raw); err != nil {
		return Envelope{}, err
	}
	env := Envelope{
		Version: Version, Signer: signer, Subject: subject,
		Nonce:     base64.RawURLEncoding.EncodeToString(raw),
		IssuedAt:  now.Unix(),
		ExpiresAt: now.Add(ttl).Unix(),
		Payload:   payload,
	}
	env.Signature = base64.RawURLEncoding.EncodeToString(ed25519.Sign(priv, canonical(env)))
	return env, nil
}

// ReplayCache remembers seen (signer, nonce) until envelope expiry.
type ReplayCache struct {
	mu   sync.Mutex
	seen map[string]int64 // signer+"\x00"+nonce -> expires_at
}

func NewReplayCache() *ReplayCache { return &ReplayCache{seen: map[string]int64{}} }

// CheckAndRecord atomically rejects a replayed nonce and records a new one.
func (c *ReplayCache) CheckAndRecord(signer, nonce string, expiresAt, now int64) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	for k, exp := range c.seen { // purge expired; cache stays TTL-bounded
		if exp < now {
			delete(c.seen, k)
		}
	}
	key := signer + "\x00" + nonce
	if _, dup := c.seen[key]; dup {
		return ErrReplay
	}
	c.seen[key] = expiresAt
	return nil
}

// Verify fails closed: version, signer, subject binding, expiry
// window, signature, then nonce replay (recorded only after the
// signature proves valid, so forged nonces cannot poison the cache).
func Verify(resolve KeyResolver, subject string, env Envelope, cache *ReplayCache, now time.Time) error {
	if env.Version != Version || env.Signer == "" || len(env.Payload) == 0 {
		return ErrBadEnvelope
	}
	if raw, err := base64.RawURLEncoding.DecodeString(env.Nonce); err != nil || len(raw) < 16 {
		return fmt.Errorf("%w: nonce too short", ErrBadEnvelope)
	}
	if env.Signature == "" {
		return ErrUnsigned
	}
	if env.Subject != subject {
		return fmt.Errorf("%w: envelope %q != delivered %q", ErrSubjectMismatch, env.Subject, subject)
	}
	if env.ExpiresAt <= env.IssuedAt || env.ExpiresAt-env.IssuedAt > int64(MaxTTL/time.Second) {
		return fmt.Errorf("%w: bad validity window", ErrBadEnvelope)
	}
	if now.Unix() > env.ExpiresAt || now.Unix()+int64(MaxClockSkew/time.Second) < env.IssuedAt {
		return ErrExpired
	}
	pub, ok := resolve(env.Signer)
	if !ok || len(pub) != ed25519.PublicKeySize {
		return fmt.Errorf("%w: %q", ErrUnknownSigner, env.Signer)
	}
	sig, err := base64.RawURLEncoding.DecodeString(env.Signature)
	if err != nil || !ed25519.Verify(pub, canonical(env), sig) {
		return ErrBadSignature
	}
	if cache == nil {
		return fmt.Errorf("%w: replay cache required", ErrBadEnvelope)
	}
	return cache.CheckAndRecord(env.Signer, env.Nonce, env.ExpiresAt, now.Unix())
}

// moneyAdminTokens mark subjects where a static bearer is forbidden
// and a signed envelope is mandatory (LAW-NATS-09).
var moneyAdminTokens = []string{
	"wallet", "pay.", "botpay", "withdraw", "refund", "transfer",
	"credit", "debit", "deduct", "topup", "purchase", "renew",
	"settle", "settlement", "fund", "hold", "capture", "release",
	"void", "admin", "deploy", "agent.provision", "agent.teardown",
	"login", "webhook.register", "keys.", "license.issue",
	"license.revoke", "entitlement.changed", "token.set", "restart",
	"upgrade", "rollback", "payments.refund", "cdn.delete",
	"fetch-external", "sponsor.", "pool.add", "pool.remove", "poster",
	"ads.decide", "ads.ban", "domain.add", "domain.remove",
}

// IsMoneyOrAdminSubject reports whether the subject moves money or
// controls the platform. Classification is deny-by-default friendly:
// unknown families are not auto-trusted, callers still Verify.
func IsMoneyOrAdminSubject(subject string) bool {
	s := strings.ToLower(subject)
	for _, t := range moneyAdminTokens {
		if strings.Contains(s, t) {
			return true
		}
	}
	return false
}

// RequireSigned is the fail-closed guard for contract validation
// points: money/admin subjects must carry a valid signed envelope;
// a payload that only presents a static service_key is rejected
// with ErrStaticBearer even if that key would have matched.
func RequireSigned(resolve KeyResolver, subject string, env *Envelope, cache *ReplayCache, now time.Time) error {
	if !IsMoneyOrAdminSubject(subject) {
		if env == nil {
			return nil // non-money path: migration pending, ACL still applies
		}
		return Verify(resolve, subject, *env, cache, now)
	}
	if env == nil || env.Signature == "" {
		return fmt.Errorf("%w: %s", ErrStaticBearer, subject)
	}
	return Verify(resolve, subject, *env, cache, now)
}
