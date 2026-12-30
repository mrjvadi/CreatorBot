// Package auth decides who may command this agent.
//
// The scheme is creator's and the wallet's: a service presents its id and an
// HMAC of that id under the platform's master secret, and the agent computes
// the same and compares in constant time (DESIGN.md §10). There is one more
// gate than creator has. A valid key only proves the caller is some central
// service; building and deleting containers is the business of the few named
// in the allowed set, and the agent tells the two refusals apart so that its
// reply can say unauthenticated or permission_denied truthfully.
package auth

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"sort"
	"strings"
)

// InstancePrefix marks a per-customer product instance. It is never a caller:
// a rented bot has no business creating or deleting containers.
const InstancePrefix = "bot_"

// ErrUnauthenticated means the caller did not prove who it is.
var ErrUnauthenticated = errors.New("auth: caller not authenticated")

// ErrNotAllowed means the caller is who it says but may not command agents.
var ErrNotAllowed = errors.New("auth: caller not allowed")

// ComputeServiceKey derives the key a service must present.
func ComputeServiceKey(masterSecret, serviceID string) string {
	mac := hmac.New(sha256.New, []byte(masterSecret))
	mac.Write([]byte(serviceID))
	return hex.EncodeToString(mac.Sum(nil))
}

// Authorizer checks callers.
type Authorizer struct {
	masterSecret string
	allowed      map[string]struct{}
}

// New builds an Authorizer. A missing secret makes it refuse everything, and
// the service still starts so the refusal shows in its logs instead of as a
// crash loop (G-32).
func New(masterSecret string, allowedCallers ...string) *Authorizer {
	a := &Authorizer{masterSecret: masterSecret, allowed: map[string]struct{}{}}
	for _, c := range allowedCallers {
		if c = strings.TrimSpace(c); c != "" {
			a.allowed[c] = struct{}{}
		}
	}
	return a
}

// Configured reports whether a secret is present.
func (a *Authorizer) Configured() bool { return a.masterSecret != "" }

// Authenticate reports whether serviceID, presenting serviceKey, is a central
// service. It says nothing about what that service may do.
func (a *Authorizer) Authenticate(serviceID, serviceKey string) bool {
	if a.masterSecret == "" || serviceID == "" || serviceKey == "" {
		return false
	}
	if strings.ContainsAny(serviceID, " \t\n\r") || strings.HasPrefix(serviceID, InstancePrefix) {
		return false
	}
	expected := ComputeServiceKey(a.masterSecret, serviceID)
	return subtle.ConstantTimeCompare([]byte(expected), []byte(serviceKey)) == 1
}

// Check authenticates first and only then consults the allowed set, so that
// an unauthenticated caller can never learn which ids are allowed.
func (a *Authorizer) Check(serviceID, serviceKey string) error {
	if !a.Authenticate(serviceID, serviceKey) {
		return ErrUnauthenticated
	}
	if _, ok := a.allowed[serviceID]; !ok {
		return ErrNotAllowed
	}
	return nil
}

// Describe explains the configuration for a startup log, without the secret.
func (a *Authorizer) Describe() string {
	if a.masterSecret == "" {
		return "no master secret: every command will be refused"
	}
	names := make([]string, 0, len(a.allowed))
	for n := range a.allowed {
		names = append(names, n)
	}
	sort.Strings(names)
	if len(names) == 0 {
		return "hmac service keys; no allowed callers (every command will be refused)"
	}
	return "hmac service keys; allowed callers: " + strings.Join(names, ", ")
}
