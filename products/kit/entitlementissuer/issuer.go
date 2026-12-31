// Package entitlementissuer is the Creator-side dynamic entitlement
// service (owner 2026-12-31, LAW-BOTADMIN-01): it owns the plan truth,
// mints Ed25519-signed claims, answers svc.v1.creator.entitlement.get and
// publishes evt.v1.creator.entitlement.changed.<instance_id> on purchase,
// renewal and expiry. Plan type is never static Docker env; env carries
// only bootstrap identity. The owner set real prices on 2026-12-31
// (LAW-CATALOG-01), so production wiring sets Service.PriceSet =
// OwnerPriceSet; purchase then still requires a verified payment
// reference. PriceSet=false and no fake mode means purchase is refused.
package entitlementissuer

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nkeys"

	"github.com/mrjvadi/products/kit/plantype"
)

// Record is one instance entitlement truth.
type Record struct {
	InstanceID string    `json:"instance_id"`
	PublicKey  string    `json:"public_key"` // base64 Ed25519 instance identity
	PlanType   string    `json:"plan_type"`  // free | paid
	ExpiresAt  time.Time `json:"expires_at,omitempty"`
	Version    uint64    `json:"version"` // monotonic, persisted, bumped per mint
	UpdatedAt  time.Time `json:"updated_at"`
	// ProcessedKeys: instance-scoped purchase idempotency, persisted.
	ProcessedKeys []string `json:"processed_keys,omitempty"`
	PendingEvent  bool     `json:"pending_event,omitempty"`
}

// Store persists records and the monotonic version. Implementations must
// make NextVersion atomic with the record update.
type Store interface {
	Get(instanceID string) (Record, bool, error)
	Put(Record) error
	NextVersion(instanceID string) (uint64, error)
	List() ([]Record, error)
	SeenNonce(instanceID, nonce string) (bool, error) // marks and reports replay
}

// MemoryStore is the local/test store.
type MemoryStore struct {
	mu      sync.Mutex
	records map[string]Record
	nonces  map[string]map[string]bool
	nonceQ  map[string][]string
}

func NewMemoryStore() *MemoryStore {
	return &MemoryStore{records: map[string]Record{}, nonces: map[string]map[string]bool{}, nonceQ: map[string][]string{}}
}

func (s *MemoryStore) Get(id string) (Record, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.records[id]
	return r, ok, nil
}

func (s *MemoryStore) Put(r Record) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if old, ok := s.records[r.InstanceID]; ok && r.Version < old.Version {
		r.Version = old.Version
	}
	s.records[r.InstanceID] = r
	return nil
}

func (s *MemoryStore) NextVersion(id string) (uint64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.records[id]
	if !ok {
		return 0, errors.New("entitlementissuer: unknown instance")
	}
	r.Version++
	s.records[id] = r
	return r.Version, nil
}

func (s *MemoryStore) List() ([]Record, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Record, 0, len(s.records))
	for _, r := range s.records {
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].InstanceID < out[j].InstanceID })
	return out, nil
}

func (s *MemoryStore) SeenNonce(id, nonce string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	m := s.nonces[id]
	if m == nil {
		m = map[string]bool{}
		s.nonces[id] = m
	}
	if m[nonce] {
		return true, nil
	}
	m[nonce] = true
	s.nonceQ[id] = append(s.nonceQ[id], nonce)
	for len(s.nonceQ[id]) > 4096 { // FIFO evict oldest only, never wipe
		delete(m, s.nonceQ[id][0])
		s.nonceQ[id] = s.nonceQ[id][1:]
	}
	return false, nil
}

// FileStore persists MemoryStore state as JSON with atomic replace, so
// version monotonicity survives issuer restart (local provisioning).
type FileStore struct {
	*MemoryStore
	path string
	mu   sync.Mutex
}

func OpenFileStore(path string) (*FileStore, error) {
	fs := &FileStore{MemoryStore: NewMemoryStore(), path: path}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return fs, nil
	}
	if err != nil {
		return nil, err
	}
	var recs []Record
	if err := json.Unmarshal(b, &recs); err != nil {
		return nil, fmt.Errorf("entitlementissuer: store corrupt: %w", err)
	}
	for _, r := range recs {
		fs.records[r.InstanceID] = r
	}
	return fs, nil
}

func (s *FileStore) flush() error {
	recs, err := s.MemoryStore.List()
	if err != nil {
		return err
	}
	b, err := json.MarshalIndent(recs, "", " ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(b); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp, s.path); err != nil {
		return err
	}
	d, err := os.Open(filepath.Dir(s.path))
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}

func (s *FileStore) Put(r Record) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.MemoryStore.Put(r); err != nil {
		return err
	}
	return s.flush()
}

func (s *FileStore) NextVersion(id string) (uint64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, err := s.MemoryStore.NextVersion(id)
	if err != nil {
		return 0, err
	}
	return v, s.flush()
}

// Publisher is the change-event seam; *nats.Conn via NATSPublisher.
type Publisher interface {
	Publish(subject string, payload []byte) error
}

type NATSPublisher struct{ Conn *nats.Conn }

func (p NATSPublisher) Publish(subject string, payload []byte) error {
	if p.Conn == nil {
		return errors.New("entitlementissuer: no NATS connection")
	}
	if err := p.Conn.Publish(subject, payload); err != nil {
		return err
	}
	return p.Conn.Flush()
}

// OwnerPriceSet is the catalog truth the issuer wiring reads: true since
// the owner set real prices on 2026-12-31 (LAW-CATALOG-01, catalog
// version owner-2026-12-31). It is not Sellable: a verified payment
// reference is still required for every real purchase.
const OwnerPriceSet = true

// Service is the issuer. PriceSet=false refuses purchase/renewal unless
// FakeMode is explicitly on (local fake data only, never production).
type Service struct {
	Key       ed25519.PrivateKey
	Store     Store
	Publisher Publisher // nil: events skipped, query+expiry still correct
	Now       func() time.Time
	PriceSet  bool
	FakeMode  bool
	NATSURL   string // returned in provisioning bootstrap env

	mu sync.Mutex // serializes state snapshot + version + publish
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Service) PublicKeyB64() string {
	if len(s.Key) != ed25519.PrivateKeySize {
		return ""
	}
	return base64.StdEncoding.EncodeToString(s.Key.Public().(ed25519.PublicKey))
}

// Bootstrap is what provisioning puts in the container env: identity only,
// never plan type.
type Bootstrap struct {
	Env        map[string]string `json:"env"`
	ACL        ACL               `json:"acl"`
	NKeyPublic string            `json:"nkey_public,omitempty"` // bind ACL user to this NKey
}

// Provision registers an instance identity (free by default) and returns
// bootstrap env + exact ACL. Re-provisioning the same key is idempotent;
// a different key for the same instance is refused.
var instanceIDRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)

func (s *Service) Provision(instanceID string, pub ed25519.PublicKey) (Bootstrap, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.provisionLocked(instanceID, pub)
}

func (s *Service) provisionLocked(instanceID string, pub ed25519.PublicKey) (Bootstrap, error) {
	if !instanceIDRe.MatchString(instanceID) {
		return Bootstrap{}, errors.New("entitlementissuer: bad instance_id")
	}
	if len(pub) != ed25519.PublicKeySize {
		return Bootstrap{}, errors.New("entitlementissuer: bad instance public key")
	}
	if len(s.Key) != ed25519.PrivateKeySize {
		return Bootstrap{}, errors.New("entitlementissuer: issuer key not configured")
	}
	pubB64 := base64.StdEncoding.EncodeToString(pub)
	recs, err := s.Store.List()
	if err != nil {
		return Bootstrap{}, err
	}
	for _, r := range recs {
		if r.PublicKey == pubB64 && r.InstanceID != instanceID {
			return Bootstrap{}, errors.New("entitlementissuer: instance key already registered to another instance")
		}
	}
	if old, ok, err := s.Store.Get(instanceID); err != nil {
		return Bootstrap{}, err
	} else if ok {
		if old.PublicKey != pubB64 {
			return Bootstrap{}, errors.New("entitlementissuer: instance already provisioned with another key")
		}
	} else if err := s.Store.Put(Record{InstanceID: instanceID, PublicKey: pubB64,
		PlanType: "free", UpdatedAt: s.now()}); err != nil {
		return Bootstrap{}, err
	}
	env := map[string]string{
		"PRODUCT_INSTANCE_ID":       instanceID,
		"ENTITLEMENT_ISSUER_PUBKEY": s.PublicKeyB64(),
	}
	if s.NATSURL != "" {
		env["NATS_URL"] = s.NATSURL
	}
	return Bootstrap{Env: env, ACL: ACLForInstance(instanceID)}, nil
}

// ProvisionNew generates the instance identity (Ed25519 seed + NKey seed),
// registers it and returns the one-time bootstrap env a container needs:
// identity only, never plan type. Secrets are returned once to
// provisioning and never stored by the issuer.
func (s *Service) ProvisionNew(instanceID string) (Bootstrap, error) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return Bootstrap{}, err
	}
	kp, err := nkeys.CreateUser()
	if err != nil {
		return Bootstrap{}, err
	}
	nkeySeed, err := kp.Seed()
	if err != nil {
		return Bootstrap{}, err
	}
	nkeyPub, err := kp.PublicKey()
	if err != nil {
		return Bootstrap{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	boot, err := s.provisionLocked(instanceID, pub)
	if err != nil {
		return Bootstrap{}, err
	}
	boot.Env["PRODUCT_INSTANCE_SEED"] = hex.EncodeToString(priv.Seed())
	boot.Env["PRODUCT_NATS_NKEY_SEED"] = string(nkeySeed)
	boot.NKeyPublic = nkeyPub
	return boot, nil
}

func (s *Service) mint(rec Record) (plantype.SignedClaim, error) {
	version, err := s.Store.NextVersion(rec.InstanceID)
	if err != nil {
		return plantype.SignedClaim{}, err
	}
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return plantype.SignedClaim{}, err
	}
	plan := string(plantype.Parse(rec.PlanType))
	exp := rec.ExpiresAt
	if plan != "paid" {
		exp = time.Time{}
	}
	return plantype.Sign(s.Key, plantype.Claim{
		InstanceID: rec.InstanceID, PlanType: plan, IssuedAt: s.now(),
		ExpiresAt: exp, Version: version, Nonce: hex.EncodeToString(b),
	})
}

func (s *Service) publishChanged(rec Record) error {
	if s.Publisher == nil {
		return nil
	}
	sc, err := s.mint(rec)
	if err != nil {
		return err
	}
	payload, err := json.Marshal(sc)
	if err != nil {
		return err
	}
	return s.Publisher.Publish(plantype.SubjectChangedPrefix+rec.InstanceID, payload)
}

// effective downgrades an expired paid record in the answer itself, so a
// missed expiry event can never keep paid alive.
func (s *Service) effective(rec Record) Record {
	if plantype.Parse(rec.PlanType) == plantype.Paid && !rec.ExpiresAt.IsZero() && !s.now().Before(rec.ExpiresAt) {
		rec.PlanType = "free"
		rec.ExpiresAt = time.Time{}
	}
	return rec
}

// HandleGet answers one signed query. Identity comes from the registered
// key verifying the signature; forged/stale/replayed/cross-instance
// queries get an error and no claim (bot stays fail-closed free).
func (s *Service) HandleGet(payload []byte) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var req plantype.GetRequest
	if err := json.Unmarshal(payload, &req); err != nil {
		return nil, errors.New("entitlementissuer: bad query")
	}
	rec, ok, err := s.Store.Get(req.InstanceID)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, errors.New("entitlementissuer: unknown instance")
	}
	pub, err := base64.StdEncoding.DecodeString(rec.PublicKey)
	if err != nil {
		return nil, errors.New("entitlementissuer: bad registered key")
	}
	if err := plantype.VerifyGetRequest(ed25519.PublicKey(pub), req, s.now()); err != nil {
		return nil, err
	}
	replay, err := s.Store.SeenNonce(req.InstanceID, req.Nonce)
	if err != nil {
		return nil, err
	}
	if replay {
		return nil, errors.New("entitlementissuer: replayed query")
	}
	sc, err := s.mint(s.effective(rec))
	if err != nil {
		return nil, err
	}
	return json.Marshal(sc)
}

// PurchaseOrRenew extends paid from max(now, current expiry). Idempotent
// per key. Refused while PriceSet=false outside explicit fake mode.
func (s *Service) PurchaseOrRenew(instanceID string, dur time.Duration, idempotencyKey string) (Record, error) {
	return s.purchase(instanceID, dur, idempotencyKey, "")
}

// PurchaseOrRenewRef is the real-money path: PriceSet and a verified
// payment reference (kit/payments + botpay) are required.
func (s *Service) PurchaseOrRenewRef(instanceID string, dur time.Duration, idempotencyKey, paymentRef string) (Record, error) {
	if paymentRef == "" {
		return Record{}, errors.New("entitlementissuer: payment reference required")
	}
	return s.purchase(instanceID, dur, idempotencyKey, paymentRef)
}

func (s *Service) purchase(instanceID string, dur time.Duration, idempotencyKey, paymentRef string) (Record, error) {
	fake := s.FakeMode && os.Getenv("ENTITLEMENT_FAKE_MODE") == "1"
	if !s.PriceSet && !fake {
		return Record{}, errors.New("entitlementissuer: PriceSet=false, purchase refused")
	}
	if s.PriceSet && paymentRef == "" && !fake {
		return Record{}, errors.New("entitlementissuer: payment reference required")
	}
	if dur <= 0 || dur > 366*24*time.Hour || idempotencyKey == "" {
		return Record{}, errors.New("entitlementissuer: duration (max 366d) and idempotency key required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, ok, err := s.Store.Get(instanceID)
	if err != nil {
		return Record{}, err
	}
	if !ok {
		return Record{}, errors.New("entitlementissuer: unknown instance")
	}
	for _, k := range rec.ProcessedKeys {
		if k == idempotencyKey {
			if rec.PendingEvent { // retry only re-emits the event
				if err := s.publishChanged(rec); err != nil {
					return rec, err
				}
				rec.PendingEvent = false
				_ = s.Store.Put(rec)
			}
			return s.effective(rec), nil
		}
	}
	base := s.now()
	if plantype.Parse(rec.PlanType) == plantype.Paid && rec.ExpiresAt.After(base) {
		base = rec.ExpiresAt
	}
	rec.PlanType = "paid"
	rec.ExpiresAt = base.Add(dur)
	rec.UpdatedAt = s.now()
	rec.ProcessedKeys = append(rec.ProcessedKeys, idempotencyKey)
	rec.PendingEvent = true
	if err := s.Store.Put(rec); err != nil {
		return Record{}, err
	}
	if err := s.publishChanged(rec); err != nil {
		return rec, fmt.Errorf("entitlementissuer: stored but event publish failed: %w", err)
	}
	rec.PendingEvent = false
	_ = s.Store.Put(rec)
	return rec, nil
}

// SetFree downgrades immediately and publishes the change event.
func (s *Service) SetFree(instanceID string) (Record, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.setFreeLocked(instanceID)
}

func (s *Service) setFreeLocked(instanceID string) (Record, error) {
	rec, ok, err := s.Store.Get(instanceID)
	if err != nil || !ok {
		return Record{}, errors.New("entitlementissuer: unknown instance")
	}
	rec.PlanType = "free"
	rec.ExpiresAt = time.Time{}
	rec.UpdatedAt = s.now()
	if err := s.Store.Put(rec); err != nil {
		return Record{}, err
	}
	return rec, s.publishChanged(rec)
}

// ExpireSweep flips every expired paid record to free and publishes each
// change. Bots also self-flip by expires_at if an event is missed.
func (s *Service) ExpireSweep() (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	recs, err := s.Store.List()
	if err != nil {
		return 0, err
	}
	n := 0
	for _, rec := range recs {
		if plantype.Parse(rec.PlanType) == plantype.Paid && !rec.ExpiresAt.IsZero() && !s.now().Before(rec.ExpiresAt) {
			if _, err := s.setFreeLocked(rec.InstanceID); err != nil {
				return n, err
			}
			n++
		}
	}
	return n, nil
}

// ServeNATS subscribes the get subject (queue group, one issuer answers)
// and replies with the signed claim; bad queries get a machine error code,
// never a claim.
func (s *Service) ServeNATS(conn *nats.Conn) (*nats.Subscription, error) {
	if conn == nil {
		return nil, errors.New("entitlementissuer: no NATS connection")
	}
	if s.Publisher == nil {
		s.Publisher = NATSPublisher{Conn: conn}
	}
	return conn.QueueSubscribe(plantype.SubjectGet, "entitlement-issuer", func(m *nats.Msg) {
		reply, err := s.HandleGet(m.Data)
		if err != nil {
			_ = m.Respond([]byte(`{"error":"entitlement_refused"}`))
			return
		}
		_ = m.Respond(reply)
	})
}

// RunExpirySweep sweeps on an interval until ctx ends.
func (s *Service) RunExpirySweep(ctx context.Context, every time.Duration) {
	if every <= 0 {
		every = time.Minute
	}
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			_, _ = s.ExpireSweep()
		}
	}
}

// ACL is the exact per-instance NATS permission set: publish only the get
// subject, subscribe only own changed event; inbox is NATS-internal reply
// plumbing scoped by the server to this connection.
type ACL struct {
	PublishAllow   []string `json:"publish_allow"`
	SubscribeAllow []string `json:"subscribe_allow"`
}

func ACLForInstance(instanceID string) ACL {
	return ACL{
		// Replies arrive on the instance-scoped inbox prefix only;
		// publish to any inbox is denied (allow_responses covers issuer).
		PublishAllow:   []string{plantype.SubjectGet},
		SubscribeAllow: []string{plantype.SubjectChangedPrefix + instanceID, "_INBOX." + instanceID + ".>"},
	}
}

// ACLForIssuer: subscribe get, publish changed events and replies.
func ACLForIssuer() ACL {
	return ACL{
		PublishAllow:   []string{plantype.SubjectChangedPrefix + "*"},
		SubscribeAllow: []string{plantype.SubjectGet},
	}
}

// Allows checks one subject against an ACL (exact or single-token * or
// trailing >), for provisioning tests and server config generation.
func (a ACL) Allows(publish bool, subject string) bool {
	allow := a.SubscribeAllow
	if publish {
		allow = a.PublishAllow
	}
	for _, pat := range allow {
		if subjectMatch(pat, subject) {
			return true
		}
	}
	return false
}

func subjectMatch(pattern, subject string) bool {
	pp, sp := strings.Split(pattern, "."), strings.Split(subject, ".")
	for i, tok := range pp {
		if tok == ">" {
			return i == len(pp)-1 && len(sp) > i
		}
		if i >= len(sp) || (tok != "*" && tok != sp[i]) {
			return false
		}
	}
	return len(pp) == len(sp)
}

// NATSConfig renders the exact permissions block for one instance user.
func (a ACL) NATSConfig(user string) string {
	q := func(list []string) string {
		parts := make([]string, len(list))
		for i, s := range list {
			parts[i] = fmt.Sprintf("%q", s)
		}
		return "[" + strings.Join(parts, ", ") + "]"
	}
	return fmt.Sprintf("user: %q\npermissions: {\n  publish: { allow: %s }\n  subscribe: { allow: %s }\n  allow_responses: true\n}\n",
		user, q(a.PublishAllow), q(a.SubscribeAllow))
}
