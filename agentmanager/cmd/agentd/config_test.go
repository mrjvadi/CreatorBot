package main

import (
	"strings"
	"testing"
	"time"
)

func setEnv(t *testing.T, kv map[string]string) {
	t.Helper()
	for _, k := range []string{"ALLOWED_IMAGES_FILE", "UPGRADE_MONITOR", "UPGRADE_STABLE", "UPGRADE_PROBE_EVERY", "UPGRADE_ROLLBACK_WAIT", "JOB_RETENTION", "SERVER_ID", "DATA_ROOT", "ALLOWED_IMAGES", "ALLOWED_CALLERS", "PRODUCT_USER", "CPUS",
		"MEMORY_BUDGET_MB", "IDENTITY_DIR", "PRODUCT_NETWORK", "PRODUCT_RESTRICTED_NETWORK", "TICK_EVERY", "HEALTH_PROBE", "CHOWN_DATA", "HEALTH_ADDR", "INSTANCE_ID", "DOCKER_HOST", "CAPACITY"} {
		t.Setenv(k, "")
	}
	t.Setenv("CAPACITY", "3")
	t.Setenv("MEMORY_BUDGET_MB", "2048")
	for k, v := range kv {
		t.Setenv(k, v)
	}
}

func TestLoadConfigDefaults(t *testing.T) {
	setEnv(t, map[string]string{"SERVER_ID": "s1", "DATA_ROOT": "/srv/data"})
	c, err := loadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if c.ProductUser != "65532:65532" || len(c.AllowedCallers) != 1 || c.AllowedCallers[0] != "creator" ||
		!c.HealthProbe || !c.ChownData || c.HealthAddr != ":8089" || c.TickEvery != 5*time.Second ||
		c.CPUs != 1.0 || !strings.HasPrefix(c.Instance, "agentd-") || c.dockerScheme() != "unix" {
		t.Errorf("defaults: %+v", c)
	}
}

func TestLoadConfigRefuses(t *testing.T) {
	digest := "sha256:" + strings.Repeat("a", 64)
	cases := map[string]map[string]string{
		"no server":       {"DATA_ROOT": "/d"},
		"dotted server":   {"SERVER_ID": "a.b", "DATA_ROOT": "/d"},
		"spaced server":   {"SERVER_ID": "a b", "DATA_ROOT": "/d"},
		"no data root":    {"SERVER_ID": "s1"},
		"relative root":   {"SERVER_ID": "s1", "DATA_ROOT": "d"},
		"unpinned image":  {"SERVER_ID": "s1", "DATA_ROOT": "/d", "ALLOWED_IMAGES": "a@" + digest + ",b:latest"},
		"bad duration":    {"SERVER_ID": "s1", "DATA_ROOT": "/d", "TICK_EVERY": "soon"},
		"bad bool":        {"SERVER_ID": "s1", "DATA_ROOT": "/d", "HEALTH_PROBE": "maybe"},
		"bad cpus":        {"SERVER_ID": "s1", "DATA_ROOT": "/d", "CPUS": "lots"},
		"wildcard server": {"SERVER_ID": "*", "DATA_ROOT": "/d"},
		"root user":       {"SERVER_ID": "s1", "DATA_ROOT": "/d", "PRODUCT_USER": "0:0"},
		"host network":    {"SERVER_ID": "s1", "DATA_ROOT": "/d", "PRODUCT_NETWORK": "host"},
		"zero capacity":   {"SERVER_ID": "s1", "DATA_ROOT": "/d", "CAPACITY": "0"},
		"short digest":    {"SERVER_ID": "s1", "DATA_ROOT": "/d", "ALLOWED_IMAGES": "a@sha256:aa"},
	}
	for name, env := range cases {
		setEnv(t, env)
		if _, err := loadConfig(); err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
}

func TestLoadConfigImagesNameTheBadIndex(t *testing.T) {
	digest := "sha256:" + strings.Repeat("a", 64)
	setEnv(t, map[string]string{"SERVER_ID": "s1", "DATA_ROOT": "/d",
		"ALLOWED_IMAGES": "a@" + digest + "\n b@" + digest + " ,\nc:latest"})
	_, err := loadConfig()
	if err == nil || !strings.Contains(err.Error(), "entry 2") || strings.Contains(err.Error(), "c:latest") {
		t.Errorf("err = %v", err)
	}
	setEnv(t, map[string]string{"SERVER_ID": "s1", "DATA_ROOT": "/d",
		"ALLOWED_IMAGES": "a@" + digest + ",\n b@" + digest, "DOCKER_HOST": "tcp://docker-socket-proxy:2375"})
	c, err := loadConfig()
	if err != nil || len(c.AllowedImages) != 2 || c.dockerScheme() != "tcp" {
		t.Errorf("list: %+v %v", c, err)
	}
}

// IDENTITY_DIR reaches the agent config; unset stays empty (no
// per-instance identity injected).
func TestLoadConfigIdentityDir(t *testing.T) {
	setEnv(t, map[string]string{"SERVER_ID": "s1", "DATA_ROOT": "/srv/data"})
	c, err := loadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if c.IdentityDir != "" || c.agentConfig().IdentityDir != "" {
		t.Errorf("IdentityDir = %q, want empty by default", c.IdentityDir)
	}
	setEnv(t, map[string]string{"SERVER_ID": "s1", "DATA_ROOT": "/srv/data",
		"IDENTITY_DIR": "/etc/agentd/identity"})
	c, err = loadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if c.IdentityDir != "/etc/agentd/identity" || c.agentConfig().IdentityDir != "/etc/agentd/identity" {
		t.Errorf("IdentityDir = %q / %q", c.IdentityDir, c.agentConfig().IdentityDir)
	}
}
