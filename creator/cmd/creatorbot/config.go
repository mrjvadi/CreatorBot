package main

import (
	"fmt"
	"net/url"
	"os"
	"strings"
)

// config is everything creatorbot reads from the environment. It fails closed:
// a missing required value stops the process at start.
type config struct {
	BotToken          string
	NATSURL           string
	RedisURL          string
	PanelAuthRedisURL string
	SealSecret        string
	ServiceID         string
	HealthAddr        string

	// Optional: a missing username or URL hides the button that needs it.
	PanelURL           string
	WalletBotUsername  string
	CreatorBotUsername string
	AdsBotUsername     string

	// AutoRenewActive mirrors creatord's AUTO_RENEWAL_ENABLED: while false the
	// bot never says renewal is automatic.
	AutoRenewActive bool

	// TelegramAPI is for tests only; empty is api.telegram.org.
	TelegramAPI string
}

func loadConfig(get func(string) string) (config, error) {
	c := config{
		BotToken:           strings.TrimSpace(get("BOT_TOKEN")),
		NATSURL:            strings.TrimSpace(get("NATS_URL")),
		RedisURL:           strings.TrimSpace(get("REDIS_URL")),
		PanelAuthRedisURL:  strings.TrimSpace(get("PANEL_AUTH_REDIS_URL")),
		SealSecret:         get("CREATORBOT_SEAL_SECRET"),
		ServiceID:          orDefault(get("SERVICE_ID"), "creatorbot"),
		HealthAddr:         orDefault(get("HEALTH_ADDR"), ":8089"),
		PanelURL:           strings.TrimRight(strings.TrimSpace(get("PANEL_URL")), "/"),
		WalletBotUsername:  strings.TrimPrefix(strings.TrimSpace(get("WALLET_BOT_USERNAME")), "@"),
		CreatorBotUsername: strings.TrimPrefix(strings.TrimSpace(get("CREATOR_BOT_USERNAME")), "@"),
		AdsBotUsername:     strings.TrimPrefix(strings.TrimSpace(get("ADS_BOT_USERNAME")), "@"),
		AutoRenewActive:    get("AUTO_RENEWAL_ENABLED") == "true",
		TelegramAPI:        strings.TrimSpace(get("TELEGRAM_API_URL")),
	}
	for _, r := range []struct{ name, val string }{
		{"BOT_TOKEN", c.BotToken}, {"NATS_URL", c.NATSURL}, {"REDIS_URL", c.RedisURL}, {"CREATORBOT_SEAL_SECRET", c.SealSecret},
	} {
		if r.val == "" {
			return config{}, fmt.Errorf("config: %s is required", r.name)
		}
	}
	if c.PanelURL != "" {
		u, err := url.Parse(c.PanelURL)
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
			return config{}, fmt.Errorf("config: PANEL_URL must be an http(s) URL")
		}
	}
	if c.PanelAuthRedisURL != "" {
		u, err := url.Parse(c.PanelURL)
		if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil ||
			(u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
			return config{}, fmt.Errorf("config: panel authentication requires an HTTPS origin in PANEL_URL")
		}
	}
	return c, nil
}

func orDefault(v, d string) string {
	if strings.TrimSpace(v) == "" {
		return d
	}
	return strings.TrimSpace(v)
}

func osGet(k string) string { return os.Getenv(k) }
