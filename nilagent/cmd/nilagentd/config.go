package main

import (
	"crypto/ed25519"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"

	"github.com/mrjvadi/products/kit/bottoken"
	"github.com/mrjvadi/products/kit/secretbox"
)

// config is everything nilagentd reads from the environment. None of the
// secrets is logged.
type config struct {
	token, llmKey                  string
	museToken, museEditor          string
	baseprogURL, baseprogKey       string
	llmBase, model                 string
	searxURL, browserURL, telegram string
	dsn                            string
	cdnURL, cdnUpload, tempDir     string
	sealKey                        string
	tokenKey                       string // opens the token saved in the panel
	proxyAddr, adminAddr, health   string
	key                            ed25519.PublicKey
	admins                         []int64
	// Management of the platform (SPEC-4): off without owners and a bus
	// address. The bus seed is read by natsx; it is here to be kept out of
	// every message.
	owners                      []int64
	opsURL, panelURL, busSecret string
}

// secret is NAME, or the content of the file NAME_FILE.
func secret(get func(string) string, read func(string) ([]byte, error), name string) (string, error) {
	if file := get(name + "_FILE"); file != "" {
		b, err := read(file)
		if err != nil {
			return "", fmt.Errorf("config: %s_FILE cannot be read", name)
		}
		return strings.TrimSpace(string(b)), nil
	}
	return strings.TrimSpace(get(name)), nil
}

func loadConfig(get func(string) string, read func(string) ([]byte, error)) (config, error) {
	or := func(name, fallback string) string {
		if v := strings.TrimSpace(get(name)); v != "" {
			return v
		}
		return fallback
	}
	c := config{
		llmBase: or("LLM_BASE_URL", "http://9router:20128/v1"), model: or("LLM_MODEL", "aiFree"),
		searxURL: or("SEARX_URL", ""), browserURL: or("BROWSER_URL", ""), telegram: or("TELEGRAM_API_BASE", ""),
		baseprogURL: or("BASEPROG_URL", ""), dsn: or("DATABASE_URL", ""), proxyAddr: or("PROXY_ADDR", ":3128"),
		adminAddr: or("ADMIN_ADDR", ":8101"), health: or("HEALTH_ADDR", ":8100"),
		cdnURL: or("CDN_URL", ""), cdnUpload: or("CDN_UPLOAD_URL", ""), tempDir: or("TEMP_DIR", "/var/tmp/nil"),
		opsURL: or("OPS_NATS_URL", ""), panelURL: or("PANEL_URL", ""), busSecret: or("NATS_NKEY_SEED", ""),
	}
	var err error
	if c.token, err = secret(get, read, "AGENT_BOT_TOKEN"); err != nil {
		return c, err
	}
	c.tokenKey = strings.TrimSpace(get(bottoken.KeyEnv))
	if c.llmKey, err = secret(get, read, "LLM_API_KEY"); err != nil {
		return c, err
	}
	if c.museToken, err = secret(get, read, "NIL_MUSE_TOKEN"); err != nil {
		return c, err
	}
	if c.museEditor, err = secret(get, read, "NIL_MUSE_EDITOR"); err != nil {
		return c, err
	}
	if c.baseprogKey, err = secret(get, read, "BASEPROG_API_KEY"); err != nil {
		return c, err
	}
	if c.sealKey, err = secret(get, read, "SEAL_KEY"); err != nil {
		return c, err
	}
	if _, err = sealBox(c.sealKey); err != nil {
		return c, errors.New("config: SEAL_KEY must be 64 hex characters")
	}
	for name, v := range map[string]string{"AGENT_BOT_TOKEN": c.token, "DATABASE_URL": c.dsn} {
		if v == "" {
			return c, fmt.Errorf("config: %s is required", name)
		}
	}
	key, err := hex.DecodeString(strings.TrimSpace(get("PLATFORM_PUBLIC_KEY")))
	if err != nil || len(key) != ed25519.PublicKeySize {
		return c, errors.New("config: PLATFORM_PUBLIC_KEY must be the platform's hex Ed25519 public key")
	}
	c.key = key
	c.admins, err = parseAdmins(get("PLATFORM_ADMINS"))
	if err != nil {
		return c, err
	}
	c.owners, err = parseIDs("OPS_OWNERS", get("OPS_OWNERS"))
	return c, err
}

func parseIDs(name, list string) ([]int64, error) {
	var out []int64
	for _, part := range strings.Split(list, ",") {
		if part = strings.TrimSpace(part); part == "" {
			continue
		}
		id, err := strconv.ParseInt(part, 10, 64)
		if err != nil || id <= 0 {
			return nil, fmt.Errorf("config: %s must be Telegram ids separated by commas", name)
		}
		out = append(out, id)
	}
	return out, nil
}

func parseAdmins(list string) ([]int64, error) {
	out, err := parseIDs("PLATFORM_ADMINS", list)
	if err == nil && len(out) == 0 {
		return nil, errors.New("config: PLATFORM_ADMINS is required")
	}
	return out, err
}

// secrets are what must never leave in a message.
func (c config) secrets() []string {
	out := []string{c.token, c.llmKey, c.museToken, c.museEditor, c.baseprogKey, c.dsn, c.sealKey, c.tokenKey, c.busSecret}
	if u, err := url.Parse(c.dsn); err == nil && u.User != nil {
		password, _ := u.User.Password()
		out = append(out, password)
	}
	return out
}

func environment() (config, error) { return loadConfig(os.Getenv, os.ReadFile) }

// sealBox seals the providers' keys; without a key none can be stored.
func sealBox(key string) (*secretbox.Box, error) {
	if key == "" {
		return &secretbox.Box{}, nil
	}
	return secretbox.New(key)
}
