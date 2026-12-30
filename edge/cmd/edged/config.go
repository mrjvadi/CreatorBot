package main

import (
	"fmt"
	"log/slog"
	"os"
	"strconv"
	"strings"

	"github.com/mrjvadi/edge/internal/outproxy"
)

// Values of TLS_MODE.
const (
	tlsDirect = "direct"
	tlsTunnel = "tunnel"
)

// config is everything edged reads from the environment (G-60). The HMAC
// secret and the Cloudflare token are in it and are never logged.
type config struct {
	NATSURL    string
	Secret     string
	ServiceID  string
	CertDir    string
	ACMEMode   string // production | staging | local
	ACMEEmail  string
	ACMECA     string
	BotsDomain string
	CFToken    string

	// TLSMode is who terminates TLS: edged itself (direct) or edge servers
	// reached through tunnels (tunnel), in which case edged opens no public port.
	// Which edges there are, and the bots domain, then come from creator.
	TLSMode string

	HTTPAddr   string
	HTTPSAddr  string
	HealthAddr string
	// OutgoingAddr, when set, is the proxy instances on the restricted network
	// reach customers' panels through; OutgoingKey checks their passwords.
	// RestrictedSubnet is that network's: the other ports refuse it.
	OutgoingAddr     string
	OutgoingKey      string
	OutgoingHere     *outproxy.Here // panels standing on this server
	RestrictedSubnet string
	MaxBody          int64
	Instance         string
	LogLevel         slog.Level
}

func loadConfig() (config, error) {
	c := config{
		NATSURL:    envOr("NATS_URL", "nats://127.0.0.1:4222"),
		Secret:     os.Getenv("SERVICE_HMAC_SECRET"),
		ServiceID:  envOr("SERVICE_ID", "edge"),
		CertDir:    strings.TrimSpace(os.Getenv("CERT_DIR")),
		ACMEMode:   strings.ToLower(envOr("ACME_MODE", "production")),
		ACMEEmail:  strings.TrimSpace(os.Getenv("ACME_EMAIL")),
		ACMECA:     strings.TrimSpace(os.Getenv("ACME_CA")),
		BotsDomain: strings.ToLower(strings.Trim(strings.TrimSpace(os.Getenv("BOTS_DOMAIN")), ".")),
		CFToken:    os.Getenv("CLOUDFLARE_API_TOKEN"),
		TLSMode:    strings.ToLower(envOr("TLS_MODE", tlsDirect)),
		HTTPAddr:   envOr("HTTP_ADDR", ":80"),
		HTTPSAddr:  envOr("HTTPS_ADDR", ":443"),
		HealthAddr: envOr("HEALTH_ADDR", ":8092"),
		Instance:   os.Getenv("INSTANCE_ID"),

		OutgoingAddr:     os.Getenv("OUTGOING_ADDR"),
		OutgoingKey:      os.Getenv("OUTGOING_KEY"),
		RestrictedSubnet: os.Getenv("RESTRICTED_SUBNET"),
	}
	if c.OutgoingAddr != "" && (len(c.OutgoingKey) < 32 || c.TLSMode != tlsTunnel) {
		return config{}, fmt.Errorf("config: OUTGOING_ADDR needs TLS_MODE=tunnel and an OUTGOING_KEY of at least 32 characters")
	}
	switch c.TLSMode {
	case tlsDirect:
		if err := c.checkCertificates(); err != nil {
			return config{}, err
		}
	case tlsTunnel:
		if c.CertDir == "" {
			return config{}, fmt.Errorf("config: CERT_DIR is required (the tunnel key and the edges' certificates)")
		}
	default:
		return config{}, fmt.Errorf("config: TLS_MODE must be direct or tunnel")
	}
	var err error
	if c.OutgoingHere, err = outproxy.ParseHere(os.Getenv("OUTGOING_HERE")); err != nil {
		return config{}, fmt.Errorf("config: OUTGOING_HERE: %w", err)
	}
	if c.MaxBody, err = envPositive("MAX_BODY_BYTES", 10<<20); err != nil {
		return config{}, err
	}
	if c.LogLevel, err = parseLevel(envOr("LOG_LEVEL", "info")); err != nil {
		return config{}, err
	}
	if c.Instance == "" {
		h, _ := os.Hostname()
		c.Instance = h
	}
	return c, nil
}

// checkCertificates is what edged needs when it obtains certificates itself.
func (c config) checkCertificates() error {
	if c.CertDir == "" {
		return fmt.Errorf("config: CERT_DIR is required (persistent storage for certificates)")
	}
	switch c.ACMEMode {
	case "production":
		if c.ACMEEmail == "" {
			return fmt.Errorf("config: ACME_EMAIL is required when ACME_MODE=production")
		}
	case "staging", "local":
	default:
		return fmt.Errorf("config: ACME_MODE must be production, staging or local")
	}
	if c.BotsDomain != "" && (c.ACMEMode == "production" || c.ACMEMode == "staging") && c.CFToken == "" {
		return fmt.Errorf("config: CLOUDFLARE_API_TOKEN is required with BOTS_DOMAIN (wildcard needs DNS-01)")
	}
	return nil
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func envPositive(key string, fallback int64) (int64, error) {
	v := os.Getenv(key)
	if v == "" {
		return fallback, nil
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil || n <= 0 {
		return 0, fmt.Errorf("config: %s must be a positive integer", key)
	}
	return n, nil
}

func parseLevel(s string) (slog.Level, error) {
	var l slog.Level
	if err := l.UnmarshalText([]byte(s)); err != nil {
		return 0, fmt.Errorf("config: LOG_LEVEL must be debug, info, warn or error")
	}
	return l, nil
}
