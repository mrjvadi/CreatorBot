package main

import (
	"fmt"
	"os"
	"strings"

	"github.com/mrjvadi/platform-sdk-go/botkit"
)

// config is everything adsbot reads from the environment. Anything required
// and missing stops the process at start; nothing here is ever logged.
type config struct {
	BotToken   string
	NATSURL    string
	RedisURL   string
	ServiceID  string
	HMACSecret string
	HealthAddr string
	Asset      string
	WalletBot  string
	AdsBot     string
	CreatorBot string
	// TelegramAPI is for tests only (TELEGRAM_API_URL); empty is api.telegram.org.
	TelegramAPI string
}

func loadConfig() (config, error) {
	c := config{
		BotToken:    strings.TrimSpace(os.Getenv("BOT_TOKEN")),
		NATSURL:     envOr("NATS_URL", "nats://127.0.0.1:4222"),
		RedisURL:    strings.TrimSpace(os.Getenv("REDIS_URL")),
		ServiceID:   envOr("SERVICE_ID", "adsbot"),
		HMACSecret:  os.Getenv("SERVICE_HMAC_SECRET"),
		HealthAddr:  envOr("HEALTH_ADDR", ":8091"),
		Asset:       strings.ToUpper(envOr("ADS_ASSET", "TON")),
		WalletBot:   strings.TrimPrefix(strings.TrimSpace(os.Getenv("WALLET_BOT_USERNAME")), "@"),
		AdsBot:      strings.TrimPrefix(strings.TrimSpace(os.Getenv("ADS_BOT_USERNAME")), "@"),
		CreatorBot:  strings.TrimPrefix(strings.TrimSpace(os.Getenv("CREATOR_BOT_USERNAME")), "@"),
		TelegramAPI: strings.TrimSpace(os.Getenv("TELEGRAM_API_URL")),
	}
	for name, v := range map[string]string{"BOT_TOKEN": c.BotToken, "REDIS_URL": c.RedisURL, "SERVICE_HMAC_SECRET": c.HMACSecret} {
		if v == "" {
			return config{}, fmt.Errorf("config: %s is required", name)
		}
	}
	for name, u := range map[string]string{"WALLET_BOT_USERNAME": c.WalletBot, "ADS_BOT_USERNAME": c.AdsBot, "CREATOR_BOT_USERNAME": c.CreatorBot} {
		if u == "" {
			continue
		}
		if _, err := botkit.DeepLink(u, ""); err != nil {
			return config{}, fmt.Errorf("config: %s is not a bot username", name)
		}
	}
	return c, nil
}

func envOr(k, d string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return d
}
