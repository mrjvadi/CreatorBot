// Package auth decides who may command this agent.
//
// Authentication is the transport's job (LAW-SECCLOSE-01): natsx verifies
// the caller's own Ed25519 signature against the public key registry,
// refuses unsigned, forged, replayed and mis-claimed deliveries before any
// handler runs, and puts the verified signer in the request context. There
// is no shared master secret. This package is the authorization half:
// building and deleting containers is the business of the few named in the
// allowed set, and the two refusals stay distinct so a reply can say
// unauthenticated or permission_denied truthfully.
package auth

import (
	"context"
	"errors"
	"sort"
	"strings"

	"github.com/mrjvadi/platform-sdk-go/identity"
)

// InstancePrefix marks a per-customer product instance. It is never a
// caller: a rented bot has no business creating or deleting containers.
const InstancePrefix = "bot_"

// ErrUnauthenticated means the caller did not prove who it is.
var ErrUnauthenticated = errors.New("auth: caller not authenticated")

// ErrNotAllowed means the caller is who it says but may not command agents.
var ErrNotAllowed = errors.New("auth: caller not allowed")

// Authorizer checks callers against the allowed set.
type Authorizer struct {
	allowed map[string]struct{}
}

// New builds an Authorizer naming the allowed callers. With none, every
// command is refused as not allowed.
func New(allowedCallers ...string) *Authorizer {
	a := &Authorizer{allowed: map[string]struct{}{}}
	for _, c := range allowedCallers {
		if c = strings.TrimSpace(c); c != "" {
			a.allowed[c] = struct{}{}
		}
	}
	return a
}

// Authenticate reports whether the verified caller is a central service. It
// says nothing about what that service may do.
func (a *Authorizer) Authenticate(ctx context.Context, serviceID string) bool {
	if serviceID == "" || strings.ContainsAny(serviceID, " \t\n\r") ||
		strings.HasPrefix(serviceID, InstancePrefix) {
		return false
	}
	return identity.Matches(ctx, serviceID)
}

// Check authenticates first and only then consults the allowed set, so an
// unauthenticated caller can never learn which ids are allowed.
func (a *Authorizer) Check(ctx context.Context, serviceID string) error {
	if !a.Authenticate(ctx, serviceID) {
		return ErrUnauthenticated
	}
	if _, ok := a.allowed[serviceID]; !ok {
		return ErrNotAllowed
	}
	return nil
}

// Describe explains the configuration for a startup log.
func (a *Authorizer) Describe() string {
	names := make([]string, 0, len(a.allowed))
	for n := range a.allowed {
		names = append(names, n)
	}
	sort.Strings(names)
	if len(names) == 0 {
		return "signed per-service identity; no allowed callers (every command will be refused)"
	}
	return "signed per-service identity; allowed callers: " + strings.Join(names, ", ")
}
