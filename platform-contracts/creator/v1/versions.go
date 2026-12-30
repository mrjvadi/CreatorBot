package creatorv1

import (
	"fmt"
	"strings"
	"time"
)

// This file adds customer-chosen versions to creator's API, additively
// (PC-01). The policy is agentmanager/UPGRADE-CHOICE.md: whoever bought a bot
// decides which release it runs (newer or older); the platform only forces a
// release that is marked security (a fleet rollout, SubjAdminRolloutStart).
//
// Metadata (PC-05) for both subjects:
//
//	kind: SubjInstanceVersions is a query; SubjInstanceVersionSet a command ·
//	      request/reply · version: v1
//	producer: the panel role and the creatorbot role (platform-nats roles);
//	          they ask on the customer's behalf and have authenticated the
//	          person; no product and no other bot holds either subject
//	consumer: creator
//	authorization: Caller HMAC (service id + key); User is the person, and
//	               creator answers only for an instance that person owns
//	               (ReasonNotOwner, code not_found: "not yours" and "does not
//	               exist" are one answer)
//	timeout: 5s. SubjInstanceVersionSet only records intent (a rollout of
//	         kind "customer" with one item) and answers at once with
//	         InFlight set; the runner does the work and the customer watches
//	         it by asking SubjInstanceVersions again.
//	retry: the query is safe. The command carries Key (derived by the caller
//	       from a form or button id); a repeat with the same Key (same user
//	       and instance) changes nothing more and answers the current state.
//	correlation: InstanceVersions.InFlight.Rollout / Last.Rollout, the same id
//	             SubjAdminRollout shows.
const (
	// SubjInstanceVersions — query. Everything a customer needs to choose a
	// release of one of their bots: what runs, a change in flight, the last
	// result, how many changes were used today, and every released version of
	// the product, newest first, each with whether it can be installed now and
	// if not why. InstanceRequest (User required) → InstanceVersions.
	SubjInstanceVersions = "svc.v1.creator.instance.versions"

	// SubjInstanceVersionSet — command. Moves the instance to the chosen
	// release, up or down. Refused with one of the Reason* words below when
	// the release is not installable (the same word SubjInstanceVersions
	// shows). SetInstanceVersion → InstanceVersions (with InFlight set).
	SubjInstanceVersionSet = "svc.v1.creator.instance.version.set"
)

// Reasons a release cannot be installed on an instance, as
// VersionOption.Reason and as errors/v1 Details["reason"] of a refused
// SubjInstanceVersionSet. A consumer treats an unknown reason as "not
// installable" with generic text.
const (
	// ReasonSameVersion — the instance already runs it.
	ReasonSameVersion = "same_version"

	// ReasonBelowSchemaFloor — a release that migrated the product's shared
	// database has declared it cannot be read by anything older than its
	// rollback floor (UPGRADE-CHOICE.md R5); this release is older.
	ReasonBelowSchemaFloor = "below_schema_floor"

	// ReasonNotPreparedOnServer — the release's image or database migration
	// is not ready on the server the bot lives on (R6). The operator
	// prepares it; the customer can only wait.
	ReasonNotPreparedOnServer = "not_prepared_on_server"

	// ReasonChangeInProgress — a change of this bot's release is already
	// running (R7).
	ReasonChangeInProgress = "change_in_progress"

	// ReasonDailyLimit — the bot already changed release the maximum number
	// of times in the last 24 hours (R7).
	ReasonDailyLimit = "daily_limit"

	// ReasonNotOwner — the instance does not exist or is not this user's.
	// Code not_found.
	ReasonNotOwner = "not_owner"

	// ReasonUnknownVersion — the version id is not a version of the
	// instance's product that this caller may see (a dev release is unknown
	// to everyone but a platform admin on their own bot). Code not_found.
	ReasonUnknownVersion = "unknown_version"

	// ReasonVersionWithdrawn — the release was withdrawn: it is broken and
	// nobody can choose it. Code failed_precondition.
	ReasonVersionWithdrawn = "version_withdrawn"
)

// (ReasonBelowSecurityFloor and ReasonInstanceNotRunning, in rollout.go, are
// the other two reasons.)

// VersionRef names a release.
type VersionRef struct {
	ID         string    `json:"id"`
	Version    string    `json:"version"` // release name, "1.4.0"
	Notes      string    `json:"notes,omitempty"`
	Security   bool      `json:"security,omitempty"`
	ReleasedAt time.Time `json:"released_at,omitempty"`

	// Fix marks a bug-fix release, installed automatically on older bots of
	// its X.Y line (never set on a security release).
	Fix bool `json:"fix,omitempty"`

	// State is dev (visible only to a platform admin on their own bot),
	// released, or withdrawn (WithdrawnReason says why: the bot runs it but
	// nobody can choose it, and its owner should move to another release).
	// "" means the sender did not say.
	State           VersionState `json:"state,omitempty"`
	WithdrawnReason string       `json:"withdrawn_reason,omitempty"`
}

// VersionChange is one change of release of one instance, as its owner sees
// it: a change they made (kind customer), or one the platform forced (a
// security fleet rollout).
type VersionChange struct {
	Rollout string      `json:"rollout"`
	Kind    RolloutKind `json:"kind"`
	From    VersionRef  `json:"from"`
	To      VersionRef  `json:"to"`

	// Downgrade is true when To is older than From.
	Downgrade bool `json:"downgrade,omitempty"`

	// State is the item's state; Phase the agent's live word while it runs;
	// Reason why it ended badly or was skipped. A state creator does not
	// know is "not finished" (pending).
	State  ItemState `json:"state"`
	Phase  string    `json:"phase,omitempty"`
	Reason string    `json:"reason,omitempty"`

	StartedAt  time.Time `json:"started_at"`
	FinishedAt time.Time `json:"finished_at,omitempty"`
}

// VersionOption is one released version of the product, as a choice.
type VersionOption struct {
	VersionRef

	IsCurrent bool `json:"is_current,omitempty"`
	IsLatest  bool `json:"is_latest,omitempty"`

	// Downgrade is true when this release is older than the one running.
	// The consumer shows the UPGRADE-CHOICE.md §4 warning before confirming.
	Downgrade bool `json:"downgrade,omitempty"`

	// Installable is whether SubjInstanceVersionSet would accept it right
	// now; when false, Reason says why (the Reason* words above).
	Installable bool   `json:"installable"`
	Reason      string `json:"reason,omitempty"`
}

// InstanceVersions is the answer to both subjects.
type InstanceVersions struct {
	Instance     string `json:"instance"`
	Product      string `json:"product"` // slug
	ProductTitle string `json:"product_title"`

	// Current is what runs now.
	Current VersionRef `json:"current"`

	// InFlight is the change being made, nil when none. Last is the most
	// recent change that ended (done, rolled back by the agent, failed, or
	// skipped), nil when the instance has none.
	InFlight *VersionChange `json:"in_flight,omitempty"`
	Last     *VersionChange `json:"last,omitempty"`

	// ChangesUsed is how many customer changes the instance had in the last
	// 24 hours; ChangesLimit the most it may have (VERSION_CHANGES_PER_DAY).
	ChangesUsed  int `json:"changes_used"`
	ChangesLimit int `json:"changes_limit"`

	// SecurityFloor is the release name of the oldest installable release
	// because of security ("" when none): everything older is refused.
	SecurityFloor string `json:"security_floor,omitempty"`

	// Versions are the product's released versions, newest first. For a
	// platform admin who owns the bot (InstanceRequest.PlatformAdmin) dev
	// versions are in the list too, State "dev". Withdrawn ones never are:
	// the withdrawn release a bot runs is Current (State withdrawn).
	Versions []VersionOption `json:"versions"`
}

// SetInstanceVersion asks to run a given release of one's bot.
type SetInstanceVersion struct {
	Caller   Caller `json:"caller"`
	User     string `json:"user"`
	Instance string `json:"instance"`

	// VersionID is VersionRef.ID of one of InstanceVersions.Versions.
	VersionID string `json:"version_id"`

	// Key makes the change idempotent (see the subject's metadata).
	Key string `json:"key"`

	// PlatformAdmin says the person is a platform admin; it counts only when
	// the caller is an operator service (the panel), and only for a bot that
	// person owns: it lets them install a dev release for testing.
	PlatformAdmin bool `json:"platform_admin,omitempty"`
}

// Validate checks the request's shape.
func (r SetInstanceVersion) Validate() error {
	if err := r.Caller.Validate(); err != nil {
		return err
	}
	switch {
	case !strings.HasPrefix(r.User, "user:"):
		return fmt.Errorf("creatorv1: user must be \"user:<telegram id>\"")
	case r.Instance == "" || r.VersionID == "":
		return fmt.Errorf("creatorv1: instance and version_id are required")
	case r.Key == "" || len(r.Key) > 200:
		return fmt.Errorf("creatorv1: key is required (at most 200 bytes)")
	}
	return nil
}
