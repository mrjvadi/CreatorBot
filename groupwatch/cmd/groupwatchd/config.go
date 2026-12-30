package main

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"time"
)

// config is everything groupwatchd reads from the environment. The token and
// the database password are in it and are never logged.
type config struct {
	BotToken    string
	PostgresDSN string
	NATSURL     string
	APIBase     string // "" = api.telegram.org
	HealthAddr  string
	Instance    string
	LogLevel    slog.Level

	NewIDFloor int64
	FlushEvery time.Duration
	HourlyTick time.Duration
}

func loadConfig() (config, error) {
	c := config{
		BotToken:    strings.TrimSpace(os.Getenv("BOT_TOKEN")),
		PostgresDSN: os.Getenv("POSTGRES_DSN"),
		NATSURL:     envOr("NATS_URL", "nats://127.0.0.1:4222"),
		APIBase:     strings.TrimSpace(os.Getenv("TELEGRAM_API_BASE")),
		HealthAddr:  envOr("HEALTH_ADDR", ":8092"),
		Instance:    envOr("INSTANCE_ID", hostname()),
	}
	if c.BotToken == "" || !strings.Contains(c.BotToken, ":") {
		return config{}, errors.New("config: BOT_TOKEN is required and looks like <id>:<secret>")
	}
	if c.PostgresDSN == "" {
		return config{}, errors.New("config: POSTGRES_DSN is required")
	}
	var err error
	if c.LogLevel, err = parseLevel(envOr("LOG_LEVEL", "info")); err != nil {
		return config{}, err
	}
	if c.NewIDFloor, err = envInt("NEW_ID_FLOOR", 8_000_000_000); err != nil {
		return config{}, err
	}
	if c.FlushEvery, err = envDur("FLUSH_EVERY", 5*time.Minute); err != nil {
		return config{}, err
	}
	if c.HourlyTick, err = envDur("HOURLY_EVERY", time.Hour); err != nil {
		return config{}, err
	}
	return c, nil
}

// botID is the numeric id in front of the token's colon.
func (c config) botID() (int64, error) {
	id, _, _ := strings.Cut(c.BotToken, ":")
	n, err := strconv.ParseInt(id, 10, 64)
	if err != nil || n <= 0 {
		return 0, errors.New("config: BOT_TOKEN does not start with a numeric bot id")
	}
	return n, nil
}

func hostname() string {
	h, err := os.Hostname()
	if err != nil || h == "" {
		return "groupwatchd-1"
	}
	return h
}

func envOr(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func envInt(key string, fallback int64) (int64, error) {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return fallback, nil
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil || n <= 0 {
		return 0, fmt.Errorf("config: %s must be a positive integer", key)
	}
	return n, nil
}

func envDur(key string, fallback time.Duration) (time.Duration, error) {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return fallback, nil
	}
	d, err := time.ParseDuration(v)
	if err != nil || d <= 0 {
		return 0, fmt.Errorf("config: %s must be a positive duration like 5m", key)
	}
	return d, nil
}

func parseLevel(s string) (slog.Level, error) {
	var l slog.Level
	if err := l.UnmarshalText([]byte(s)); err != nil {
		return 0, fmt.Errorf("config: LOG_LEVEL %q is not debug, info, warn or error", s)
	}
	return l, nil
}
