package natsroles_test

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"

	natsroles "github.com/mrjvadi/platform-nats"
)

// The ids creator issues carry a colon ("inst:pur_..."). The role, its
// files and its inbox are named by the hash token; the identity and the
// entitlement subject keep the full id.
func TestProductRoleForAColonInstanceID(t *testing.T) {
	const inst = "inst:pur_0123456789abcdef"
	r, err := natsroles.Product(inst)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(inst))
	token := "inst-" + hex.EncodeToString(sum[:])[:24]
	if natsroles.InstanceToken(inst) != token {
		t.Errorf("InstanceToken = %q, want %q", natsroles.InstanceToken(inst), token)
	}
	if r.Name != "product-"+token || natsroles.ProductRoleName(inst) != r.Name {
		t.Errorf("role name = %q, want product-%s", r.Name, token)
	}
	if strings.ContainsAny(r.Name, ":.") {
		t.Errorf("role name %q cannot name a file", r.Name)
	}
	if r.IdentityID != inst || !r.Product {
		t.Errorf("IdentityID = %q, Product = %v", r.IdentityID, r.Product)
	}
	if r.InboxPrefix != "_INBOX."+token {
		t.Errorf("inbox = %q, want _INBOX.%s", r.InboxPrefix, token)
	}
	var inbox, entitlement bool
	for _, s := range r.Subscribe {
		inbox = inbox || s == "_INBOX."+token+".>"
		entitlement = entitlement || s == "evt.v1.creator.entitlement.changed."+inst
	}
	if !inbox || !entitlement {
		t.Errorf("subscribe = %v; want own inbox and raw-id entitlement", r.Subscribe)
	}
}

// "inst:a" and "inst-a" are different instances and must not collide in
// role, inbox or entitlement.
func TestColonAndDashInstanceIDsDoNotCollide(t *testing.T) {
	a, err := natsroles.Product("inst:a")
	if err != nil {
		t.Fatal(err)
	}
	b, err := natsroles.Product("inst-a")
	if err != nil {
		t.Fatal(err)
	}
	if a.Name == b.Name || a.InboxPrefix == b.InboxPrefix || a.IdentityID == b.IdentityID {
		t.Fatalf("inst:a and inst-a collide: %q/%q %q/%q", a.Name, b.Name, a.InboxPrefix, b.InboxPrefix)
	}
}

func TestValidInstanceIDAcceptsColonRejectsWidening(t *testing.T) {
	for _, id := range []string{"inst:pur_abc123", "inst_1", "a-b", "A9:_-x"} {
		if err := natsroles.ValidInstanceID(id); err != nil {
			t.Errorf("ValidInstanceID(%q) = %v", id, err)
		}
	}
	for _, id := range []string{"", "inst.1", "inst.*", "inst.>", "inst*", "inst>", "inst 1", "inst/1", `inst\1`, "inst\t1", "inst\n1", "../inst", strings.Repeat("a", 97)} {
		if err := natsroles.ValidInstanceID(id); err == nil {
			t.Errorf("ValidInstanceID(%q) accepted", id)
		}
		if _, err := natsroles.Product(id); err == nil {
			t.Errorf("Product(%q) accepted", id)
		}
	}
}

func envValue(t *testing.T, body, key string) string {
	t.Helper()
	for _, line := range strings.Split(body, "\n") {
		if v, ok := strings.CutPrefix(line, key+"="); ok {
			return v
		}
	}
	return ""
}

// GenerateInstances writes each instance's identity under env/instances/
// (and env/), keyed in the registry by the full id, and a re-run rotates
// nothing.
func TestGenerateInstancesWritesPerInstanceIdentity(t *testing.T) {
	dir := t.TempDir()
	instances := []string{"inst:pur_1", "inst:pur_2"}
	g, err := natsroles.GenerateInstances(dir, []string{"s1"}, instances, true)
	if err != nil {
		t.Fatal(err)
	}

	bodies := map[string]string{}
	for _, inst := range instances {
		role := natsroles.ProductRoleName(inst)
		token := natsroles.InstanceToken(inst)
		if g.PublicKeys[role] == "" {
			t.Errorf("no NKey public key for %s", role)
		}
		if g.SigningPublicKeys[inst] == "" {
			t.Errorf("registry has no entry under the full id %q", inst)
		}
		for _, path := range []string{
			filepath.Join(dir, "env", role+".env"),
			filepath.Join(dir, "env", "instances", role+".env"),
		} {
			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("read %s: %v", path, err)
			}
			if st, _ := os.Stat(path); st.Mode().Perm() != 0o600 {
				t.Errorf("%s mode %v, want 0600", path, st.Mode().Perm())
			}
			body := string(raw)
			if got := envValue(t, body, "PRODUCT_INSTANCE_ID"); got != inst {
				t.Errorf("%s PRODUCT_INSTANCE_ID = %q, want the full id", path, got)
			}
			if envValue(t, body, "PRODUCT_SIGNING_KEY") == "" || envValue(t, body, "NATS_NKEY_SEED") == "" {
				t.Errorf("%s misses its signing key or seed", path)
			}
			if got := envValue(t, body, "NATS_INBOX_PREFIX"); got != "_INBOX."+token {
				t.Errorf("%s inbox = %q", path, got)
			}
			if strings.Contains(body, "SERVICE_IDENTITY_ID=") || strings.Contains(body, "SERVICE_SIGNING_KEY=") {
				t.Errorf("%s carries service identity variables", path)
			}
			registry := envValue(t, body, "SERVICE_PUBLIC_KEYS")
			for _, id := range []string{"inst:pur_1=", "inst:pur_2=", "dev-instance=", "creator="} {
				if !strings.Contains(registry, id) {
					t.Errorf("%s registry misses %s", path, id)
				}
			}
			if prev, ok := bodies[inst]; ok && prev != body {
				t.Errorf("env/ and env/instances/ copies of %s differ", role)
			}
			bodies[inst] = body
		}
	}
	// One instance's file never carries the other's secrets.
	for _, inst := range instances {
		other := instances[0]
		if other == inst {
			other = instances[1]
		}
		for _, key := range []string{"PRODUCT_SIGNING_KEY", "NATS_NKEY_SEED"} {
			if secret := envValue(t, bodies[other], key); secret == "" || strings.Contains(bodies[inst], secret) {
				t.Errorf("%s file carries %s's %s", inst, other, key)
			}
		}
	}
	// The public registry file is keyed by the full ids too.
	raw, err := os.ReadFile(g.RegistryFile)
	if err != nil {
		t.Fatal(err)
	}
	for _, inst := range instances {
		if !strings.Contains(string(raw), inst+"=") {
			t.Errorf("public-keys.txt misses %q", inst)
		}
	}
	// The dev template is a product identity named dev-instance.
	dev, err := os.ReadFile(filepath.Join(dir, "env", "product.env"))
	if err != nil {
		t.Fatal(err)
	}
	if got := envValue(t, string(dev), "PRODUCT_INSTANCE_ID"); got != "dev-instance" {
		t.Errorf("dev product identity = %q, want dev-instance", got)
	}
	if _, err := os.Stat(filepath.Join(dir, "env", "instances", "product.env")); err != nil {
		t.Errorf("dev product identity not under env/instances: %v", err)
	}

	// Re-running rotates no seed and no signing key.
	role := natsroles.ProductRoleName(instances[0])
	seedBefore, _ := os.ReadFile(filepath.Join(dir, "seeds", role+".seed"))
	signingBefore, _ := os.ReadFile(filepath.Join(dir, "seeds", role+".signing"))
	second, err := natsroles.GenerateInstances(dir, []string{"s1"}, instances, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(second.Created) != 0 {
		t.Errorf("second run created %v", second.Created)
	}
	seedAfter, _ := os.ReadFile(filepath.Join(dir, "seeds", role+".seed"))
	signingAfter, _ := os.ReadFile(filepath.Join(dir, "seeds", role+".signing"))
	if string(seedBefore) != string(seedAfter) || string(signingBefore) != string(signingAfter) {
		t.Error("a re-run rotated an instance seed or signing key")
	}
	for id, pub := range g.SigningPublicKeys {
		if second.SigningPublicKeys[id] != pub {
			t.Errorf("signing public key of %q changed", id)
		}
	}
}
