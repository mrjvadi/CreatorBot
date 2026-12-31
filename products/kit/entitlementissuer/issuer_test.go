package entitlementissuer

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/mrjvadi/products/kit/plantype"
)

// fakeBus routes request/reply and publish/subscribe in memory, enforcing
// the exact per-instance ACL like a configured NATS server would.
type fakeBus struct {
	mu      sync.Mutex
	issuer  *Service
	subs    map[string][]func([]byte)
	acl     map[string]ACL // client name -> acl
	current string
}

func newFakeBus(iss *Service) *fakeBus {
	return &fakeBus{issuer: iss, subs: map[string][]func([]byte){}, acl: map[string]ACL{}}
}

type busClient struct {
	bus  *fakeBus
	name string
}

func (c busClient) Request(ctx context.Context, subject string, payload []byte) ([]byte, error) {
	if acl, ok := c.bus.acl[c.name]; ok && !acl.Allows(true, subject) {
		return nil, errACL
	}
	if subject != plantype.SubjectGet {
		return nil, errACL
	}
	return c.bus.issuer.HandleGet(payload)
}

func (c busClient) Subscribe(subject string, handler func([]byte)) error {
	if acl, ok := c.bus.acl[c.name]; ok && !acl.Allows(false, subject) {
		return errACL
	}
	c.bus.mu.Lock()
	defer c.bus.mu.Unlock()
	c.bus.subs[subject] = append(c.bus.subs[subject], handler)
	return nil
}

var errACL = &aclError{}

type aclError struct{}

func (*aclError) Error() string { return "acl denied" }

func (b *fakeBus) Publish(subject string, payload []byte) error {
	b.mu.Lock()
	handlers := append([]func([]byte){}, b.subs[subject]...)
	b.mu.Unlock()
	for _, h := range handlers {
		h(payload)
	}
	return nil
}

type rig struct {
	svc    *Service
	bus    *fakeBus
	clk    *time.Time
	bots   map[string]*plantype.Resolver
	keys   map[string]ed25519.PrivateKey
	issPub ed25519.PublicKey
}

func setup(t *testing.T) *rig {
	t.Helper()
	t.Setenv("ENTITLEMENT_FAKE_MODE", "1")
	issPub, issPriv, _ := ed25519.GenerateKey(nil)
	now := time.Unix(1_800_000_000, 0)
	r := &rig{clk: &now, bots: map[string]*plantype.Resolver{}, keys: map[string]ed25519.PrivateKey{}, issPub: issPub}
	r.svc = &Service{Key: issPriv, Store: NewMemoryStore(), Now: func() time.Time { return *r.clk }, FakeMode: true}
	r.bus = newFakeBus(r.svc)
	r.svc.Publisher = r.bus
	for _, bot := range []string{"guardian", "vpn", "uploader"} {
		inst := bot + "-inst-1"
		pub, priv, _ := ed25519.GenerateKey(nil)
		boot, err := r.svc.Provision(inst, pub)
		if err != nil {
			t.Fatal(err)
		}
		if boot.Env["PRODUCT_PLAN_TYPE"] != "" {
			t.Fatal("bootstrap env must never carry plan type")
		}
		r.bus.acl[bot] = boot.ACL
		res := &plantype.Resolver{InstanceID: inst, IssuerKey: issPub, InstanceKey: priv,
			ProofTTL: 5 * time.Minute, Now: func() time.Time { return *r.clk }}
		client := busClient{bus: r.bus, name: bot}
		// Subscribe only (Watch loop would tick); refresh manually.
		if err := client.Subscribe(plantype.SubjectChangedPrefix+inst, func(payload []byte) {
			var sc plantype.SignedClaim
			if json.Unmarshal(payload, &sc) == nil {
				_ = res.Apply(sc)
			}
		}); err != nil {
			t.Fatal(err)
		}
		r.bots[bot] = res
		r.keys[bot] = priv
	}
	return r
}

func (r *rig) refresh(t *testing.T, bot string) {
	t.Helper()
	client := busClient{bus: r.bus, name: bot}
	if err := r.bots[bot].Refresh(context.Background(), client); err != nil {
		t.Fatalf("%s refresh: %v", bot, err)
	}
}

// Purchase activates paid live in guardian/vpn/uploader via change event,
// renewal extends, expiry flips free even with missed event.
func TestPurchaseRenewExpiryLive(t *testing.T) {
	r := setup(t)
	for bot, res := range r.bots {
		r.refresh(t, bot)
		if res.Plan() != "free" || !plantype.Gate(res.Plan()) {
			t.Fatalf("%s must start free with lock used", bot)
		}
	}
	for bot := range r.bots {
		if _, err := r.svc.PurchaseOrRenew(bot+"-inst-1", 30*24*time.Hour, "buy-"+bot); err != nil {
			t.Fatal(err)
		}
		// Idempotent replay of same purchase must not double-extend.
		rec, err := r.svc.PurchaseOrRenew(bot+"-inst-1", 30*24*time.Hour, "buy-"+bot)
		if err != nil {
			t.Fatal(err)
		}
		if want := r.clk.Add(30 * 24 * time.Hour); !rec.ExpiresAt.Equal(want) {
			t.Fatalf("%s double extended: %v want %v", bot, rec.ExpiresAt, want)
		}
		if r.bots[bot].Plan() != "paid" || plantype.Gate(r.bots[bot].Plan()) {
			t.Fatalf("%s paid must activate live, lock not used", bot)
		}
	}
	// Renewal extends from current expiry.
	*r.clk = r.clk.Add(10 * 24 * time.Hour)
	if _, err := r.svc.PurchaseOrRenew("guardian-inst-1", 30*24*time.Hour, "renew-1"); err != nil {
		t.Fatal(err)
	}
	r.refresh(t, "guardian")
	*r.clk = r.clk.Add(25 * 24 * time.Hour) // past first expiry, inside renewal
	r.refresh(t, "guardian")
	if r.bots["guardian"].Plan() != "paid" {
		t.Fatal("renewal must keep guardian paid")
	}
	// vpn/uploader expired; sweep flips issuer, bots self-flip by expires_at.
	if n, err := r.svc.ExpireSweep(); err != nil || n != 2 {
		t.Fatalf("sweep n=%d err=%v", n, err)
	}
	for _, bot := range []string{"vpn", "uploader"} {
		if r.bots[bot].Plan() != "free" {
			t.Fatalf("%s expired must be free", bot)
		}
	}
}

func TestForgedStaleReplayCrossInstance(t *testing.T) {
	r := setup(t)
	// Cross-instance: guardian key signing for vpn instance.
	req, _ := plantype.SignGetRequest(r.keys["guardian"], "vpn-inst-1", *r.clk)
	payload, _ := json.Marshal(req)
	if _, err := r.svc.HandleGet(payload); err == nil {
		t.Fatal("cross-instance query accepted")
	}
	// Forged: unknown key for own instance.
	_, evil, _ := ed25519.GenerateKey(nil)
	req, _ = plantype.SignGetRequest(evil, "guardian-inst-1", *r.clk)
	payload, _ = json.Marshal(req)
	if _, err := r.svc.HandleGet(payload); err == nil {
		t.Fatal("forged query accepted")
	}
	// Replay: same signed query twice.
	req, _ = plantype.SignGetRequest(r.keys["guardian"], "guardian-inst-1", *r.clk)
	payload, _ = json.Marshal(req)
	if _, err := r.svc.HandleGet(payload); err != nil {
		t.Fatal(err)
	}
	if _, err := r.svc.HandleGet(payload); err == nil {
		t.Fatal("replayed query accepted")
	}
	// Stale query.
	req, _ = plantype.SignGetRequest(r.keys["guardian"], "guardian-inst-1", r.clk.Add(-time.Hour))
	payload, _ = json.Marshal(req)
	if _, err := r.svc.HandleGet(payload); err == nil {
		t.Fatal("stale query accepted")
	}
	// ACL: guardian cannot subscribe to vpn events nor publish elsewhere.
	acl := ACLForInstance("guardian-inst-1")
	if acl.Allows(false, plantype.SubjectChangedPrefix+"vpn-inst-1") {
		t.Fatal("acl allows cross-instance subscribe")
	}
	if !acl.Allows(false, plantype.SubjectChangedPrefix+"guardian-inst-1") || !acl.Allows(true, plantype.SubjectGet) {
		t.Fatal("acl must allow own subjects")
	}
	if acl.Allows(true, "_INBOX.vpn-inst-1.x") || acl.Allows(false, "_INBOX.vpn-inst-1.x") || !acl.Allows(false, "_INBOX.guardian-inst-1.x") {
		t.Fatal("acl inbox must be instance-scoped")
	}
	if acl.Allows(true, "svc.v1.creator.purchase") || acl.Allows(true, plantype.SubjectChangedPrefix+"guardian-inst-1") {
		t.Fatal("acl allows foreign publish")
	}
	client := busClient{bus: r.bus, name: "guardian"}
	if err := client.Subscribe(plantype.SubjectChangedPrefix+"vpn-inst-1", func([]byte) {}); err == nil {
		t.Fatal("bus allowed cross-instance subscribe")
	}
}

func TestPriceSetGateAndProvisioning(t *testing.T) {
	_, issPriv, _ := ed25519.GenerateKey(nil)
	svc := &Service{Key: issPriv, Store: NewMemoryStore()} // PriceSet=false, no fake
	pub, _, _ := ed25519.GenerateKey(nil)
	boot, err := svc.Provision("inst-9", pub)
	if err != nil {
		t.Fatal(err)
	}
	if boot.Env["PRODUCT_INSTANCE_ID"] != "inst-9" || boot.Env["ENTITLEMENT_ISSUER_PUBKEY"] == "" {
		t.Fatalf("bootstrap env wrong: %v", boot.Env)
	}
	if _, err := svc.PurchaseOrRenew("inst-9", time.Hour, "k1"); err == nil {
		t.Fatal("purchase must be refused while PriceSet=false")
	}
	// Owner prices set 2026-12-31 (LAW-CATALOG-01): PriceSet alone still
	// does not sell — a verified payment reference is required.
	svc.PriceSet = OwnerPriceSet
	if _, err := svc.PurchaseOrRenew("inst-9", time.Hour, "k2"); err == nil {
		t.Fatal("PriceSet=true without payment reference must be refused")
	}
	if _, err := svc.PurchaseOrRenewRef("inst-9", time.Hour, "k3", "pay-test-ref"); err != nil {
		t.Fatalf("PriceSet=true with payment reference: %v", err)
	}
	// Re-provision same key ok, different key refused.
	if _, err := svc.Provision("inst-9", pub); err != nil {
		t.Fatal(err)
	}
	other, _, _ := ed25519.GenerateKey(nil)
	if _, err := svc.Provision("inst-9", other); err == nil {
		t.Fatal("key swap must be refused")
	}
	if _, err := svc.Provision("bad.*.id", pub); err == nil {
		t.Fatal("wildcard instance id must be refused")
	}
}

func TestFileStoreVersionSurvivesRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "entitlement.json")
	fs, err := OpenFileStore(path)
	if err != nil {
		t.Fatal(err)
	}
	_, issPriv, _ := ed25519.GenerateKey(nil)
	svc := &Service{Key: issPriv, Store: fs, FakeMode: true}
	pub, priv, _ := ed25519.GenerateKey(nil)
	if _, err := svc.Provision("inst-1", pub); err != nil {
		t.Fatal(err)
	}
	req, _ := plantype.SignGetRequest(priv, "inst-1", time.Now())
	payload, _ := json.Marshal(req)
	reply, err := svc.HandleGet(payload)
	if err != nil {
		t.Fatal(err)
	}
	var sc plantype.SignedClaim
	_ = json.Unmarshal(reply, &sc)
	fs2, err := OpenFileStore(path)
	if err != nil {
		t.Fatal(err)
	}
	v, err := fs2.NextVersion("inst-1")
	if err != nil || v <= sc.Claim.Version {
		t.Fatalf("version must stay monotonic after restart: %d <= %d err=%v", v, sc.Claim.Version, err)
	}
}

func TestProvisionNewBootstrap(t *testing.T) {
	_, issPriv, _ := ed25519.GenerateKey(nil)
	svc := &Service{Key: issPriv, Store: NewMemoryStore(), NATSURL: "tls://nats:4222"}
	boot, err := svc.ProvisionNew("inst-42")
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"PRODUCT_INSTANCE_ID", "ENTITLEMENT_ISSUER_PUBKEY", "PRODUCT_INSTANCE_SEED", "PRODUCT_NATS_NKEY_SEED", "NATS_URL"} {
		if boot.Env[k] == "" {
			t.Fatalf("bootstrap env missing %s", k)
		}
	}
	if boot.Env["PRODUCT_PLAN_TYPE"] != "" || boot.NKeyPublic == "" {
		t.Fatal("bootstrap must carry identity only, with NKey binding")
	}
	if _, err := svc.ProvisionNew("inst-42"); err == nil {
		t.Fatal("re-provision with fresh key must be refused")
	}
	if _, err := svc.ProvisionNew("bad\nid"); err == nil {
		t.Fatal("control-char instance id must be refused")
	}
}
