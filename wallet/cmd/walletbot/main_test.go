package main

import "testing"

func env(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func TestConfigFailsClosed(t *testing.T) {
	full := map[string]string{"BOT_TOKEN": "1:x", "NATS_URL": "nats://x", "REDIS_URL": "redis://x", "SERVICE_HMAC_SECRET": "s"}
	if _, err := loadConfig(env(full)); err != nil {
		t.Fatal(err)
	}
	for k := range full {
		m := map[string]string{}
		for a, b := range full {
			m[a] = b
		}
		delete(m, k)
		if _, err := loadConfig(env(m)); err == nil {
			t.Errorf("missing %s accepted", k)
		}
	}
	bad := map[string]string{"TON_DEPOSIT_ADDRESS": "nope"}
	for a, b := range full {
		bad[a] = b
	}
	if _, err := loadConfig(env(bad)); err == nil {
		t.Error("bad deposit address accepted")
	}
}

func TestNoticeIntervalIsValidated(t *testing.T) {
	base := map[string]string{"BOT_TOKEN": "1:x", "NATS_URL": "nats://x", "REDIS_URL": "redis://x", "SERVICE_HMAC_SECRET": "s"}
	c, err := loadConfig(env(base))
	if err != nil || c.noticeEvery.Seconds() != 15 {
		t.Fatalf("%v %v", c.noticeEvery, err)
	}
	base["NOTICE_INTERVAL"] = "30s"
	if c, err = loadConfig(env(base)); err != nil || c.noticeEvery.Seconds() != 30 {
		t.Fatalf("%v %v", c.noticeEvery, err)
	}
	for _, bad := range []string{"0s", "soon", "-5s", "1h"} {
		base["NOTICE_INTERVAL"] = bad
		if _, err := loadConfig(env(base)); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}
