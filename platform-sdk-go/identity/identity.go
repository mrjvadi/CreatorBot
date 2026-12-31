// Package identity is the per-service and per-instance identity of the
// platform (LAW-SECCLOSE-01, LAW-SECCLOSE-02).
//
// Every service and every rented bot instance holds its own Ed25519 private
// signing key and no other identity's key. There is no shared master secret:
// a responder holds only a registry of public keys, which can be distributed
// freely. Every bus message is signed over its subject, payload hash, a
// random nonce, issued-at and expiry; the receiver verifies the signature,
// the subject binding and the expiry and refuses a replayed nonce. The
// verified signer is the identity: an identity field inside the payload is a
// claim that must match the signer, never a source of identity.
//
// The envelope shape and canonical bytes match kit/signedenvelope so the two
// verifiers agree on what a signed message is. This file is byte-identical
// in both platform-sdk-go trees; change it once and copy it, never fork it.
package identity

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"sync"
	"time"
)

// Environment variables that carry one identity. A central service uses the
// SERVICE_* names; a rented instance uses PRODUCT_* for its own id and key
// and the same SERVICE_PUBLIC_KEYS registry (public keys are not secret).
const (
	EnvID          = "SERVICE_IDENTITY_ID"
	EnvSigningKey  = "SERVICE_SIGNING_KEY"
	EnvSigningFile = "SERVICE_SIGNING_KEY_FILE"
	EnvPublicKeys  = "SERVICE_PUBLIC_KEYS"
	EnvPublicFile  = "SERVICE_PUBLIC_KEYS_FILE"

	EnvInstanceID    = "PRODUCT_INSTANCE_ID"
	EnvInstanceKey   = "PRODUCT_SIGNING_KEY"
	EnvInstanceKeyF  = "PRODUCT_SIGNING_KEY_FILE"
	Version          = 1
	MaxTTL           = 5 * time.Minute
	MaxClockSkew     = 30 * time.Second
	DefaultTTL       = 2 * time.Minute
	replySubjectMark = "#reply"
)

var (
	ErrUnsigned        = errors.New("identity: unsigned envelope")
	ErrBadSignature    = errors.New("identity: bad signature")
	ErrUnknownSigner   = errors.New("identity: unknown signer")
	ErrExpired         = errors.New("identity: envelope expired or not yet valid")
	ErrReplay          = errors.New("identity: nonce replay")
	ErrSubjectMismatch = errors.New("identity: subject mismatch")
	ErrClaimMismatch   = errors.New("identity: payload identity claim does not match the verified signer")
	ErrBadEnvelope     = errors.New("identity: bad envelope")
	ErrNotConfigured   = errors.New("identity: signing key or public key registry is not configured")
)

// Envelope is the wire form. Payload is the original JSON, untouched.
type Envelope struct {
	Version   int             `json:"v"`
	Signer    string          `json:"signer"`
	Subject   string          `json:"subject"`
	Nonce     string          `json:"nonce"`
	IssuedAt  int64           `json:"issued_at"`
	ExpiresAt int64           `json:"expires_at"`
	Payload   json.RawMessage `json:"payload"`
	Signature string          `json:"signature"`
}

// Signer is one identity's own key. The private key never leaves the process
// that owns the identity and is never derived from a shared secret.
type Signer struct {
	ID   string
	priv ed25519.PrivateKey
}

// NewSigner builds a signer from a 32-byte seed or a 64-byte private key.
func NewSigner(id string, key []byte) (*Signer, error) {
	if err := ValidID(id); err != nil {
		return nil, err
	}
	switch len(key) {
	case ed25519.SeedSize:
		return &Signer{ID: id, priv: ed25519.NewKeyFromSeed(key)}, nil
	case ed25519.PrivateKeySize:
		return &Signer{ID: id, priv: ed25519.PrivateKey(append([]byte(nil), key...))}, nil
	default:
		return nil, fmt.Errorf("%w: signing key is %d bytes, want a %d byte seed or %d byte key",
			ErrNotConfigured, len(key), ed25519.SeedSize, ed25519.PrivateKeySize)
	}
}

// Generate mints a fresh identity key pair. Provisioning calls this once per
// service or instance, stores the seed with that identity only and registers
// the public key.
func Generate(id string) (signer *Signer, seed []byte, pub ed25519.PublicKey, err error) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, nil, nil, err
	}
	s, err := NewSigner(id, priv)
	if err != nil {
		return nil, nil, nil, err
	}
	return s, priv.Seed(), pub, nil
}

// Public returns this identity's public key, for the registry.
func (s *Signer) Public() ed25519.PublicKey {
	return s.priv.Public().(ed25519.PublicKey)
}

// ValidID reports whether id can be one identity: a service name or an
// instance id, never whitespace or a subject wildcard.
func ValidID(id string) error {
	if id == "" || len(id) > 128 || strings.ContainsAny(id, " \t\r\n.*>#") {
		return fmt.Errorf("%w: invalid identity id %q", ErrNotConfigured, id)
	}
	return nil
}

func canonical(env Envelope) []byte {
	h := sha256.Sum256(env.Payload)
	var b []byte
	put := func(s string) {
		var n [4]byte
		binary.BigEndian.PutUint32(n[:], uint32(len(s)))
		b = append(b, n[:]...)
		b = append(b, s...)
	}
	put("creatorbot/nats-signed-envelope/v1")
	put(env.Signer)
	put(env.Subject)
	put(env.Nonce)
	put(fmt.Sprint(env.IssuedAt))
	put(fmt.Sprint(env.ExpiresAt))
	b = append(b, h[:]...)
	return b
}

// Sign wraps payload for subject under this identity's own key.
func (s *Signer) Sign(subject string, payload []byte, ttl time.Duration, now time.Time) (Envelope, error) {
	if s == nil || subject == "" || len(payload) == 0 {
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
		Version:   Version,
		Signer:    s.ID,
		Subject:   subject,
		Nonce:     base64.RawURLEncoding.EncodeToString(raw),
		IssuedAt:  now.Unix(),
		ExpiresAt: now.Add(ttl).Unix(),
		Payload:   json.RawMessage(payload),
	}
	env.Signature = base64.RawURLEncoding.EncodeToString(ed25519.Sign(s.priv, canonical(env)))
	return env, nil
}

// ReplySubject is the subject a reply envelope is bound to, so a captured
// request cannot be reflected back as its own reply.
func ReplySubject(subject string) string { return subject + replySubjectMark }

// Registry is the set of trusted public keys, by identity id. It holds no
// secret and is the same file for every responder.
type Registry map[string]ed25519.PublicKey

// ParseRegistry reads lines of "id=base64-public-key" (hex also accepted),
// separated by newlines, commas or semicolons. Blank lines and #-comments
// are ignored. A malformed entry is an error, never silently dropped: a
// registry that quietly lost a service would refuse it in production.
func ParseRegistry(raw string) (Registry, error) {
	reg := Registry{}
	fields := strings.FieldsFunc(raw, func(r rune) bool {
		return r == '\n' || r == ',' || r == ';' || r == '\r'
	})
	for _, f := range fields {
		f = strings.TrimSpace(f)
		if f == "" || strings.HasPrefix(f, "#") {
			continue
		}
		id, key, ok := strings.Cut(f, "=")
		id, key = strings.TrimSpace(id), strings.TrimSpace(key)
		if !ok || ValidID(id) != nil {
			return nil, fmt.Errorf("%w: bad registry entry %q", ErrNotConfigured, f)
		}
		pub, err := decodeKey(key)
		if err != nil || len(pub) != ed25519.PublicKeySize {
			return nil, fmt.Errorf("%w: registry key for %q is not an Ed25519 public key", ErrNotConfigured, id)
		}
		if _, dup := reg[id]; dup {
			return nil, fmt.Errorf("%w: registry lists %q twice", ErrNotConfigured, id)
		}
		reg[id] = ed25519.PublicKey(pub)
	}
	if len(reg) == 0 {
		return nil, fmt.Errorf("%w: public key registry is empty", ErrNotConfigured)
	}
	return reg, nil
}

// Format renders the registry in ParseRegistry's form, sorted by id.
func (r Registry) Format() string {
	ids := make([]string, 0, len(r))
	for id := range r {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	var b strings.Builder
	for _, id := range ids {
		fmt.Fprintf(&b, "%s=%s\n", id, base64.RawURLEncoding.EncodeToString(r[id]))
	}
	return b.String()
}

func decodeKey(s string) ([]byte, error) {
	if raw, err := base64.RawURLEncoding.DecodeString(s); err == nil {
		return raw, nil
	}
	if raw, err := base64.StdEncoding.DecodeString(s); err == nil {
		return raw, nil
	}
	return hex.DecodeString(s)
}

// ReplayCache remembers seen (signer, nonce) pairs until envelope expiry.
type ReplayCache struct {
	mu   sync.Mutex
	seen map[string]int64
}

func NewReplayCache() *ReplayCache { return &ReplayCache{seen: map[string]int64{}} }

// CheckAndRecord atomically rejects a replayed nonce and records a new one.
func (c *ReplayCache) CheckAndRecord(signer, nonce string, expiresAt, now int64) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	for k, exp := range c.seen {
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

// Verify fails closed and returns the verified signer. The nonce is recorded
// only after the signature proves valid, so forged nonces cannot poison the
// cache and lock out the real identity.
func Verify(reg Registry, subject string, env Envelope, cache *ReplayCache, now time.Time) (string, error) {
	if env.Version != Version || env.Signer == "" || len(env.Payload) == 0 {
		return "", ErrBadEnvelope
	}
	if raw, err := base64.RawURLEncoding.DecodeString(env.Nonce); err != nil || len(raw) < 16 {
		return "", fmt.Errorf("%w: nonce too short", ErrBadEnvelope)
	}
	if env.Signature == "" {
		return "", ErrUnsigned
	}
	if env.Subject != subject {
		return "", fmt.Errorf("%w: envelope %q != delivered %q", ErrSubjectMismatch, env.Subject, subject)
	}
	if env.ExpiresAt <= env.IssuedAt || env.ExpiresAt-env.IssuedAt > int64(MaxTTL/time.Second) {
		return "", fmt.Errorf("%w: bad validity window", ErrBadEnvelope)
	}
	if now.Unix() > env.ExpiresAt || now.Unix()+int64(MaxClockSkew/time.Second) < env.IssuedAt {
		return "", ErrExpired
	}
	pub, ok := reg[env.Signer]
	if !ok || len(pub) != ed25519.PublicKeySize {
		return "", fmt.Errorf("%w: %q", ErrUnknownSigner, env.Signer)
	}
	sig, err := base64.RawURLEncoding.DecodeString(env.Signature)
	if err != nil || !ed25519.Verify(pub, canonical(env), sig) {
		return "", ErrBadSignature
	}
	if cache == nil {
		return "", fmt.Errorf("%w: replay cache required", ErrBadEnvelope)
	}
	if err := cache.CheckAndRecord(env.Signer, env.Nonce, env.ExpiresAt, now.Unix()); err != nil {
		return "", err
	}
	return env.Signer, nil
}

// CentralServices are the platform's own service identities. A signer outside
// this set is a rented instance, so a payload naming an instance must name
// the signer itself (LAW-SECCLOSE-01).
var CentralServices = map[string]bool{
	"creator": true, "creatorbot": true, "wallet": true, "walletbot": true,
	"ads": true, "adsbot": true, "panel": true, "edge": true,
	"memberbot": true, "groupwatch": true, "platformbots": true,
	"tgagent": true, "tgagent-client": true, "mediaarchive": true,
	"aigate": true, "monitor": true, "baseprog": true, "emojisearch": true,
	"nilagent": true, "nilops": true, "botmanager": true, "apimanager": true,
	"e2e": true,
}

// IsCentral reports whether signer is a platform service rather than a
// rented instance. Agent identities are per server: "agent-<server>".
func IsCentral(signer string) bool {
	return CentralServices[signer] || strings.HasPrefix(signer, "agent-")
}

// CheckClaim refuses a payload whose identity claim differs from the
// verified signer. It reads the claim shapes the contracts use:
// caller.service_id, a top-level service_id, and instance/instance_id for a
// non-central (instance) signer. A payload with no claim is fine: the signer
// in context is the identity either way.
func CheckClaim(signer string, payload []byte) error {
	var probe struct {
		Caller     json.RawMessage `json:"caller"`
		ServiceID  string `json:"service_id"`
		Instance   string `json:"instance"`
		InstanceID string `json:"instance_id"`
	}
	if err := json.Unmarshal(payload, &probe); err != nil {
		return nil // not an object claim; the handler's own decode decides
	}
	// caller is either an object with service_id or a plain string id
	// (member/v1); both are claims that must be the signer.
	var callerObj struct {
		ServiceID string `json:"service_id"`
	}
	var callerStr string
	claim := ""
	if json.Unmarshal(probe.Caller, &callerObj) == nil {
		claim = callerObj.ServiceID
	} else if json.Unmarshal(probe.Caller, &callerStr) == nil {
		claim = callerStr
	}
	if claim != "" && claim != signer {
		return fmt.Errorf("%w: caller %q signed by %q", ErrClaimMismatch, claim, signer)
	}
	if probe.ServiceID != "" && probe.ServiceID != signer {
		return fmt.Errorf("%w: service_id %q signed by %q", ErrClaimMismatch, probe.ServiceID, signer)
	}
	if !IsCentral(signer) {
		for _, claim := range []string{probe.Instance, probe.InstanceID} {
			if claim != "" && claim != signer {
				return fmt.Errorf("%w: instance %q signed by %q", ErrClaimMismatch, claim, signer)
			}
		}
	}
	return nil
}

type ctxKey struct{}

// WithSigner puts the verified signer in ctx. The transport calls this after
// Verify; tests call it to stand in for a verified delivery.
func WithSigner(ctx context.Context, signer string) context.Context {
	return context.WithValue(ctx, ctxKey{}, signer)
}

// SignerOf returns the verified signer the transport put in ctx.
func SignerOf(ctx context.Context) (string, bool) {
	s, ok := ctx.Value(ctxKey{}).(string)
	return s, ok && s != ""
}

// Matches reports whether ctx carries a verified signer equal to id. When
// ctx carries no signer the call did not arrive over the bus (an in-process
// call from trusted code or a unit test); the bus entry point is what
// refuses unsigned deliveries, and it always sets the signer. A signer that
// is present and different is always refused.
func Matches(ctx context.Context, id string) bool {
	signer, ok := SignerOf(ctx)
	return !ok || signer == id
}

func envFirst(names ...string) string {
	for _, n := range names {
		if v := strings.TrimSpace(os.Getenv(n)); v != "" {
			return v
		}
	}
	return ""
}

func readKeyEnv(inlineNames, fileNames []string) (string, error) {
	inline := envFirst(inlineNames...)
	file := envFirst(fileNames...)
	switch {
	case inline != "" && file != "":
		return "", fmt.Errorf("%w: both an inline key and a key file are set; use one", ErrNotConfigured)
	case inline != "":
		return inline, nil
	case file != "":
		raw, err := os.ReadFile(file)
		if err != nil {
			return "", fmt.Errorf("%w: reading key file: %v", ErrNotConfigured, err)
		}
		return strings.TrimSpace(string(raw)), nil
	}
	return "", nil
}

// LoadSignerFromEnv loads this process's own identity. A central service
// sets SERVICE_IDENTITY_ID and SERVICE_SIGNING_KEY[_FILE]; a rented instance
// sets PRODUCT_INSTANCE_ID and PRODUCT_SIGNING_KEY[_FILE], so its identity
// id is the instance id from its credential, never from a request.
func LoadSignerFromEnv() (*Signer, error) {
	id := envFirst(EnvID, EnvInstanceID)
	raw, err := readKeyEnv(
		[]string{EnvSigningKey, EnvInstanceKey},
		[]string{EnvSigningFile, EnvInstanceKeyF})
	if err != nil {
		return nil, err
	}
	if id == "" || raw == "" {
		return nil, fmt.Errorf("%w: set %s/%s and %s/%s (or the _FILE forms)",
			ErrNotConfigured, EnvID, EnvInstanceID, EnvSigningKey, EnvInstanceKey)
	}
	key, err := decodeKey(raw)
	if err != nil {
		return nil, fmt.Errorf("%w: signing key is not base64 or hex", ErrNotConfigured)
	}
	return NewSigner(id, key)
}

// LoadRegistryFromEnv loads the public key registry every responder holds.
func LoadRegistryFromEnv() (Registry, error) {
	raw, err := readKeyEnv([]string{EnvPublicKeys}, []string{EnvPublicFile})
	if err != nil {
		return nil, err
	}
	if raw == "" {
		return nil, fmt.Errorf("%w: set %s or %s", ErrNotConfigured, EnvPublicKeys, EnvPublicFile)
	}
	return ParseRegistry(raw)
}

// ConfiguredInEnv reports whether any identity variable is set, so a caller
// can tell "not provisioned yet" from a half-provisioned identity.
func ConfiguredInEnv() bool {
	for _, n := range []string{EnvID, EnvInstanceID, EnvSigningKey, EnvSigningFile,
		EnvInstanceKey, EnvInstanceKeyF, EnvPublicKeys, EnvPublicFile} {
		if strings.TrimSpace(os.Getenv(n)) != "" {
			return true
		}
	}
	return false
}
