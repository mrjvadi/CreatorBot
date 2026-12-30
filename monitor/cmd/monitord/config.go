package main

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/mrjvadi/platform-sdk-go/tg"

	"github.com/mrjvadi/monitor/internal/collect"
	"github.com/mrjvadi/monitor/internal/watch"
)

// config is everything monitord reads from the environment. None of it is
// logged but the counts and switches.
type config struct {
	NATSURL, DSN, Secret    string
	Owner                   int64
	BotToken, APIBase, Lang string
	PanelURL                string
	HealthAddr              string
	Callers                 []string
	Targets                 collect.Targets
	Every                   watch.Intervals
	// client, when set, is the bot's shared client (followToken).
	client *tg.Client
}

func loadConfig(env func(string) string) (config, error) {
	or := func(name, fallback string) string {
		if v := env(name); v != "" {
			return v
		}
		return fallback
	}
	c := config{
		NATSURL: or("NATS_URL", "nats://127.0.0.1:4222"), DSN: env("MONITOR_DSN"),
		Secret: env("SERVICE_HMAC_SECRET"), BotToken: env("MONITOR_BOT_TOKEN"),
		APIBase: env("TELEGRAM_API_BASE"), Lang: or("MONITOR_LANG", "fa"),
		PanelURL:   env("MONITOR_PANEL_URL"),
		HealthAddr: or("HEALTH_ADDR", ":8089"),
		Callers:    strings.Split(or("MONITOR_API_CALLERS", "panel"), ","),
	}
	if c.DSN == "" {
		return c, fmt.Errorf("config: MONITOR_DSN is required")
	}
	if c.Secret == "" {
		return c, fmt.Errorf("config: SERVICE_HMAC_SECRET is required")
	}
	var err error
	if v := env("MONITOR_OWNER_ID"); v != "" {
		if c.Owner, err = strconv.ParseInt(v, 10, 64); err != nil || c.Owner <= 0 {
			return c, fmt.Errorf("config: MONITOR_OWNER_ID must be a Telegram user id")
		}
	}
	if c.Targets, err = collect.ParseTargets(env("HEALTH_TARGETS")); err != nil {
		return c, err
	}
	for name, d := range map[string]*time.Duration{
		"JUDGE_EVERY": &c.Every.Judge, "OBSERVE_EVERY": &c.Every.Observe, "PROBE_EVERY": &c.Every.Probe,
	} {
		fallback := map[string]string{"JUDGE_EVERY": "5s", "OBSERVE_EVERY": "30s", "PROBE_EVERY": "20s"}[name]
		if *d, err = time.ParseDuration(or(name, fallback)); err != nil || *d < 100*time.Millisecond {
			return c, fmt.Errorf("config: %s must be a duration of at least 100ms", name)
		}
	}
	return c, nil
}

func environment() (config, error) { return loadConfig(os.Getenv) }
