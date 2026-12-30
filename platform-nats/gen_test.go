package natsroles_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	natsroles "github.com/mrjvadi/platform-nats"
)

func TestRunningGenTwiceKeepsEverySeedAndPublicKey(t *testing.T) {
	dir := t.TempDir()
	first, err := natsroles.Generate(dir, []string{"s1"}, false)
	if err != nil {
		t.Fatal(err)
	}
	seed, _ := os.ReadFile(filepath.Join(dir, "seeds", "creator.seed"))

	second, err := natsroles.Generate(dir, []string{"s1"}, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(second.Created) != 0 {
		t.Errorf("second run created seeds for %v", second.Created)
	}
	for role, pub := range first.PublicKeys {
		if second.PublicKeys[role] != pub {
			t.Errorf("%s public key changed", role)
		}
	}
	again, _ := os.ReadFile(filepath.Join(dir, "seeds", "creator.seed"))
	if string(seed) != string(again) {
		t.Error("a seed was rewritten")
	}
}

func TestAddingAServerKeepsTheExistingKeys(t *testing.T) {
	dir := t.TempDir()
	first, _ := natsroles.Generate(dir, []string{"s1"}, false)
	second, err := natsroles.Generate(dir, []string{"s1", "s2"}, false)
	if err != nil {
		t.Fatal(err)
	}
	if first.PublicKeys["agent-s1"] != second.PublicKeys["agent-s1"] {
		t.Error("adding s2 rotated agent-s1")
	}
	if second.PublicKeys["agent-s2"] == "" {
		t.Error("agent-s2 was not created")
	}
}

func TestSeedAndEnvFilesAreOwnerOnly(t *testing.T) {
	dir := t.TempDir()
	if _, err := natsroles.Generate(dir, []string{"s1"}, true); err != nil {
		t.Fatal(err)
	}
	for _, pat := range []string{"seeds/*.seed", "env/*.env"} {
		files, _ := filepath.Glob(filepath.Join(dir, pat))
		if len(files) == 0 {
			t.Fatalf("no files for %s", pat)
		}
		for _, f := range files {
			st, _ := os.Stat(f)
			if st.Mode().Perm() != 0o600 {
				t.Errorf("%s has mode %v", f, st.Mode().Perm())
			}
		}
	}
}

func TestAWiderExistingEnvFileIsTightened(t *testing.T) {
	dir := t.TempDir()
	if _, err := natsroles.Generate(dir, nil, false); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "env", "product.env")
	if err := os.Chmod(p, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := natsroles.Generate(dir, nil, false); err != nil {
		t.Fatal(err)
	}
	if st, _ := os.Stat(p); st.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", st.Mode().Perm())
	}
}

func TestTheConfigHasNoAnonymousUserAndNoSeed(t *testing.T) {
	dir := t.TempDir()
	g, err := natsroles.Generate(dir, []string{"s1"}, false)
	if err != nil {
		t.Fatal(err)
	}
	auth, _ := os.ReadFile(g.AuthConf)
	server, _ := os.ReadFile(g.ServerConf)
	for _, line := range strings.Split(string(auth)+string(server), "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "no_auth_user") {
			t.Error("a no_auth_user is configured")
		}
	}
	seed, _ := os.ReadFile(filepath.Join(dir, "seeds", "creator.seed"))
	if strings.Contains(string(auth), strings.TrimSpace(string(seed))) {
		t.Error("auth.conf carries a seed")
	}
	if !strings.Contains(string(server), "include auth.conf") {
		t.Error("nats.conf does not include auth.conf")
	}
}

func TestDevRolesAppearOnlyWithTheDevFlag(t *testing.T) {
	g, _ := natsroles.Generate(t.TempDir(), nil, false)
	if _, ok := g.PublicKeys["e2e"]; ok {
		t.Error("e2e generated without -dev")
	}
	g, _ = natsroles.Generate(t.TempDir(), nil, true)
	if _, ok := g.PublicKeys["e2e"]; !ok {
		t.Error("e2e missing with -dev")
	}
}

func TestACorruptExistingSeedIsAnErrorNotReplaced(t *testing.T) {
	dir := t.TempDir()
	if _, err := natsroles.Generate(dir, nil, false); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "seeds", "wallet.seed")
	_ = os.WriteFile(p, []byte("junk\n"), 0o600)
	if _, err := natsroles.Generate(dir, nil, false); err == nil {
		t.Fatal("corrupt seed was accepted")
	}
	if b, _ := os.ReadFile(p); string(b) != "junk\n" {
		t.Error("corrupt seed was overwritten")
	}
}
