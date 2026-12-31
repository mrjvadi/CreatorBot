package plantype

// Dynamic entitlement (owner correction 2026-12-31): plan type is NEVER a
// static env value inside the Docker container. Env carries only bootstrap
// identity (PRODUCT_INSTANCE_ID) and the entitlement issuer public key
// (ENTITLEMENT_ISSUER_PUBKEY, base64 Ed25519). The live plan arrives as a
// signed claim from Creator/entitlement issuer over NATS, by query and by
// change event, and is applied immediately without recreating the container
// or restarting the bot. Paid expiry flips to free by the claim's own
// expires_at check even if the change event is missed; renewal extends it.
// No fresh proof within the short cache TTL fails closed to free.

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

// NATS contract for every bot (LAW-BOTADMIN-01 plan-type rule).
const (
	// SubjectGet is the request/reply query: bot asks, issuer answers with a
	// signed Claim for exactly the instance_id in the request credential.
	SubjectGet = "svc.v1.creator.entitlement.get"
	// SubjectChangedPrefix + instance_id is the change event subject.
	SubjectChangedPrefix = "evt.v1.creator.entitlement.changed."
)

// DefaultProofTTL bounds how long a verified claim is trusted without a
// fresh query answer. Short on purpose: paid must be re-proven.
const DefaultProofTTL = 5 * time.Minute

const clockSkew = 2 * time.Minute

// Claim is the signed entitlement. Version is monotonic per instance;
// Nonce makes every issuance unique so a captured claim cannot be replayed
// after a newer one, and the same claim twice is rejected.
type Claim struct {
	InstanceID string    `json:"instance_id"`
	PlanType   string    `json:"plan_type"` // canonical: free | paid
	IssuedAt   time.Time `json:"issued_at"`
	ExpiresAt  time.Time `json:"expires_at"` // paid expiry; zero for free
	Version    uint64    `json:"version"`
	Nonce      string    `json:"nonce"`
}

// SignedClaim is the wire form on NATS (query reply and change event alike).
type SignedClaim struct {
	Claim     Claim  `json:"claim"`
	Signature string `json:"signature"` // base64 Ed25519 over Claim.canonical()
}

func (c Claim) canonical() []byte {
	parts := []string{"entitlement/v1", c.InstanceID, string(Parse(c.PlanType)),
		strconv.FormatInt(c.IssuedAt.Unix(), 10), strconv.FormatInt(c.ExpiresAt.Unix(), 10),
		strconv.FormatUint(c.Version, 10), c.Nonce}
	var b strings.Builder
	for _, part := range parts {
		b.WriteString(strconv.Itoa(len(part)))
		b.WriteByte(':')
		b.WriteString(part)
		b.WriteByte('\n')
	}
	return []byte(b.String())
}

// Sign is the issuer side (Creator). Bots only verify.
func Sign(key ed25519.PrivateKey, c Claim) (SignedClaim, error) {
	if len(key) != ed25519.PrivateKeySize {
		return SignedClaim{}, errors.New("plantype: bad issuer key")
	}
	c.PlanType = string(Parse(c.PlanType))
	return SignedClaim{Claim: c, Signature: base64.StdEncoding.EncodeToString(ed25519.Sign(key, c.canonical()))}, nil
}

// Resolver holds the live plan for one instance. Safe for concurrent use.
// PlanProvider for kit/forcejoin is Resolver.Plan.
type Resolver struct {
	InstanceID  string
	IssuerKey   ed25519.PublicKey  // nil: nothing is ever proven paid
	InstanceKey ed25519.PrivateKey // per-instance identity signing get requests; nil: issuer rejects
	ProofTTL    time.Duration      // 0: DefaultProofTTL
	Now         func() time.Time   // nil: time.Now
	OnChange    func(Type)         // called when the effective plan flips

	mu       sync.Mutex
	cbMu     sync.Mutex // serializes OnChange in flip order
	claim    *Claim
	provenAt time.Time
	seen     map[string]bool // nonce of applied claims (replay guard)
	lastType Type
}

func (r *Resolver) now() time.Time {
	if r.Now != nil {
		return r.Now()
	}
	return time.Now()
}

func (r *Resolver) ttl() time.Duration {
	if r.ProofTTL > 0 {
		return r.ProofTTL
	}
	return DefaultProofTTL
}

// Apply verifies and installs a signed claim immediately (event or query
// reply). Forged, foreign-instance, stale-version, replayed and
// future-dated claims are rejected and change nothing.
func (r *Resolver) Apply(sc SignedClaim) error {
	c := sc.Claim
	if r.InstanceID == "" || c.InstanceID != r.InstanceID {
		return errors.New("plantype: claim for another instance")
	}
	if len(r.IssuerKey) != ed25519.PublicKeySize {
		return errors.New("plantype: no issuer key, paid cannot be proven")
	}
	sig, err := base64.StdEncoding.DecodeString(sc.Signature)
	if err != nil || !ed25519.Verify(r.IssuerKey, c.canonical(), sig) {
		return errors.New("plantype: forged entitlement claim")
	}
	if c.Nonce == "" {
		return errors.New("plantype: claim without nonce")
	}
	now := r.now()
	if c.IssuedAt.After(now.Add(clockSkew)) {
		return errors.New("plantype: claim issued in the future")
	}
	if now.Sub(c.IssuedAt) > r.ttl()+clockSkew {
		return errors.New("plantype: claim too old (restart/replay guard)")
	}
	if Parse(c.PlanType) == Paid && c.ExpiresAt.IsZero() {
		return errors.New("plantype: paid claim without expires_at")
	}
	r.mu.Lock()
	if r.seen[c.Nonce] {
		r.mu.Unlock()
		return errors.New("plantype: replayed entitlement claim")
	}
	if r.claim != nil && c.Version <= r.claim.Version {
		r.mu.Unlock()
		return errors.New("plantype: stale entitlement version")
	}
	cp := c
	r.claim = &cp
	r.provenAt = now
	r.seen = map[string]bool{c.Nonce: true} // version monotonic covers older
	t, flipped := r.flipLocked()
	r.mu.Unlock()
	r.notify(t, flipped)
	return nil
}

// Plan is the effective plan right now. Paid only while a verified claim
// says paid, its expires_at has not passed, and the proof is fresh within
// ProofTTL. Everything else is free (fail-closed): expiry flips to free by
// this check alone, even if the change event was missed.
func (r *Resolver) Plan() string {
	r.mu.Lock()
	t := r.effectiveLocked(r.now())
	_, flipped := r.flipToLocked(t)
	r.mu.Unlock()
	r.notify(t, flipped)
	return string(t)
}

// notify runs OnChange synchronously, serialized, never under mu.
func (r *Resolver) notify(t Type, flipped bool) {
	if !flipped || r.OnChange == nil {
		return
	}
	r.cbMu.Lock()
	defer r.cbMu.Unlock()
	defer func() { _ = recover() }() // a panicking callback must not kill the bot
	r.OnChange(t)
}

func (r *Resolver) effectiveLocked(now time.Time) Type {
	if r.claim == nil || Parse(r.claim.PlanType) != Paid {
		return Free
	}
	if !r.claim.ExpiresAt.IsZero() && !now.Before(r.claim.ExpiresAt) {
		return Free // paid expired: free again, no event needed
	}
	if now.Sub(r.provenAt) > r.ttl() {
		return Free // no fresh proof: fail closed
	}
	return Paid
}

func (r *Resolver) flipLocked() (Type, bool) { return r.flipToLocked(r.effectiveLocked(r.now())) }

func (r *Resolver) flipToLocked(t Type) (Type, bool) {
	if r.lastType == "" {
		r.lastType = Free
	}
	if t != r.lastType {
		r.lastType = t
		return t, true
	}
	return t, false
}

// Requester is the NATS request/reply seam (per-instance identity, ACL:
// publish only SubjectGet). Subscribe is the event seam (subscribe only
// SubjectChangedPrefix+own instance_id). Adapters live in platform wiring;
// this shared file owns the contract and verification for all bots.
type Requester interface {
	Request(ctx context.Context, subject string, payload []byte) ([]byte, error)
}

type Subscriber interface {
	Subscribe(subject string, handler func(payload []byte)) error
}

// GetRequest is the signed query payload. The issuer resolves the instance
// from the registered per-instance public key verifying Signature, never
// from the payload alone: a foreign instance_id cannot be impersonated.
type GetRequest struct {
	InstanceID string `json:"instance_id"`
	IssuedAt   int64  `json:"issued_at"`
	Nonce      string `json:"nonce"`
	Signature  string `json:"signature,omitempty"`
}

type getRequest = GetRequest

func getCanonical(r GetRequest) []byte {
	parts := []string{"entitlement-get/v1", r.InstanceID, strconv.FormatInt(r.IssuedAt, 10), r.Nonce}
	var b strings.Builder
	for _, part := range parts {
		b.WriteString(strconv.Itoa(len(part)))
		b.WriteByte(':')
		b.WriteString(part)
		b.WriteByte('\n')
	}
	return []byte(b.String())
}

func SignGetRequest(key ed25519.PrivateKey, instanceID string, now time.Time) (GetRequest, error) {
	if len(key) != ed25519.PrivateKeySize || instanceID == "" {
		return GetRequest{}, errors.New("plantype: instance identity required to query entitlement")
	}
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return GetRequest{}, err
	}
	r := GetRequest{InstanceID: instanceID, IssuedAt: now.Unix(), Nonce: hex.EncodeToString(b)}
	r.Signature = base64.StdEncoding.EncodeToString(ed25519.Sign(key, getCanonical(r)))
	return r, nil
}

func VerifyGetRequest(pub ed25519.PublicKey, r GetRequest, now time.Time) error {
	if len(pub) != ed25519.PublicKeySize || r.InstanceID == "" || r.Nonce == "" || len(r.Nonce) > 64 || len(r.InstanceID) > 64 {
		return errors.New("plantype: unsigned entitlement query")
	}
	sig, err := base64.StdEncoding.DecodeString(r.Signature)
	if err != nil || !ed25519.Verify(pub, getCanonical(r), sig) {
		return errors.New("plantype: forged entitlement query")
	}
	age := now.Unix() - r.IssuedAt
	if age > 120 || age < -120 {
		return errors.New("plantype: stale entitlement query")
	}
	return nil
}

// Refresh queries the issuer once and applies the signed answer.
func (r *Resolver) Refresh(ctx context.Context, req Requester) error {
	if req == nil {
		return errors.New("plantype: no entitlement transport")
	}
	gr, err := SignGetRequest(r.InstanceKey, r.InstanceID, r.now())
	if err != nil {
		return err
	}
	payload, _ := json.Marshal(gr)
	reply, err := req.Request(ctx, SubjectGet, payload)
	if err != nil {
		return fmt.Errorf("plantype: entitlement query: %w", err)
	}
	var sc SignedClaim
	if err := json.Unmarshal(reply, &sc); err != nil {
		return fmt.Errorf("plantype: entitlement reply: %w", err)
	}
	return r.Apply(sc)
}

func (r *Resolver) refreshTimeout(ctx context.Context, req Requester) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	_ = r.Refresh(ctx, req)
}

// Watch subscribes to change events (immediate apply, no restart) and
// refreshes by query every ProofTTL/2 until ctx ends, so a missed event
// self-heals and paid proof stays fresh. Query failure leaves the last
// claim to expire by TTL/expires_at into free.
func (r *Resolver) Watch(ctx context.Context, req Requester, sub Subscriber) error {
	if sub != nil {
		err := sub.Subscribe(SubjectChangedPrefix+r.InstanceID, func(payload []byte) {
			var sc SignedClaim
			if json.Unmarshal(payload, &sc) == nil {
				_ = r.Apply(sc)
			}
		})
		if err != nil {
			return err
		}
	}
	r.refreshTimeout(ctx, req)
	tick := time.NewTicker(r.ttl() / 2)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-tick.C:
			r.refreshTimeout(ctx, req)
			_ = r.Plan() // surface expiry flip to OnChange promptly
		}
	}
}

// Bootstrap identity from env: instance_id and issuer public key only.
// There is deliberately no plan-type env: PRODUCT_PLAN_TYPE is dead.
func BootstrapFromEnv(getenv func(string) string) *Resolver {
	if getenv == nil {
		getenv = os.Getenv
	}
	r := &Resolver{InstanceID: strings.TrimSpace(getenv("PRODUCT_INSTANCE_ID"))}
	if seedHex := strings.TrimSpace(getenv("PRODUCT_INSTANCE_SEED")); seedHex != "" {
		if seed, err := hex.DecodeString(seedHex); err == nil && len(seed) == ed25519.SeedSize {
			r.InstanceKey = ed25519.NewKeyFromSeed(seed)
		}
	}
	if raw := strings.TrimSpace(getenv("ENTITLEMENT_ISSUER_PUBKEY")); raw != "" {
		if key, err := base64.StdEncoding.DecodeString(raw); err == nil && len(key) == ed25519.PublicKeySize {
			r.IssuerKey = ed25519.PublicKey(key)
		}
	}
	if r.InstanceID == "" || r.IssuerKey == nil {
		slog.Warn("plantype: entitlement bootstrap incomplete, plan fails closed to free", "instance_set", r.InstanceID != "", "issuer_key_set", r.IssuerKey != nil)
	}
	return r
}

var (
	sharedOnce sync.Once
	sharedMu   sync.RWMutex
	shared     *Resolver
)

// SetShared installs the runtime-built resolver as the process-wide one.
func SetShared(r *Resolver) {
	sharedOnce.Do(func() {})
	sharedMu.Lock()
	shared = r
	sharedMu.Unlock()
}

// ExpiresAt returns the current claim expiry (zero when free/unproven).
func (r *Resolver) ExpiresAt() time.Time {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.claim == nil || r.effectiveLocked(r.now()) != Paid {
		return time.Time{}
	}
	return r.claim.ExpiresAt
}

// Shared is the one process-wide resolver every bot wires as PlanProvider:
// PlanProvider: plantype.Shared().Plan. Platform wiring starts Watch with
// the instance's NATS identity; until then Plan() fails closed to free.
func Shared() *Resolver {
	sharedOnce.Do(func() {
		sharedMu.Lock()
		if shared == nil {
			shared = BootstrapFromEnv(os.Getenv)
		}
		sharedMu.Unlock()
	})
	sharedMu.RLock()
	defer sharedMu.RUnlock()
	return shared
}

// Issuer is the Creator-side contract: every query reply and every change
// event mints a fresh version and nonce with issued_at=now, so proof TTL
// refresh works and old claims die by the freshness bound. Version is
// monotonic per instance and persisted by the issuer store.
type Issuer struct {
	Key     ed25519.PrivateKey
	Now     func() time.Time
	Version func(instanceID string) (uint64, error) // next monotonic version
	Nonce   func() string                           // unique per mint
}

func (i *Issuer) Mint(instanceID, plan string, expiresAt time.Time) (SignedClaim, error) {
	now := time.Now()
	if i.Now != nil {
		now = i.Now()
	}
	version, err := i.Version(instanceID)
	if err != nil {
		return SignedClaim{}, err
	}
	return Sign(i.Key, Claim{InstanceID: instanceID, PlanType: plan, IssuedAt: now,
		ExpiresAt: expiresAt, Version: version, Nonce: i.Nonce()})
}

// HandleGet answers one SubjectGet query payload with a freshly minted
// signed claim for the instance the issuer resolved from the requester's
// per-instance credential (never trusting a foreign instance_id in payload).
func (i *Issuer) HandleGet(credentialInstanceID, plan string, expiresAt time.Time) ([]byte, error) {
	sc, err := i.Mint(credentialInstanceID, plan, expiresAt)
	if err != nil {
		return nil, err
	}
	return json.Marshal(sc)
}
