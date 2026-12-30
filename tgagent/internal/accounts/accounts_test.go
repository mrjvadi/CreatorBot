package accounts

import (
	"os"
	"strings"
	"testing"

	"github.com/mrjvadi/tgagent/internal/home"
)

func newStore(t *testing.T) Store {
	return Store{Root: home.Home{Dir: t.TempDir() + "/root"}}
}

func TestNameValidationAndTraversal(t *testing.T) {
	for _, ok := range []string{"main", "a", "wallet_test-2", strings.Repeat("a", 32)} {
		if !ValidName(ok) {
			t.Errorf("%q rejected", ok)
		}
	}
	for _, bad := range []string{"", "..", ".", "../x", "a/b", `a\b`, "A", "a b", "a.b", "é", strings.Repeat("a", 33), "a\x00b", "x/../y", "/etc"} {
		if ValidName(bad) {
			t.Errorf("%q accepted", bad)
		}
		s := newStore(t)
		if _, err := s.Home(bad); err == nil {
			t.Errorf("Home(%q) accepted", bad)
		}
		if _, err := s.Create(bad); err == nil {
			t.Errorf("Create(%q) accepted", bad)
		}
	}
}

func TestCreateListResolve(t *testing.T) {
	t.Setenv("TGAGENT_ACCOUNT", "")
	s := newStore(t)
	if _, _, err := s.Resolve(""); err == nil || !strings.Contains(err.Error(), "no accounts") {
		t.Fatalf("%v", err)
	}
	h, err := s.Create("one")
	if err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Stat(h.Dir); fi.Mode().Perm() != 0o700 {
		t.Fatalf("mode %v", fi.Mode().Perm())
	}
	if _, err := s.Create("one"); err == nil {
		t.Fatal("duplicate accepted")
	}
	if n, _, err := s.Resolve(""); err != nil || n != "one" {
		t.Fatalf("single account default: %v %v", n, err)
	}
	s.Create("two")
	_, _, err = s.Resolve("")
	if err == nil || !strings.Contains(err.Error(), "one") || !strings.Contains(err.Error(), "two") {
		t.Fatalf("must list accounts: %v", err)
	}
	t.Setenv("TGAGENT_ACCOUNT", "two")
	if n, _, err := s.Resolve(""); err != nil || n != "two" {
		t.Fatalf("env: %v %v", n, err)
	}
	if n, _, err := s.Resolve("one"); err != nil || n != "one" {
		t.Fatalf("flag beats env: %v %v", n, err)
	}
	if _, _, err := s.Resolve("nope"); err == nil {
		t.Fatal("missing account accepted")
	}
	// A stray non-account directory is ignored.
	os.Mkdir(s.accountsDir()+"/Bad Name", 0o700)
	if l, _ := s.List(); len(l) != 2 {
		t.Fatalf("%v", l)
	}
}

func TestConfigAndProxy(t *testing.T) {
	s := newStore(t)
	h, _ := s.Create("a")
	t.Setenv("TGAGENT_PROXY", "socks5://env:1")
	if EffectiveProxy(h) != "socks5://env:1" {
		t.Fatal("env fallback")
	}
	SaveConfig(h, Config{Proxy: "socks5://u:p@h:2", Display: "X"})
	if EffectiveProxy(h) != "socks5://u:p@h:2" {
		t.Fatal("account proxy wins")
	}
	if fi, _ := os.Stat(h.Path("config.json")); fi.Mode().Perm() != 0o600 {
		t.Fatal("config mode")
	}
	if MaskProxy("socks5://u:p@h:2") != "socks5://***@h:2" || MaskProxy("socks5://h:2") != "socks5://h:2" {
		t.Fatal("mask")
	}
}
