// Package versionpolicy is the one place that decides whether an instance may
// be moved to a release by its owner (agentmanager/UPGRADE-CHOICE.md R4–R8).
// It is a pure function of facts the store reads in one transaction, so the
// listing ("which versions can I pick") and the command ("change it") cannot
// disagree: both call Installable.
//
// Releases are ordered by release_key, the SQL function of migration 0032 (the
// one definition): X.Y.Z labels by their numbers, any other label by when it
// was built, ties by id. A fix 1.3.1 cut after 1.4.0 is older than 1.4.0.
// What a database can still be read by is a separate question (schema_blocked,
// same migration), which looks at both the label and the build order.
package versionpolicy

import (
	"slices"
	"strings"
	"time"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
)

// Version is a release as the policy sees it.
type Version struct {
	ID        string
	Name      string
	CreatedAt time.Time
	// Key is release_key of the release; without it only CreatedAt is known.
	Key []int64
}

// Zero reports whether v is the absent version.
func (v Version) Zero() bool { return v.ID == "" }

// Before reports whether a is the older release of the two.
func Before(a, b Version) bool {
	if c := slices.Compare(a.Key, b.Key); c != 0 {
		return c < 0
	}
	if !a.CreatedAt.Equal(b.CreatedAt) {
		return a.CreatedAt.Before(b.CreatedAt)
	}
	return a.ID < b.ID
}

// Facts is everything the decision depends on.
type Facts struct {
	Current Version
	Target  Version

	// Running is whether the instance is meant to be running and is a live
	// one (R8): not stopped (expired, suspended) and not removed.
	Running bool

	// InFlight is whether a change of this instance is running or queued.
	InFlight bool

	// ChangesLastDay counts the customer changes in the last 24 hours;
	// MaxChanges is the limit (R7). MaxChanges <= 0 means no limit.
	ChangesLastDay int
	MaxChanges     int

	// SecurityFloor is the product's security floor, zero when none (R4).
	SecurityFloor Version

	// SchemaBlocked says a migration on the instance's server left a database
	// the target cannot read (R5, schema_blocked).
	SchemaBlocked bool

	// Prepared says the target's image is on the instance's server and its
	// migration has run there (R6).
	Prepared bool
}

// Installable returns "" when the owner may move the instance to Target, and
// otherwise the reason, one of creator/v1's Reason* words. When several
// reasons hold, the one reported is the first of: this is the release it
// already runs; the instance is not running; a change is already in flight;
// the day's limit is used; the release is below the security floor; below the
// schema floor; not prepared on its server. The first three say "not now,
// whatever you pick", so they come before the reasons about the release.
func Installable(f Facts) string {
	switch {
	case f.Current.ID == f.Target.ID:
		return creatorv1.ReasonSameVersion
	case !f.Running:
		return creatorv1.ReasonInstanceNotRunning
	case f.InFlight:
		return creatorv1.ReasonChangeInProgress
	case f.MaxChanges > 0 && f.ChangesLastDay >= f.MaxChanges:
		return creatorv1.ReasonDailyLimit
	case !f.SecurityFloor.Zero() && Before(f.Target, f.SecurityFloor):
		return creatorv1.ReasonBelowSecurityFloor
	case f.SchemaBlocked:
		return creatorv1.ReasonBelowSchemaFloor
	case !f.Prepared:
		return creatorv1.ReasonNotPreparedOnServer
	}
	return ""
}

// Downgrade reports whether moving from current to target goes back.
func Downgrade(current, target Version) bool { return Before(target, current) }

// ChangeKey is the rollout key of a customer change: the same user, instance
// and caller key always name the same rollout, so a repeated click or a
// retried request is one change.
func ChangeKey(user, instance, key string) string {
	return "customer:" + strings.TrimSpace(user) + ":" + instance + ":" + key
}
