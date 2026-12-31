// Package auth decides which verified identities may move money.
//
// Authentication is the transport's job (LAW-SECCLOSE-01): natsx verifies
// the caller's own Ed25519 signature against the public key registry,
// refuses unsigned, forged, replayed and mis-claimed deliveries before any
// handler runs, and puts the verified signer in the request context. There
// is no shared master secret and no static service key, so compromising one
// bot cannot forge the panel or another service. This package is the
// authorization half: the trusted-service list, live-instance checks and
// (in debit.go) whose money each service may draw on. A context carrying a
// signer different from the claimed caller is always refused.
package auth

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/mrjvadi/platform-sdk-go/identity"
)

// InstanceValidator reports whether a per-customer bot instance is still
// live. A product container runs on a machine the platform does not fully
// control; a stopped, deleted or lapsed instance must stop being able to
// spend, and only creator knows that. Unknown means not live.
type InstanceValidator interface {
	IsLive(ctx context.Context, instanceID string) bool
}

// InstancePrefix marks a caller as a per-customer bot instance rather than
// a central platform service.
const InstancePrefix = "bot_"

// Authorizer validates the caller on every money-moving request.
type Authorizer struct {
	instances InstanceValidator
	// trusted, when non-empty, restricts central services to a known list.
	// The registry already limits callers to provisioned identities; the
	// list is the second gate for deployments that want one.
	trusted map[string]struct{}
}

// New builds an Authorizer. Identity provisioning is the transport's
// fail-closed gate: walletd does not start without its own key and the
// registry, so there is no unconfigured authorizer to refuse everything.
func New(instances InstanceValidator, trusted ...string) *Authorizer {
	a := &Authorizer{instances: instances}
	if len(trusted) > 0 {
		a.trusted = map[string]struct{}{}
		for _, s := range trusted {
			if s = strings.TrimSpace(s); s != "" {
				a.trusted[s] = struct{}{}
			}
		}
	}
	return a
}

// Authorize reports whether the verified caller may act on telegramID's
// account. The telegram id scopes nothing today (any authorised central
// service may act for any user, as the platform already works); it stays in
// the signature because that is where a future per-user rule belongs.
func (a *Authorizer) Authorize(ctx context.Context, serviceID string, telegramID int64) bool {
	if serviceID == "" || strings.ContainsAny(serviceID, " \t\n\r") {
		return false
	}
	if !identity.Matches(ctx, serviceID) {
		return false
	}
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

// Describe explains the authorizer for a startup log.
func (a *Authorizer) Describe() string {
	scope := "any provisioned service identity"
	if a.trusted != nil {
		names := make([]string, 0, len(a.trusted))
		for s := range a.trusted {
			names = append(names, s)
		}
		sort.Strings(names)
		scope = fmt.Sprintf("%d listed service(s): %s", len(names), strings.Join(names, ", "))
	}
	instances := "per-customer bots REFUSED (no instance validator)"
	if a.instances != nil {
		instances = "per-customer bots checked against creator"
	}
	return fmt.Sprintf("signed per-service identity; authorizing %s; %s", scope, instances)
}
