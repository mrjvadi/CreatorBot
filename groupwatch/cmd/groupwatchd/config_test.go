package main

import (
	"testing"
	"time"
)

func setEnv(t *testing.T, kv map[string]string) {
	t.Helper()
	for _, k := range []string{"BOT_TOKEN", "POSTGRES_DSN", "NEW_ID_FLOOR", "FLUSH_EVERY", "HOURLY_EVERY", "LOG_LEVEL"} {
		t.Setenv(k, "")
	}
	for k, v := range kv {
		t.Setenv(k, v)
	}
}

func TestConfigNeedsATokenAndADatabase(t *testing.T) {
	setEnv(t, nil)
	if _, err := loadConfig(); err == nil {
		t.Error("no token, no database: expected an error")
	}
	setEnv(t, map[string]string{"BOT_TOKEN": "777:abc"})
	if _, err := loadConfig(); err == nil {
		t.Error("no database: expected an error")
	}
}

func TestConfigDefaultsAndBotID(t *testing.T) {
	setEnv(t, map[string]string{"BOT_TOKEN": "777:abc", "POSTGRES_DSN": "postgres://x"})
	c, err := loadConfig()
	if err != nil {
		t.Fatal(err)
	}
	id, err := c.botID()
	if err != nil || id != 777 || c.FlushEvery != 5*time.Minute || c.HourlyTick != time.Hour || c.HealthAddr != ":8092" {
		t.Errorf("config = %+v, id = %d, %v", c, id, err)
	}
}

func TestConfigRefusesNonsense(t *testing.T) {
	for _, kv := range []map[string]string{
		{"FLUSH_EVERY": "soon"}, {"NEW_ID_FLOOR": "-1"}, {"LOG_LEVEL": "loud"},
	} {
		kv["BOT_TOKEN"], kv["POSTGRES_DSN"] = "777:abc", "postgres://x"
		setEnv(t, kv)
		if _, err := loadConfig(); err == nil {
			t.Errorf("%v accepted", kv)
		}
	}
}
