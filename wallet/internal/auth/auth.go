// Package auth decides which services may move money.
//
// # Why this is the whole security boundary
//
// Every service on this platform shares one NATS username and password, and
// NATS here has no per-subject authorization (G-31). So the broker cannot tell
// botmanager from a compromised product container: anything that can reach NATS
// can publish to `pay.deduct`.
//
// botpay's own comment records how that played out. The responder used to check
// only that ServiceID was a string it recognised and never validated the key at
// all, which meant naming yourself "botmanager" was sufficient to mint or drain
// a balance. The HMAC below is what closed that hole, and until NATS gains real
// authorization it remains the only thing standing in the way.
//
// # Fail closed
//
// If the master secret is missing, every request is refused. The alternative —
// treating "no secret configured" as "no checking needed" — is how a silent
// misconfiguration reopens the original hole, and it is the same fail-open
// shape that made member-bot accept unauthenticated requests because
// LOCK_API_SECRET happened to be empty (G-32).
package auth

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"strings"
)

// ComputeServiceKey derives the key a service must present, from the shared
// master secret and its own name.
//
// Deterministic on purpose: each service computes its own key at startup from
// the secret it already holds, so there is no key distribution to get wrong and
// nothing to rotate but the one master secret.
func ComputeServiceKey(masterSecret, serviceID string) string {
	mac := hmac.New(sha256.New, []byte(masterSecret))
	mac.Write([]byte(serviceID))
	return hex.EncodeToString(mac.Sum(nil))
}

// InstanceValidator reports whether a per-customer bot instance is still live.
//
// Product containers authenticate as `bot_<id>`, and they run on machines the
// platform does not fully control. Their key alone is not enough: a container
// that was stopped, deleted or had its subscription lapse must stop being able
// to spend, and only creator knows that. An instance whose status cannot be
// determined is treated as not live.
type InstanceValidator interface {
	IsLive(ctx context.Context, instanceID string) bool
}

// InstancePrefix marks a caller as a per-customer bot instance rather than a
// central platform service.
const InstancePrefix = "bot_"

// Authorizer validates the caller on every money-moving request.
type Authorizer struct {
	masterSecret string
	instances    InstanceValidator

	// trusted, when non-empty, restricts central services to a known list.
	// It is optional: a valid HMAC already proves the caller holds the master
	// secret, and botpay learned the cost of a hard-coded allowlist when
	// forgetting to add "ads-bot" to a switch caused a real outage. The list
	// exists for deployments that want a second gate, not as the primary one.
	trusted map[string]struct{}
}

// New builds an Authorizer.
//
// A missing master secret is not an error here — the service must still start,
// so that an operator sees a running process refusing traffic with a clear
// reason rather than a crash loop. Every request is then refused.
func New(masterSecret string, instances InstanceValidator, trusted ...string) *Authorizer {
	a := &Authorizer{masterSecret: masterSecret, instances: instances}
	if len(trusted) > 0 {
		a.trusted = make(map[string]struct{}, len(trusted))
		for _, s := range trusted {
			if s != "" {
				a.trusted[s] = struct{}{}
			}
		}
	}
	return a
}

// Configured reports whether a master secret is present. A wallet that answers
// false is refusing everything, and should say so loudly at startup.
func (a *Authorizer) Configured() bool { return a.masterSecret != "" }

// Authorize reports whether serviceID, presenting serviceKey, may act on
// telegramID's account.
//
// The telegram id is accepted but not used to scope permission: any authorised
// central service may act for any user, which is how the platform already
// works. It is in the signature because that is the boundary where a future
// per-user rule would go, and moving it there later would touch every caller.
func (a *Authorizer) Authorize(ctx context.Context, serviceID, serviceKey string, telegramID int64) bool {
	if a.masterSecret == "" {
		return false
	}
	if serviceID == "" || serviceKey == "" {
		return false
	}
	if strings.ContainsAny(serviceID, " \t\n\r") {
		return false
	}

	expected := ComputeServiceKey(a.masterSecret, serviceID)
	// Constant time: a byte-by-byte comparison leaks how much of a guessed key
	// was right, which is enough to recover one over many attempts.
	if subtle.ConstantTimeCompare([]byte(expected), []byte(serviceKey)) != 1 {
		return false
	}

	// A per-customer bot must additionally still be live.
	if strings.HasPrefix(serviceID, InstancePrefix) {
		if a.instances == nil {
			return false
		}
		return a.instances.IsLive(ctx, serviceID)
	}

	if a.trusted != nil {
		_, ok := a.trusted[serviceID]
		return ok
	}
	return true
}

// Describe explains the authorizer's configuration for a startup log, without
// revealing the secret.
func (a *Authorizer) Describe() string {
	if a.masterSecret == "" {
		return "REFUSING ALL REQUESTS: no master secret configured"
	}
	scope := "any service holding the master secret"
	if a.trusted != nil {
		names := make([]string, 0, len(a.trusted))
		for s := range a.trusted {
			names = append(names, s)
		}
		scope = fmt.Sprintf("%d listed service(s)", len(names))
	}
	instances := "per-customer bots REFUSED (no instance validator)"
	if a.instances != nil {
		instances = "per-customer bots checked against creator"
	}
	return fmt.Sprintf("authorizing %s; %s", scope, instances)
}
