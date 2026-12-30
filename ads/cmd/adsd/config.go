package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

// config is everything adsd reads from the environment (G-60).
type config struct {
	PostgresDSN string
	NATSURL     string

	ServiceHMACSecret string
	ServiceID         string
	Operators         []string
	AdminIDs          []int64

	// Key signs slot replies: the platform's private key (the same seed the
	// hub holds as PLATFORM_PRIVATE_KEY).
	Key ed25519.PrivateKey

	AdsAccount string
	Revenue    string

	SettleEvery time.Duration
	// ReadinessEvery is how often every live campaign's chat is asked about.
	ReadinessEvery time.Duration
	// PublishEvery is the publisher scheduler's pass; ScoreEvery how often the
	// daily verification looks (it scores a source once a day whatever this is).
	PublishEvery time.Duration
	ScoreEvery   time.Duration
	// ChannelBotURL and GroupBotURL are the add-the-bot links shown to chat owners.
	ChannelBotURL string
	GroupBotURL   string
	RecheckAfter  time.Duration
	HealthAddr    string
	Instance      string

	// Decision notices to advertisers (send-only; adsbot polls this token).
	BotToken       string
	AdsBotUsername string
	// TelegramAPI is for tests only (TELEGRAM_API_URL); empty is api.telegram.org.
	TelegramAPI string

	// PublicURL is the https origin the panel serves /m/ads/<sha>.jpg from;
	// without it a view ad with a photo is not offered to products.
	PublicURL string
}

func loadConfig() (config, error) {
	c := config{
		PostgresDSN:       os.Getenv("POSTGRES_DSN"),
		NATSURL:           envOr("NATS_URL", "nats://127.0.0.1:4222"),
		ServiceHMACSecret: os.Getenv("SERVICE_HMAC_SECRET"),
		ServiceID:         envOr("SERVICE_ID", "ads"),
		AdsAccount:        envOr("ADS_ACCOUNT", "system:ads"),
		Revenue:           envOr("REVENUE_ACCOUNT", "system:revenue"),
		HealthAddr:        envOr("HEALTH_ADDR", ":8089"),
		Instance:          os.Getenv("INSTANCE_ID"),
		BotToken:          strings.TrimSpace(os.Getenv("BOT_TOKEN")),
		AdsBotUsername:    strings.TrimPrefix(strings.TrimSpace(os.Getenv("ADS_BOT_USERNAME")), "@"),
		TelegramAPI:       strings.TrimSpace(os.Getenv("TELEGRAM_API_URL")),
		PublicURL:         strings.TrimRight(strings.TrimSpace(os.Getenv("PUBLIC_URL")), "/"),
		ChannelBotURL:     strings.TrimSpace(os.Getenv("PUBLISHER_CHANNEL_BOT_URL")),
		GroupBotURL:       strings.TrimSpace(os.Getenv("PUBLISHER_GROUP_BOT_URL")),
	}
	if c.PostgresDSN == "" {
		return config{}, fmt.Errorf("config: POSTGRES_DSN is required")
	}
	for _, s := range strings.Split(envOr("OPERATOR_SERVICES", "panel"), ",") {
		if s = strings.TrimSpace(s); s != "" {
			c.Operators = append(c.Operators, s)
		}
	}
	// Who is told in Telegram about what needs an operator; optional.
	for _, s := range strings.Split(os.Getenv("ADMIN_IDS"), ",") {
		if s = strings.TrimSpace(s); s == "" {
			continue
		}
		id, err := strconv.ParseInt(s, 10, 64)
		if err != nil || id <= 0 {
			return config{}, fmt.Errorf("config: ADMIN_IDS must be Telegram user ids separated by commas")
		}
		c.AdminIDs = append(c.AdminIDs, id)
	}
	seed, err := hex.DecodeString(os.Getenv("PLATFORM_PRIVATE_KEY"))
	if err != nil || len(seed) != ed25519.SeedSize {
		return config{}, fmt.Errorf("config: PLATFORM_PRIVATE_KEY must be %d hex-encoded bytes", ed25519.SeedSize)
	}
	c.Key = ed25519.NewKeyFromSeed(seed)
	if c.SettleEvery, err = envDur("SETTLE_EVERY", time.Hour); err != nil {
		return config{}, err
	}
	if c.ReadinessEvery, err = envDur("READINESS_EVERY", 5*time.Minute); err != nil {
		return config{}, err
	}
	if c.PublishEvery, err = envDur("PUBLISH_EVERY", time.Minute); err != nil {
		return config{}, err
	}
	if c.ScoreEvery, err = envDur("SCORE_EVERY", time.Hour); err != nil {
		return config{}, err
	}
	if c.RecheckAfter, err = envDur("RECHECK_AFTER", 6*time.Hour); err != nil {
		return config{}, err
	}
	if c.Instance == "" {
		var b [4]byte
		if _, err := rand.Read(b[:]); err != nil {
			return config{}, err
		}
		c.Instance = "ads-" + hex.EncodeToString(b[:])
	}
	return c, nil
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func envDur(key string, fallback time.Duration) (time.Duration, error) {
	v := os.Getenv(key)
	if v == "" {
		return fallback, nil
	}
	d, err := time.ParseDuration(v)
	if err != nil || d <= 0 {
		return 0, fmt.Errorf("config: %s must be a positive duration", key)
	}
	return d, nil
}
