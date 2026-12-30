// Package auth decides who may ask the ads service for things. It is
// creator's scheme, kept here on purpose: a verifier holds its own copy.
//
// The scheme is the wallet's: a service presents its id and an HMAC of that id
// under the platform's master secret. The ads service computes the same and compares
// in constant time. There is no key distribution: every central service holds
// the one secret and derives its own key at startup.
//
// Two things differ from the wallet. A rented product (`bot_<id>`) is never a
// caller here: products do not buy, renew or read the catalogue (product/v1,
// PC-08), so the prefix is refused outright rather than validated against the
// fleet. And the operator subjects (`svc.v1.creator.admin.*`) are open only to
// services named as operators — the hub, in practice — because "who is a
// platform admin" is a question about people, and creator answers questions
// about services.
package auth

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"strings"
)

// InstancePrefix marks a per-customer product instance. Refused here.
const InstancePrefix = "bot_"

// ComputeServiceKey derives the key a service must present.
func ComputeServiceKey(masterSecret, serviceID string) string {
	mac := hmac.New(sha256.New, []byte(masterSecret))
	mac.Write([]byte(serviceID))
	return hex.EncodeToString(mac.Sum(nil))
}

// Authorizer checks callers.
type Authorizer struct {
	masterSecret string
	operators    map[string]struct{}
}

// New builds an Authorizer. A missing secret makes it refuse everything, and
// the service still starts so the refusal is visible in its logs rather than
// as a crash loop.
func New(masterSecret string, operators ...string) *Authorizer {
	a := &Authorizer{masterSecret: masterSecret, operators: map[string]struct{}{}}
	for _, o := range operators {
		if o = strings.TrimSpace(o); o != "" {
			a.operators[o] = struct{}{}
		}
	}
	return a
}

// Configured reports whether a secret is present.
func (a *Authorizer) Configured() bool { return a.masterSecret != "" }

// Service reports whether serviceID, presenting serviceKey, is a central
// service.
func (a *Authorizer) Service(serviceID, serviceKey string) bool {
	if a.masterSecret == "" || serviceID == "" || serviceKey == "" {
		return false
	}
	if strings.ContainsAny(serviceID, " \t\n\r") || strings.HasPrefix(serviceID, InstancePrefix) {
		return false
	}
	expected := ComputeServiceKey(a.masterSecret, serviceID)
	return subtle.ConstantTimeCompare([]byte(expected), []byte(serviceKey)) == 1
}

// Operator reports whether the caller may use the operator subjects.
func (a *Authorizer) Operator(serviceID, serviceKey string) bool {
	if !a.Service(serviceID, serviceKey) {
		return false
	}
	_, ok := a.operators[serviceID]
	return ok
}

// Describe explains the configuration for a startup log, without the secret.
func (a *Authorizer) Describe() string {
	if a.masterSecret == "" {
		return "no master secret: every request will be refused"
	}
	ops := make([]string, 0, len(a.operators))
	for o := range a.operators {
		ops = append(ops, o)
	}
	if len(ops) == 0 {
		return "hmac service keys; no operators (admin subjects refuse everyone)"
	}
	return "hmac service keys; operators: " + strings.Join(ops, ", ")
}
