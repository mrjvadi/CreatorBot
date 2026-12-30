package main

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/mrjvadi/monitor/internal/collect"
)

func TestConfigNeedsItsDatabaseAndSecretAndChecksTheRest(t *testing.T) {
	base := map[string]string{"MONITOR_DSN": "dsn", "SERVICE_HMAC_SECRET": "s"}
	load := func(extra ...string) (config, error) {
		env := map[string]string{}
		for k, v := range base {
			env[k] = v
		}
		for i := 0; i < len(extra); i += 2 {
			env[extra[i]] = extra[i+1]
		}
		return loadConfig(func(name string) string { return env[name] })
	}
	c, err := load()
	if err != nil || c.BotToken != "" || c.Lang != "fa" || c.Every.Observe != 30*time.Second || c.Callers[0] != "panel" {
		t.Fatalf("%+v %v", c, err)
	}
	c, err = load("MONITOR_OWNER_ID", "7", "HEALTH_TARGETS", "walletd=http://walletd:8080/healthz")
	if err != nil || c.Owner != 7 || len(c.Targets) != 1 {
		t.Fatalf("%+v %v", c, err)
	}
	for name, bad := range map[string][]string{
		"no dsn":     {"MONITOR_DSN", ""},
		"no secret":  {"SERVICE_HMAC_SECRET", ""},
		"owner":      {"MONITOR_OWNER_ID", "-1"},
		"targets":    {"HEALTH_TARGETS", "walletd"},
		"too often":  {"OBSERVE_EVERY", "1ms"},
		"not a time": {"JUDGE_EVERY", "soon"},
	} {
		if _, err := load(bad...); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

// The deploy overlay's own health list must be one monitord accepts.
func TestTheComposeHealthTargetsParse(t *testing.T) {
	raw, err := os.ReadFile("../../deploy/compose.monitor.yml")
	if err != nil {
		t.Fatal(err)
	}
	_, rest, found := strings.Cut(string(raw), "HEALTH_TARGETS: >-\n")
	list, _, ends := strings.Cut(rest, "\n    networks:")
	if !found || !ends {
		t.Fatal("no HEALTH_TARGETS block")
	}
	targets, err := collect.ParseTargets(strings.ReplaceAll(list, "\n", " "))
	if err != nil || len(targets) != 12 {
		t.Fatal(len(targets), err)
	}
}
