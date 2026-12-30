package main

import (
	"strings"
	"testing"
	"time"
)

func domainEnv(t *testing.T, kv map[string]string) config {
	t.Helper()
	for _, k := range []string{"BOTS_DOMAIN", "EDGE_TARGET", "EDGE_IPS", "PANEL_DOMAIN", "DNS_RESOLVERS", "DOMAIN_RECHECK",
		"DOMAIN_PENDING_RECHECK", "DANGLING_GRACE", "DOMAIN_PENDING_TTL", "DOMAINS_PER_INSTANCE", "EDGE_SERVICES", "DOMAIN_SALT"} {
		t.Setenv(k, "")
	}
	for k, v := range kv {
		t.Setenv(k, v)
	}
	c := config{ServiceHMACSecret: kv["SERVICE_HMAC_SECRET"]}
	if err := loadDomainConfig(&c); err != nil {
		t.Fatalf("%v: %v", kv, err)
	}
	return c
}

func TestWithoutABotsDomainTheFeatureIsOffWhateverElseIsSet(t *testing.T) {
	c := domainEnv(t, map[string]string{"EDGE_IPS": "203.0.113.10"})
	if c.BotsDomain != "" || c.DomainSalt != nil || c.EdgeTarget != "" {
		t.Fatalf("%+v", c)
	}
	if len(c.EdgeServices) != 1 || c.EdgeServices[0] != "edge" {
		t.Fatalf("edge services default: %v", c.EdgeServices)
	}
}

func TestDomainDefaults(t *testing.T) {
	c := domainEnv(t, map[string]string{"BOTS_DOMAIN": " ExampleBots.com. ", "SERVICE_HMAC_SECRET": "s"})
	if c.BotsDomain != "examplebots.com" || c.EdgeTarget != "edge.examplebots.com" {
		t.Fatalf("%q %q", c.BotsDomain, c.EdgeTarget)
	}
	if c.DomainRecheck != 6*time.Hour || c.DanglingGrace != 72*time.Hour || c.DomainPendingTTL != 7*24*time.Hour ||
		c.DomainsPerInstance != 3 || c.DomainPendingRecheck != 10*time.Minute {
		t.Fatalf("%+v", c)
	}
	if len(c.DomainSalt) == 0 {
		t.Fatal("no salt was derived from the service secret")
	}
	// Derived deterministically: the same secret gives the same salt on every replica.
	again := domainEnv(t, map[string]string{"BOTS_DOMAIN": "examplebots.com", "SERVICE_HMAC_SECRET": "s"})
	if string(again.DomainSalt) != string(c.DomainSalt) {
		t.Fatal("the derived salt is not stable")
	}
	other := domainEnv(t, map[string]string{"BOTS_DOMAIN": "examplebots.com", "SERVICE_HMAC_SECRET": "s", "DOMAIN_SALT": "own"})
	if string(other.DomainSalt) != "own" {
		t.Fatalf("explicit salt ignored: %q", other.DomainSalt)
	}
}

func TestDomainOverrides(t *testing.T) {
	c := domainEnv(t, map[string]string{
		"BOTS_DOMAIN": "examplebots.com", "SERVICE_HMAC_SECRET": "s", "EDGE_TARGET": "Lb.Example.net", "EDGE_IPS": "203.0.113.10, 2001:db8::1",
		"PANEL_DOMAIN": "panel.example.com", "DNS_RESOLVERS": "1.1.1.1:53,8.8.8.8:53", "DOMAIN_RECHECK": "1h", "DANGLING_GRACE": "24h",
		"DOMAINS_PER_INSTANCE": "5", "EDGE_SERVICES": "edge,edge2",
	})
	if c.EdgeTarget != "lb.example.net" || len(c.EdgeIPs) != 2 || len(c.DNSResolvers) != 2 || c.DomainRecheck != time.Hour ||
		c.DanglingGrace != 24*time.Hour || c.DomainsPerInstance != 5 || len(c.EdgeServices) != 2 || c.PanelDomain != "panel.example.com" {
		t.Fatalf("%+v", c)
	}
}

func TestDomainConfigRefusesUnsafeCombinations(t *testing.T) {
	for name, kv := range map[string]map[string]string{
		"bots domain is the panel's":    {"BOTS_DOMAIN": "panel.example.com", "PANEL_DOMAIN": "panel.example.com", "SERVICE_HMAC_SECRET": "s"},
		"bots domain under the panel's": {"BOTS_DOMAIN": "bots.panel.example.com", "PANEL_DOMAIN": "panel.example.com", "SERVICE_HMAC_SECRET": "s"},
		"panel under the bots domain":   {"BOTS_DOMAIN": "example.com", "PANEL_DOMAIN": "panel.example.com", "SERVICE_HMAC_SECRET": "s"},
		"a bots domain with no dot":     {"BOTS_DOMAIN": "bots", "SERVICE_HMAC_SECRET": "s"},
		"a wildcard bots domain":        {"BOTS_DOMAIN": "*.example.com", "SERVICE_HMAC_SECRET": "s"},
		"no salt and no secret":         {"BOTS_DOMAIN": "examplebots.com"},
		"a nonsense duration":           {"BOTS_DOMAIN": "examplebots.com", "SERVICE_HMAC_SECRET": "s", "DOMAIN_RECHECK": "often"},
		"a negative cap":                {"BOTS_DOMAIN": "examplebots.com", "SERVICE_HMAC_SECRET": "s", "DOMAINS_PER_INSTANCE": "-1"},
	} {
		for _, k := range []string{"BOTS_DOMAIN", "PANEL_DOMAIN", "DOMAIN_RECHECK", "DOMAINS_PER_INSTANCE", "DOMAIN_SALT", "EDGE_TARGET", "EDGE_IPS", "DNS_RESOLVERS", "EDGE_SERVICES", "DANGLING_GRACE", "DOMAIN_PENDING_TTL", "DOMAIN_PENDING_RECHECK"} {
			t.Setenv(k, "")
		}
		for k, v := range kv {
			t.Setenv(k, v)
		}
		c := config{ServiceHMACSecret: kv["SERVICE_HMAC_SECRET"]}
		if err := loadDomainConfig(&c); err == nil {
			t.Errorf("%s was accepted", name)
		} else if !strings.Contains(err.Error(), "config:") {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestTopupNoticeBotTokenIsOptional(t *testing.T) {
	t.Setenv("POSTGRES_DSN", "postgres://x")
	t.Setenv("CREATOR_BOT_TOKEN", "1:creator")
	t.Setenv("TOPUP_NOTICE_BOT_TOKEN", "")
	c, err := loadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if c.TopupNoticeBotToken != "" || c.CreatorBotToken != "1:creator" {
		t.Fatalf("unset: %q %q", c.TopupNoticeBotToken, c.CreatorBotToken)
	}
	t.Setenv("TOPUP_NOTICE_BOT_TOKEN", " 2:wallet ")
	if c, err = loadConfig(); err != nil || c.TopupNoticeBotToken != "2:wallet" {
		t.Fatalf("set: %q %v", c.TopupNoticeBotToken, err)
	}
}

func TestVersionChangesPerDay(t *testing.T) {
	t.Setenv("POSTGRES_DSN", "postgres://x")
	for env, want := range map[string]int{"": 5, "2": 2, "1000": 1000} {
		t.Setenv("VERSION_CHANGES_PER_DAY", env)
		c, err := loadConfig()
		if err != nil || c.VersionChangesPerDay != want {
			t.Fatalf("%q: got %d, %v; want %d", env, c.VersionChangesPerDay, err, want)
		}
	}
	for _, bad := range []string{"0", "-1", "abc", "1001"} {
		t.Setenv("VERSION_CHANGES_PER_DAY", bad)
		if _, err := loadConfig(); err == nil {
			t.Fatalf("%q was accepted", bad)
		}
	}
}
