package panelv1

import (
	"fmt"
	"strings"
)

// Service keys: a customer writes {{currency.bitcoin}} in a bot's text and the
// bot asks the panel for the current value. The panel is the only gateway to
// the baseProg services, so a bot never needs a credential for them.

const (
	// SubjKeysResolve — query. Values for service keys.
	// producer: any product · consumer: panel · timeout: 2s · retry: safe
	SubjKeysResolve = "svc.v1.panel.keys.resolve"

	// SubjQueue is the panel's queue group for its responders.
	SubjQueue = "panel"
)

// Limits on one resolve request.
const (
	MaxKeysPerRequest = 20
	MaxKeyLen         = 64
	// MaxValueRunes is the longest value the panel returns for one key.
	MaxValueRunes = 700
)

// ResolveRequest asks for the current value of several keys.
type ResolveRequest struct {
	Keys []string `json:"keys"`
}

// Validate checks the request is within limits. A key's grammar is not
// checked here: a malformed key is answered as unknown, not as an error.
func (r ResolveRequest) Validate() error {
	switch {
	case len(r.Keys) == 0:
		return fmt.Errorf("panelv1: no keys")
	case len(r.Keys) > MaxKeysPerRequest:
		return fmt.Errorf("panelv1: %d keys, at most %d", len(r.Keys), MaxKeysPerRequest)
	}
	for _, k := range r.Keys {
		if strings.TrimSpace(k) == "" || len(k) > MaxKeyLen {
			return fmt.Errorf("panelv1: key is empty or longer than %d", MaxKeyLen)
		}
	}
	return nil
}

// ResolveReply answers a ResolveRequest.
type ResolveReply struct {
	// Values maps a key to its text. Plain text, never markup.
	Values map[string]string `json:"values"`
	// Unavailable are keys that exist but whose value could not be fetched now.
	Unavailable []string `json:"unavailable,omitempty"`
	// Unknown are keys the panel does not have.
	Unknown []string `json:"unknown,omitempty"`
}
