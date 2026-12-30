package agentv1

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/url"
)

// Egress says how an instance reaches the outside world. Restricted puts it on
// the agent's restricted network, which has no route out: everything outside
// the platform goes through the two proxies.
type Egress struct {
	Restricted bool `json:"restricted"`
	// ProxyURL carries the instance's credential and is a secret.
	ProxyURL         string `json:"proxy_url,omitempty"`
	TelegramProxyURL string `json:"telegram_proxy_url,omitempty"`
}

// Mark names an egress without its secrets: what an agent labels a container
// with and reports in heartbeats. A direct instance has none.
func (e *Egress) Mark() string {
	if e == nil || !e.Restricted {
		return ""
	}
	sum := sha256.Sum256([]byte(e.ProxyURL + "\n" + e.TelegramProxyURL))
	return "restricted:" + hex.EncodeToString(sum[:8])
}

func (e *Egress) validate() error {
	if e == nil || !e.Restricted {
		return nil
	}
	for _, raw := range []string{e.ProxyURL, e.TelegramProxyURL} {
		if u, err := url.Parse(raw); err != nil || u.Scheme != "http" || u.Host == "" {
			return fmt.Errorf("agentv1: a restricted instance needs both proxy addresses")
		}
	}
	return nil
}
