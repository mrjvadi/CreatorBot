package main

import "testing"

func setAll(t *testing.T) {
	t.Setenv("BOT_TOKEN", "1:x")
	t.Setenv("REDIS_URL", "redis://127.0.0.1:6379/0")
	t.Setenv("SERVICE_HMAC_SECRET", "s")
	t.Setenv("WALLET_BOT_USERNAME", "")
}

func TestConfigFailsClosed(t *testing.T) {
	for _, k := range []string{"BOT_TOKEN", "REDIS_URL", "SERVICE_HMAC_SECRET"} {
		setAll(t)
		t.Setenv(k, "")
		if _, err := loadConfig(); err == nil {
			t.Errorf("started without %s", k)
		}
	}
	setAll(t)
	t.Setenv("WALLET_BOT_USERNAME", "a b")
	if _, err := loadConfig(); err == nil {
		t.Error("accepted a bad username")
	}
}

func TestConfigDefaults(t *testing.T) {
	setAll(t)
	t.Setenv("WALLET_BOT_USERNAME", "@my_wallet_bot")
	c, err := loadConfig()
	if err != nil || c.ServiceID != "adsbot" || c.Asset != "TON" || c.WalletBot != "my_wallet_bot" {
		t.Fatalf("%+v %v", c, err)
	}
}

func TestTelegramAPIOverrideIsReadForTests(t *testing.T) {
	setAll(t)
	t.Setenv("TELEGRAM_API_URL", " http://faketg:8080 ")
	c, err := loadConfig()
	if err != nil || c.TelegramAPI != "http://faketg:8080" {
		t.Fatalf("%+v %v", c, err)
	}
}
