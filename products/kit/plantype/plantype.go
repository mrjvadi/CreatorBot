// Package plantype is the one shared plan/panel-type check for every bot
// (LAW-BOTADMIN-01, owner 2026-12-31). No bot duplicates this logic:
// free plan -> mandatory-join lock setting is used/enforced;
// paid (not free) plan -> mandatory join is not used.
// The plan value comes only from the dynamic signed entitlement
// (entitlement.go, Resolver.Plan), never from env, panel input, callback
// data or a tenant-writable row. Unknown/unproven fails closed to free.
package plantype

import "strings"

type Type string

const (
	Free Type = "free"
	Paid Type = "paid"
)

// Parse normalises a plan/panel type coming from the platform entitlement.
// Anything not explicitly paid is treated as free (fail-closed for the lock).
func Parse(s string) Type {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "paid": // canonical entitlement value only; no guessed synonyms
		return Paid
	default:
		return Free
	}
}

func (t Type) IsFree() bool { return t != Paid }

// MandatoryJoinUsed reports whether the mandatory-join lock setting is
// used/enforced for this plan type.
func (t Type) MandatoryJoinUsed() bool { return t.IsFree() }

// Gate is the single decision every bot calls before showing/enforcing the
// mandatory-join wall or its admin setting.
func Gate(plan string) (mandatoryJoin bool) { return Parse(plan).MandatoryJoinUsed() }
