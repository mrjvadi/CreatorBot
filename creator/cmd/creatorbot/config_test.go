package main

import "testing"

func env(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func full() map[string]string {
	return map[string]string{"BOT_TOKEN": "1:x", "NATS_URL": "nats://x", "REDIS_URL": "redis://x", "CREATORBOT_SEAL_SECRET": "s"}
}

func TestConfigRequired(t *testing.T) {
	for _, k := range []string{"BOT_TOKEN", "NATS_URL", "REDIS_URL", "CREATORBOT_SEAL_SECRET"} {
		m := full()
		delete(m, k)
		if _, err := loadConfig(env(m)); err == nil {
			t.Errorf("missing %s must stop startup", k)
		}
	}
	c, err := loadConfig(env(full()))
	if err != nil || c.ServiceID != "creatorbot" || c.HealthAddr != ":8089" {
		t.Fatalf("%+v %v", c, err)
	}
}

func TestConfigPanelURL(t *testing.T) {
	m := full()
	m["PANEL_URL"] = "javascript:alert(1)"
	if _, err := loadConfig(env(m)); err == nil {
		t.Fatal("a non-http panel url must be refused")
	}
	m["PANEL_URL"] = "https://panel.example/"
	m["WALLET_BOT_USERNAME"] = "@walletbot"
	c, err := loadConfig(env(m))
	if err != nil || c.PanelURL != "https://panel.example" || c.WalletBotUsername != "walletbot" {
		t.Fatalf("%+v %v", c, err)
	}
}

func TestConfigAdsBotAndAutoRenew(t *testing.T) {
	m := full()
	m["ADS_BOT_USERNAME"] = "@adsbot"
	m["AUTO_RENEWAL_ENABLED"] = "true"
	c, err := loadConfig(env(m))
	if err != nil || c.AdsBotUsername != "adsbot" || !c.AutoRenewActive {
		t.Fatalf("%+v %v", c, err)
	}
	c, _ = loadConfig(env(full()))
	if c.AdsBotUsername != "" || c.AutoRenewActive {
		t.Fatalf("defaults: %+v", c)
	}
}

func TestPanelAuthRequiresHTTPSOrigin(t *testing.T) {
	m := map[string]string{
		"BOT_TOKEN": "test", "NATS_URL": "nats://localhost",
		"REDIS_URL": "redis://localhost", "CREATORBOT_SEAL_SECRET": "test",
		"PANEL_AUTH_REDIS_URL": "redis://localhost/1",
	}
	for _, origin := range []string{"", "http://panel.example", "https://panel.example/path", "https://panel.example?x=1", "https://other@panel.example"} {
		m["PANEL_URL"] = origin
		if _, err := loadConfig(func(k string) string { return m[k] }); err == nil {
			t.Errorf("accepted invalid authentication origin %q", origin)
		}
	}
	m["PANEL_URL"] = "https://panel.example/"
	cfg, err := loadConfig(func(k string) string { return m[k] })
	if err != nil || cfg.PanelAuthRedisURL != m["PANEL_AUTH_REDIS_URL"] {
		t.Fatalf("valid config: %v", err)
	}
}
