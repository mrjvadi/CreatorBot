package main

import (
	"strings"
	"testing"
)

func tgEnv(t *testing.T, admins, owners string) {
	t.Helper()
	t.Setenv("PUBLIC_URL", "https://panel.example.com")
	t.Setenv("HUB_BOT_TOKEN", "1:tok")
	t.Setenv("HUB_BOT_USERNAME", "hubbot")
	t.Setenv("PLATFORM_PRIVATE_KEY", strings.Repeat("ab", 32))
	t.Setenv("SESSION_SECRET", strings.Repeat("s", 32))
	t.Setenv("DIRECTORY_FILE", "dir.json")
	t.Setenv("NATS_URL", "")
	t.Setenv("PLATFORM_ADMINS", admins)
	t.Setenv("TG_ACCOUNTS_OWNERS", owners)
}

func TestTGOwnersConfig(t *testing.T) {
	tgEnv(t, "900,901", "")
	if c, err := loadConfig(); err != nil || len(c.tgOwners) != 0 {
		t.Fatalf("empty means off: %v %v", c.tgOwners, err)
	}
	tgEnv(t, "900,901", " 900 ")
	if c, err := loadConfig(); err != nil || len(c.tgOwners) != 1 || c.tgOwners[0] != 900 {
		t.Fatalf("%v %v", c.tgOwners, err)
	}
	for _, bad := range []string{"abc", "-5", "555"} { // not a number, not positive, not an admin
		tgEnv(t, "900,901", bad)
		if _, err := loadConfig(); err == nil {
			t.Fatalf("%q was accepted", bad)
		}
	}
}
