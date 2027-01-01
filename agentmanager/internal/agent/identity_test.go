package agent

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	agentv1 "github.com/mrjvadi/platform-contracts/agent/v1"
	productv1 "github.com/mrjvadi/platform-contracts/product/v1"
)

// writeIdentity writes one instance's identity file as platform-nats
// generates it, with values distinct per tag so a test can tell whose
// identity a container got. Extra lines may be appended.
func writeIdentity(t *testing.T, dir, instance, tag string, extra ...string) {
	t.Helper()
	body := "NATS_NKEY_SEED=seed-" + tag + "\n" +
		"NATS_INBOX_PREFIX=_INBOX.inst-" + tag + "\n" +
		"PRODUCT_INSTANCE_ID=" + instance + "\n" +
		"PRODUCT_SIGNING_KEY=signing-" + tag + "\n" +
		"SERVICE_PUBLIC_KEYS=creator=pub-" + tag + "," + instance + "=pub-own-" + tag + "\n" +
		strings.Join(extra, "")
	writeFile(t, filepath.Join(dir, "product-"+LocalName(instance)+".env"), body)
}

func identityRig(t *testing.T, dir string) *rig {
	t.Helper()
	return newRig(t, func(c *Config) { c.IdentityDir = dir })
}

// Provision injects the instance's own identity and it overrides a shared
// seed and inbox left in base.env. Nothing else in the identity file is
// passed through.
func TestProvisionInjectsOwnIdentityOverSharedSeed(t *testing.T) {
	dir := t.TempDir()
	writeIdentity(t, dir, "inst:pur_1", "own", "EVIL=1\nPRODUCT_SETTINGS={\"planted\":true}\n")
	r := identityRig(t, dir)
	writeFile(t, filepath.Join(r.envDir, "base.env"),
		"NATS_URL=nats://nats:4222\nNATS_NKEY_SEED=seed-shared\nNATS_INBOX_PREFIX=_INBOX.shared\n")

	r.mustProvision("inst:pur_1", "k1")
	env := envMap(r.rt.Specs()[0].Env)
	want := map[string]string{
		"NATS_NKEY_SEED":        "seed-own",
		"NATS_INBOX_PREFIX":     "_INBOX.inst-own",
		"PRODUCT_SIGNING_KEY":   "signing-own",
		productv1.EnvInstanceID: "inst:pur_1",
		"SERVICE_PUBLIC_KEYS":   "creator=pub-own,inst:pur_1=pub-own-own",
		"NATS_URL":              "nats://nats:4222",
	}
	for k, v := range want {
		if env[k] != v {
			t.Errorf("env %s = %q, want %q", k, env[k], v)
		}
	}
	if _, ok := env["EVIL"]; ok {
		t.Error("a non-identity variable from the identity file was passed through")
	}
	if strings.Contains(env[productv1.EnvSettings], "planted") {
		t.Error("PRODUCT_SETTINGS came from the identity file")
	}
}

// A file naming another instance is refused, and no container is made.
func TestProvisionRejectsAnotherInstancesIdentityFile(t *testing.T) {
	dir := t.TempDir()
	// The file at inst:pur_1's token path names inst:pur_2.
	writeFile(t, filepath.Join(dir, "product-"+LocalName("inst:pur_1")+".env"),
		"NATS_NKEY_SEED=seed-other\nNATS_INBOX_PREFIX=_INBOX.other\n"+
			"PRODUCT_INSTANCE_ID=inst:pur_2\nPRODUCT_SIGNING_KEY=signing-other\n"+
			"SERVICE_PUBLIC_KEYS=creator=pub\n")
	r := identityRig(t, dir)
	if _, err := r.provision("inst:pur_1", "k1"); err == nil {
		t.Fatal("provision accepted another instance's identity file")
	}
	if _, ok := r.rt.Container(LocalName("inst:pur_1")); ok {
		t.Fatal("a container was created under another instance's identity")
	}
}

// IdentityDir set and the file missing: provision fails closed.
func TestProvisionFailsClosedWithoutIdentityFile(t *testing.T) {
	r := identityRig(t, t.TempDir())
	writeFile(t, filepath.Join(r.envDir, "base.env"), "NATS_NKEY_SEED=seed-shared\n")
	if _, err := r.provision("inst:pur_1", "k1"); err == nil {
		t.Fatal("provision started without an identity file")
	}
	if _, ok := r.rt.Container(LocalName("inst:pur_1")); ok {
		t.Fatal("a container was created without an identity")
	}
}

// Upgrade injects the current identity, and the finished journal holds
// neither the signing key nor the seed (nor the settings).
func TestUpgradeInjectsIdentityAndJournalHoldsNoSecret(t *testing.T) {
	dir := t.TempDir()
	writeIdentity(t, dir, "inst:a", "before")
	u := newUp(t, func(c *Config) { c.IdentityDir = dir })
	// The identity file is regenerated (new registry) before the upgrade;
	// the new container must get the current one, not the old copy.
	writeIdentity(t, dir, "inst:a", "after")

	u.mustUpgrade("up-1", newRef)
	j := u.finished()
	u.wantOutcome(j, agentv1.UpgradeSucceeded, "")
	u.wantRunning(newID)
	st, _ := u.rt.Container(LocalName(u.inst))
	env := envMap(st.Env)
	if env["NATS_NKEY_SEED"] != "seed-after" || env["PRODUCT_SIGNING_KEY"] != "signing-after" ||
		env["NATS_INBOX_PREFIX"] != "_INBOX.inst-after" {
		t.Errorf("upgraded env identity = %q %q %q", env["NATS_NKEY_SEED"], env["PRODUCT_SIGNING_KEY"], env["NATS_INBOX_PREFIX"])
	}
	raw, err := os.ReadFile(u.a.journalPath(u.inst))
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"seed-after", "signing-after", "seed-before", "signing-before", "PRODUCT_SIGNING_KEY", "NATS_NKEY_SEED"} {
		if strings.Contains(string(raw), secret) {
			t.Errorf("finished journal contains %q", secret)
		}
	}
}

// IdentityDir set and the file gone: upgrade fails closed before anything
// is touched.
func TestUpgradeFailsClosedWithoutIdentityFile(t *testing.T) {
	dir := t.TempDir()
	writeIdentity(t, dir, "inst:a", "own")
	u := newUp(t, func(c *Config) { c.IdentityDir = dir })
	if err := os.Remove(filepath.Join(dir, "product-"+LocalName("inst:a")+".env")); err != nil {
		t.Fatal(err)
	}
	if _, err := u.upgrade("up-1", newRef); err == nil {
		t.Fatal("upgrade accepted without an identity file")
	}
	u.wantRunning(imgID)
	if _, ok := u.a.readJournal(u.inst); ok {
		t.Fatal("a journal was written for a refused upgrade")
	}
}

// Reconfigure refreshes the identity from the file instead of copying the
// replaced container's.
func TestReconfigureRefreshesIdentity(t *testing.T) {
	dir := t.TempDir()
	writeIdentity(t, dir, "inst:pur_1", "before")
	r := identityRig(t, dir)
	r.provisionURL("inst:pur_1", "k1", "https://old.example.com")

	writeIdentity(t, dir, "inst:pur_1", "after")
	if _, err := r.reconfigure("inst:pur_1", "r1", "https://new.example.com"); err != nil {
		t.Fatal(err)
	}
	r.a.Wait()
	st, ok := r.rt.Container(LocalName("inst:pur_1"))
	if !ok {
		t.Fatal("no container after reconfigure")
	}
	env := envMap(st.Env)
	if env["NATS_NKEY_SEED"] != "seed-after" || env["PRODUCT_SIGNING_KEY"] != "signing-after" ||
		env["NATS_INBOX_PREFIX"] != "_INBOX.inst-after" || env[productv1.EnvInstanceID] != "inst:pur_1" {
		t.Errorf("reconfigured env identity = %v", env)
	}
	if env[productv1.EnvPublicURL] != "https://new.example.com" {
		t.Errorf("public url = %q", env[productv1.EnvPublicURL])
	}
}

// A migrate job gets no identity: not a per-instance one, and not a shared
// seed left in base.env.
func TestMigrateJobGetsNoIdentity(t *testing.T) {
	dir := t.TempDir()
	writeIdentity(t, dir, "inst:a", "own")
	u := newUp(t, func(c *Config) { c.IdentityDir = dir })
	writeFile(t, filepath.Join(u.envDir, "base.env"),
		"NATS_URL=nats://nats:4222\nNATS_NKEY_SEED=seed-shared\nNATS_INBOX_PREFIX=_INBOX.shared\n")
	writeFile(t, filepath.Join(u.envDir, "uploader.migrate.env"),
		"PRODUCT_MIGRATE_DSN=postgres://owner:pw@db/x\n")

	u.mustJob("job-1")
	spec := u.rt.Specs()[len(u.rt.Specs())-1]
	env := envMap(spec.Env)
	for _, k := range []string{"NATS_NKEY_SEED", "NATS_INBOX_PREFIX", "PRODUCT_SIGNING_KEY", "SERVICE_PUBLIC_KEYS", productv1.EnvInstanceID} {
		if _, ok := env[k]; ok {
			t.Errorf("job env carries %s", k)
		}
	}
	if env[productv1.EnvMigrateDSN] == "" || env["NATS_URL"] == "" {
		t.Errorf("job env lost its own variables: %v", env)
	}
}

// No identity secret reaches the log, on success or on refusal.
func TestIdentitySecretsNeverReachTheLog(t *testing.T) {
	dir := t.TempDir()
	writeIdentity(t, dir, "inst:pur_1", "own")
	r := identityRig(t, dir)
	var buf bytes.Buffer
	r.a.log = slog.New(slog.NewTextHandler(&buf, nil))
	writeFile(t, filepath.Join(r.envDir, "base.env"), "NATS_NKEY_SEED=seed-shared\n")

	r.mustProvision("inst:pur_1", "k1")
	// A refused provision (no file for this instance) logs too.
	if _, err := r.a.Provision(context.Background(), provReq("inst:pur_2", "k2")); err == nil {
		t.Fatal("provision without identity file accepted")
	}
	r.a.Wait()
	for _, secret := range []string{"seed-own", "signing-own", "seed-shared"} {
		if strings.Contains(buf.String(), secret) {
			t.Errorf("log contains %q:\n%s", secret, buf.String())
		}
	}
}

// withoutSettings strips the identity secrets as well as the settings.
func TestWithoutSettingsStripsIdentitySecrets(t *testing.T) {
	env := []string{
		"PRODUCT_SETTINGS={\"token\":\"x\"}",
		"PRODUCT_SIGNING_KEY=signing-own",
		"NATS_NKEY_SEED=seed-own",
		"NATS_INBOX_PREFIX=_INBOX.inst-own",
		"SERVICE_PUBLIC_KEYS=creator=pub",
		"PRODUCT_INSTANCE_ID=inst:pur_1",
	}
	got := strings.Join(withoutSettings(env), "\n")
	for _, gone := range []string{"PRODUCT_SETTINGS", "signing-own", "seed-own"} {
		if strings.Contains(got, gone) {
			t.Errorf("withoutSettings kept %q in %q", gone, got)
		}
	}
	if !strings.Contains(got, "SERVICE_PUBLIC_KEYS=creator=pub") {
		t.Errorf("withoutSettings dropped the public registry: %q", got)
	}
}
