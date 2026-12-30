package main

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/mrjvadi/aigate/internal/upstream"
)

// config is everything aigated reads from the environment. Secrets are held in
// it and never logged.
type config struct {
	DSN        string
	NATSURL    string
	HMACSecret string
	Upstreams  []upstream.Endpoint
	Revenue    string
	HoldStep   int64
	HoldAge    time.Duration
	HealthAddr string
	Instance   string
	LogLevel   slog.Level
}

const (
	defaultHoldStep = 100_000_000 // 0.1 TON
	maxHoldAge      = 24 * time.Hour
)

func loadConfig() (config, error) {
	c := config{
		DSN:        os.Getenv("AIGATE_DSN"),
		NATSURL:    envOr("NATS_URL", "nats://127.0.0.1:4222"),
		Revenue:    envOr("REVENUE_ACCOUNT", "system:revenue"),
		HealthAddr: envOr("HEALTH_ADDR", ":8094"),
		Instance:   envOr("INSTANCE_ID", "aigate-1"),
	}
	if c.DSN == "" {
		return config{}, fmt.Errorf("config: AIGATE_DSN is required")
	}
	if !strings.HasPrefix(c.Revenue, "system:") || c.Revenue == "system:" {
		return config{}, fmt.Errorf("config: REVENUE_ACCOUNT must be system:<name>")
	}
	var err error
	if c.HMACSecret, err = secret("SERVICE_HMAC_SECRET"); err != nil {
		return config{}, err
	}
	if c.Upstreams, err = upstreams(os.Getenv("AIGATE_UPSTREAMS_FILE")); err != nil {
		return config{}, err
	}
	return c, c.limits()
}

func (c *config) limits() error {
	var err error
	if c.HoldStep, err = strconv.ParseInt(envOr("AIGATE_HOLD_STEP_NANO", strconv.Itoa(defaultHoldStep)), 10, 64); err != nil || c.HoldStep <= 0 {
		return fmt.Errorf("config: AIGATE_HOLD_STEP_NANO must be a positive number of nano-TON")
	}
	if c.HoldAge, err = time.ParseDuration(envOr("AIGATE_HOLD_MAX_AGE", "1h")); err != nil || c.HoldAge <= 0 || c.HoldAge > maxHoldAge {
		return fmt.Errorf("config: AIGATE_HOLD_MAX_AGE must be a duration up to %s", maxHoldAge)
	}
	if err := c.LogLevel.UnmarshalText([]byte(envOr("LOG_LEVEL", "info"))); err != nil {
		return fmt.Errorf("config: LOG_LEVEL is not a level")
	}
	return nil
}

// secret reads NAME, or the file named by NAME_FILE.
func secret(name string) (string, error) {
	if v := strings.TrimSpace(os.Getenv(name)); v != "" {
		return v, nil
	}
	if path := os.Getenv(name + "_FILE"); path != "" {
		b, err := os.ReadFile(path) //nolint:gosec // path comes from the operator's own environment
		if err != nil {
			return "", fmt.Errorf("config: %s_FILE is not readable", name)
		}
		if v := strings.TrimSpace(string(b)); v != "" {
			return v, nil
		}
	}
	return "", fmt.Errorf("config: %s (or %s_FILE) is required", name, name)
}

// upstreams reads the providers and their keys from a file only its owner can
// read. Errors never quote the file.
func upstreams(path string) ([]upstream.Endpoint, error) {
	if path == "" {
		return nil, fmt.Errorf("config: AIGATE_UPSTREAMS_FILE is required")
	}
	info, err := os.Stat(path)
	if err != nil {
		return nil, fmt.Errorf("config: AIGATE_UPSTREAMS_FILE is not readable")
	}
	if info.Mode().Perm()&0o077 != 0 {
		return nil, fmt.Errorf("config: AIGATE_UPSTREAMS_FILE must be mode 0600")
	}
	raw, err := os.ReadFile(path) //nolint:gosec // path comes from the operator's own environment
	if err != nil {
		return nil, fmt.Errorf("config: AIGATE_UPSTREAMS_FILE is not readable")
	}
	var list []upstream.Endpoint
	if err := json.Unmarshal(raw, &list); err != nil || len(list) == 0 {
		return nil, fmt.Errorf("config: AIGATE_UPSTREAMS_FILE must be a non-empty JSON array")
	}
	return list, checkUpstreams(list)
}

func checkUpstreams(list []upstream.Endpoint) error {
	seen := map[string]bool{}
	for _, e := range list {
		u, err := url.Parse(e.BaseURL)
		switch {
		case e.Name == "" || seen[e.Name]:
			return fmt.Errorf("config: every upstream needs its own name")
		case e.Kind != upstream.KindOpenRouter && e.Kind != upstream.KindCompatible:
			return fmt.Errorf("config: upstream %q: kind must be openrouter or compatible", e.Name)
		case err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil:
			return fmt.Errorf("config: upstream %q: base_url must be an http(s) URL without credentials", e.Name)
		case e.APIKey == "":
			return fmt.Errorf("config: upstream %q has no api_key", e.Name)
		}
		seen[e.Name] = true
	}
	return nil
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
