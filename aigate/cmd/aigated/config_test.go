package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const file = `[{"name":"or","kind":"openrouter","base_url":"https://example.test/v1","api_key":"sk-very-secret"}]`

func env(t *testing.T, body string, mode os.FileMode) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "upstreams.json")
	if err := os.WriteFile(path, []byte(body), mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
	t.Setenv("AIGATE_DSN", "postgres://x")
	t.Setenv("SERVICE_HMAC_SECRET", "s")
	t.Setenv("AIGATE_UPSTREAMS_FILE", path)
}

func TestTheKeyFileMustBePrivateAndItsContentsNeverAppearInAnError(t *testing.T) {
	env(t, file, 0o600)
	c, err := loadConfig()
	if err != nil || len(c.Upstreams) != 1 || c.Revenue != "system:revenue" {
		t.Fatalf("%v %v", c.Upstreams, err)
	}
	if strings.Contains(c.Upstreams[0].String(), "sk-") {
		t.Fatal("the key is printed with the endpoint")
	}
	for name, bad := range map[string]struct {
		body string
		mode os.FileMode
	}{
		"readable by others": {file, 0o644},
		"broken json":        {file[:len(file)-3], 0o600},
		"unknown kind":       {strings.Replace(file, "openrouter", "x", 1), 0o600},
		"bad url":            {strings.Replace(file, "https://", "ftp://", 1), 0o600},
	} {
		env(t, bad.body, bad.mode)
		_, err := loadConfig()
		if err == nil || strings.Contains(err.Error(), "sk-very") {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestWithoutTheMasterSecretItDoesNotStart(t *testing.T) {
	env(t, file, 0o600)
	t.Setenv("SERVICE_HMAC_SECRET", "")
	if _, err := loadConfig(); err == nil {
		t.Fatal("started without a secret")
	}
}
