package main

import (
	"encoding/hex"
	"errors"
	"strconv"
	"strings"
)

// config is what nilopsd reads from the environment. The bus credential is
// read by natsx (NATS_NKEY_SEED, NATS_INBOX_PREFIX).
type config struct {
	dsn, natsURL, health string
	// key is this service's derived key. The master secret is never given to
	// nilopsd.
	key    string
	owners []int64
}

func loadConfig(get func(string) string) (config, error) {
	c := config{dsn: strings.TrimSpace(get("NILOPS_DSN")), natsURL: strings.TrimSpace(get("NATS_URL")),
		key: strings.TrimSpace(get("NILOPS_SERVICE_KEY")), health: strings.TrimSpace(get("HEALTH_ADDR"))}
	if c.health == "" {
		c.health = ":8102"
	}
	if c.dsn == "" || c.natsURL == "" {
		return c, errors.New("config: NILOPS_DSN and NATS_URL are required")
	}
	if b, err := hex.DecodeString(c.key); err != nil || len(b) != 32 {
		return c, errors.New("config: NILOPS_SERVICE_KEY must be the service's derived key, 64 hex characters")
	}
	for _, part := range strings.Split(get("OPS_OWNERS"), ",") {
		if part = strings.TrimSpace(part); part == "" {
			continue
		}
		id, err := strconv.ParseInt(part, 10, 64)
		if err != nil || id <= 0 {
			return c, errors.New("config: OPS_OWNERS must be Telegram ids separated by commas")
		}
		c.owners = append(c.owners, id)
	}
	return c, nil
}
