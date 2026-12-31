// Package auth decides who may ask creator for things.
//
// Authentication is the transport's job (LAW-SECCLOSE-01): natsx verifies
// the caller's own Ed25519 signature against the public key registry, refuses
// unsigned, forged, replayed and mis-claimed deliveries before any handler
// runs, and puts the verified signer in the request context. There is no
// shared master secret and no static service key. This package is the
// authorization half: which verified identities may use which subjects. A
// context carrying a signer different from the claimed caller is always
// refused; a context with no signer did not arrive over the bus (trusted
// in-process code or a unit test) and only the subject lists below decide.
package auth

import (
	"context"
	"sort"
	"strings"

	"github.com/mrjvadi/platform-sdk-go/identity"
)

// InstancePrefix marks a per-customer product instance. Refused here: a
// rented bot is never a management caller.
const InstancePrefix = "bot_"

func central(ctx context.Context, serviceID string) bool {
	if serviceID == "" || strings.ContainsAny(serviceID, " \t\n\r") ||
		strings.HasPrefix(serviceID, InstancePrefix) {
		return false
	}
	return identity.Matches(ctx, serviceID)
}

func nameSet(ids []string) map[string]struct{} {
	out := map[string]struct{}{}
	for _, id := range ids {
		if id = strings.TrimSpace(id); id != "" {
			out[id] = struct{}{}
		}
	}
	return out
}

func names(set map[string]struct{}) string {
	out := make([]string, 0, len(set))
	for id := range set {
		out = append(out, id)
	}
	sort.Strings(out)
	return strings.Join(out, ", ")
}

// Authorizer checks callers against the operator and edge lists.
type Authorizer struct {
	operators map[string]struct{}
	edges     map[string]struct{}
}

// New builds an Authorizer naming the operator services (the hub, in
// practice). With no operators the admin subjects refuse everyone.
func New(operators ...string) *Authorizer {
	return &Authorizer{operators: nameSet(operators), edges: map[string]struct{}{}}
}

// WithEdge names the services allowed on svc.v1.creator.edge.*: the edge, and
// nothing else. It is a separate list from the operators on purpose: an
// operator console must not be able to ask which hosts get certificates, and
// the edge must not be able to read the admin dashboard.
func (a *Authorizer) WithEdge(ids ...string) *Authorizer {
	a.edges = nameSet(ids)
	return a
}

// Service reports whether the verified caller is a central service.
func (a *Authorizer) Service(ctx context.Context, serviceID string) bool {
	return central(ctx, serviceID)
}

// Operator reports whether the caller may use the operator subjects.
func (a *Authorizer) Operator(ctx context.Context, serviceID string) bool {
	if !a.Service(ctx, serviceID) {
		return false
	}
	_, ok := a.operators[serviceID]
	return ok
}

// Edge reports whether the caller may use the edge subjects.
func (a *Authorizer) Edge(ctx context.Context, serviceID string) bool {
	if !a.Service(ctx, serviceID) {
		return false
	}
	_, ok := a.edges[serviceID]
	return ok
}

// Describe explains the configuration for a startup log.
func (a *Authorizer) Describe() string {
	out := "signed per-service identity; no operators (admin subjects refuse everyone)"
	if len(a.operators) > 0 {
		out = "signed per-service identity; operators: " + names(a.operators)
	}
	if len(a.edges) > 0 {
		out += "; edge: " + names(a.edges)
	}
	return out
}
