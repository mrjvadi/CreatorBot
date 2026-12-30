package creatorv1

import (
	"fmt"
	"strings"
	"time"
)

// This file adds version upgrades to creator's API, additively (PC-01):
// operator-facing subjects to roll a new release of a product out to its
// running instances in batches, to upgrade or roll back one instance, and to
// see which release every instance runs. Design, state machines and failure
// analysis: agentmanager/UPGRADE.md §5.
//
// Metadata (PC-05) for every subject below unless a subject says otherwise:
//
//	kind: command (start/pause/resume/abort/upgrade/rollback/prepare) or
//	      query (versions, rollouts, rollout) · request/reply · version: v1
//	producer: the panel role, and no other (platform-nats roles; a Telegram
//	          bot holds none of these, TestNoBotRoleHoldsAnyAdminSubject)
//	consumer: creator
//	authorization: Caller HMAC (service id + key), and the panel has
//	               authenticated an operator before asking; By is that
//	               operator's id, recorded on the rollout
//	timeout: 5s. Every command only records intent and returns the rollout;
//	         the work is done by creator's rollout runner afterwards and is
//	         observed with SubjAdminRollout / SubjAdminVersions.
//	retry: queries are safe. Commands that create something carry a Key and
//	       a repeat with the same Key returns what the first created.
//	       pause/resume/abort are idempotent by state (pausing a paused
//	       rollout answers it unchanged).
//	correlation: the rollout id; each item's agent key is derived from it
//	             ("up:<item id>"; re-sends of the same item reuse the key and the agent answers Duplicate, a retry after a rollback is a new item, hence a new key).
const (
	// SubjAdminVersions — query. Every product's releases and how many
	// instances run each. VersionsRequest → ProductVersionsList.
	SubjAdminVersions = "svc.v1.creator.admin.versions"

	// SubjAdminVersionPrepare — command. Runs the version's schema migration
	// (agent/v1 CmdJob) on the servers that will host it, so that releasing
	// or rolling it out never waits for it. Idempotent (a migration that has
	// run is a no-op). PrepareVersion → VersionPrep.
	SubjAdminVersionPrepare = "svc.v1.creator.admin.version.prepare"

	// SubjAdminRollouts — query. Rollouts, newest first. RolloutsRequest →
	// RolloutList.
	SubjAdminRollouts = "svc.v1.creator.admin.rollouts"

	// SubjAdminRollout — query. One rollout with a page of its items and
	// their live state. RolloutRequest → RolloutDetail.
	SubjAdminRollout = "svc.v1.creator.admin.rollout"

	// SubjAdminRolloutStart — command. Snapshots the matching instances as
	// pending items and starts upgrading them in batches. Only for a
	// security release (ReasonNotSecurity), and only instances running an
	// OLDER release are taken. Refused while the product has an unfinished
	// rollout (ReasonRolloutActive). StartRollout → Rollout.
	SubjAdminRolloutStart = "svc.v1.creator.admin.rollout.start"

	// SubjAdminRolloutPause — command. No new item starts; items already
	// upgrading finish. RolloutAction → Rollout.
	SubjAdminRolloutPause = "svc.v1.creator.admin.rollout.pause"

	// SubjAdminRolloutResume — command. Continues a paused rollout (also one
	// paused by a failure: the operator has looked). RolloutAction → Rollout.
	SubjAdminRolloutResume = "svc.v1.creator.admin.rollout.resume"

	// SubjAdminRolloutAbort — command. Final. Pending items become skipped;
	// items already upgrading finish (an upgrade in flight on a server is
	// never cut short). RolloutAction → Rollout.
	SubjAdminRolloutAbort = "svc.v1.creator.admin.rollout.abort"

	// SubjAdminInstanceUpgrade — command. Upgrades one instance to a release
	// of its product (a rollout of kind "single"; allowed alongside a fleet
	// rollout). Also how an operator retries a failed item.
	// UpgradeInstance → Rollout.
	SubjAdminInstanceUpgrade = "svc.v1.creator.admin.instance.upgrade"

	// SubjAdminInstanceRollback — command. Returns one instance to the
	// release it ran before its last successful upgrade (kind "rollback").
	// RollbackInstance → Rollout.
	SubjAdminInstanceRollback = "svc.v1.creator.admin.instance.rollback"
)

// ── vocabulary ─────────────────────────────────────────────────────────────

// RolloutKind says where a rollout came from.
type RolloutKind string

const (
	// RolloutFleet — started by an operator for many instances.
	RolloutFleet RolloutKind = "fleet"
	// RolloutSingle — one instance, started by an operator.
	RolloutSingle RolloutKind = "single"
	// RolloutRenewal — historical. Renewals used to enqueue an upgrade; since
	// UPGRADE-CHOICE.md R3 a renewal never changes the version, so nothing
	// creates this kind any more. Rows made earlier still exist and run.
	RolloutRenewal RolloutKind = "renewal"
	// RolloutCustomer — one instance, changed (up or down) by its owner
	// (SubjInstanceVersionSet). CreatedBy is the owner, "user:<id>".
	RolloutCustomer RolloutKind = "customer"
	// RolloutRollback — one instance returned to its previous release by an
	// operator.
	RolloutRollback RolloutKind = "rollback"
)

// RolloutState is where a rollout is. A consumer treats an unknown state as
// "not finished".
type RolloutState string

const (
	RolloutRunning   RolloutState = "running"
	RolloutPaused    RolloutState = "paused"
	RolloutCompleted RolloutState = "completed" // every item reached a final state, none failed or rolled back (skipped is fine)
	RolloutAborted   RolloutState = "aborted"   // an operator ended it
	RolloutStopped   RolloutState = "stopped"   // ended with at least one failed or rolled-back item and no one resumed it (single kinds end this way too)
)

// Finished reports whether the state is final.
func (s RolloutState) Finished() bool {
	return s == RolloutCompleted || s == RolloutAborted || s == RolloutStopped
}

// PauseCause says why a rollout is paused.
type PauseCause string

const (
	PausedByOperator PauseCause = "operator"
	// PausedByFailure — the failure policy: the first item that rolled back
	// or failed pauses the rollout (the only policy in this release).
	PausedByFailure PauseCause = "failure"
)

// ItemState is where one instance's upgrade is. A consumer treats an unknown
// state as pending.
type ItemState string

const (
	ItemPending    ItemState = "pending"
	ItemUpgrading  ItemState = "upgrading"
	ItemDone       ItemState = "done"
	ItemRolledBack ItemState = "rolled_back" // the new image failed its gate; the instance runs as before
	ItemFailed     ItemState = "failed"      // could not be upgraded and may be down (Reason says)
	ItemSkipped    ItemState = "skipped"     // not eligible when its turn came (Reason says)
)

// Final reports whether the state can no longer change.
func (s ItemState) Final() bool {
	return s == ItemDone || s == ItemRolledBack || s == ItemFailed || s == ItemSkipped
}

// Reasons an item reports in RolloutItem.Reason. Agent reasons (agent/v1
// UpgradeReason*) are passed through as they are; these are creator's own.
// A fixed vocabulary; a consumer treats an unknown one as opaque text.
const (
	// Skipped.
	ItemReasonAlreadyCurrent = "already_current" // the instance already runs the target
	ItemReasonNotRunning     = "not_running"     // desired state is stopped (suspended): never started by an upgrade
	ItemReasonRemoved        = "instance_removed"
	ItemReasonAborted        = "aborted"
	ItemReasonSuperseded     = "superseded" // another item moved it past this target meanwhile

	// Pending, and why it has not started (not a failure; it resumes by itself).
	ItemReasonWaitingServer    = "waiting_server"    // the instance's server has not sent a heartbeat lately
	ItemReasonWaitingImage     = "waiting_image"     // the target image is not on the server yet
	ItemReasonWaitingMigration = "waiting_migration" // the version's migrate job has not succeeded there yet

	// Failed.
	ItemReasonAgentSilent       = "agent_silent"       // no report about this key within the deadline
	ItemReasonServerUnreachable = "server_unreachable" // no responder on the instance's server
	ItemReasonImageMissing      = "image_not_on_server"
	ItemReasonMigrationFailed   = "migration_failed" // the version's migrate job failed on the instance's server
	ItemReasonRefused           = "refused"          // the agent refused the command (image_not_allowed, draining, ...)
)

// Stable error reasons (errors/v1 Details["reason"]) for the subjects above.
const (
	// ReasonRolloutActive — failed_precondition. The product already has a
	// rollout that is running or paused. Finish or abort it first.
	ReasonRolloutActive = "rollout_active"

	// ReasonNothingToUpgrade — failed_precondition. No instance matches the
	// filter, or every one already runs the target.
	ReasonNothingToUpgrade = "nothing_to_upgrade"

	// ReasonVersionNotReleased — failed_precondition. The target is a draft.
	ReasonVersionNotReleased = "version_not_released"

	// ReasonWrongProduct — invalid_argument. The target release belongs to
	// another product than the instance.
	ReasonWrongProduct = "wrong_product"

	// ReasonDowngradeRefused — failed_precondition. The target is older than
	// what runs and the request did not say AllowDowngrade.
	ReasonDowngradeRefused = "downgrade_refused"

	// ReasonRollbackFloor — failed_precondition. A release already migrated
	// the shared database past what the target can read (its
	// rollback_floor); going back would break the bot.
	ReasonRollbackFloor = "rollback_floor"

	// ReasonNoPreviousVersion — failed_precondition. Rollback of an instance
	// that was never upgraded.
	ReasonNoPreviousVersion = "no_previous_version"

	// ReasonInstanceUpgrading — failed_precondition. An upgrade of this
	// instance is in flight.
	ReasonInstanceUpgrading = "instance_upgrading"

	// ReasonInstanceNotRunning — failed_precondition. The instance is
	// suspended or removed; an upgrade would start it or has nothing to act
	// on.
	ReasonInstanceNotRunning = "instance_not_running"

	// ReasonRolloutFinished — failed_precondition. pause/resume/abort of a
	// rollout that has ended.
	ReasonRolloutFinished = "rollout_finished"

	// ReasonRolloutNotPaused — failed_precondition. resume of a rollout that
	// is not paused.
	ReasonRolloutNotPaused = "rollout_not_paused"

	// ReasonNotSecurity — failed_precondition. A fleet rollout was asked for
	// a release that is not marked security. Only the customer moves an
	// instance to an ordinary release (UPGRADE-CHOICE.md R4).
	ReasonNotSecurity = "not_security"

	// ReasonBelowSecurityFloor — failed_precondition. The target is older
	// than the product's security floor (the newest security release).
	ReasonBelowSecurityFloor = "below_security_floor"
)

// ── queries ────────────────────────────────────────────────────────────────

// VersionsRequest asks which releases exist and who runs them. Product is a
// slug, or empty for every product.
type VersionsRequest struct {
	Caller  Caller `json:"caller"`
	Product string `json:"product,omitempty"`
}

// ProductVersionsList is the answer.
type ProductVersionsList struct {
	Items []ProductVersions `json:"items"`
}

// ProductVersions is one product with its releases, newest first.
type ProductVersions struct {
	Product      string `json:"product"` // slug
	ProductTitle string `json:"product_title"`

	// Migrates is whether the product keeps a shared database whose schema
	// a release may change (a migrate job runs before it is rolled out).
	Migrates bool `json:"migrates"`

	Versions []VersionInfo `json:"versions"`

	// ActiveRollout is the id of the product's running or paused fleet
	// rollout, or "".
	ActiveRollout string `json:"active_rollout,omitempty"`

	// Behind is how many live instances run a release older than the newest
	// released one.
	Behind int `json:"behind"`

	// AutoFixes is whether released fixes are installed automatically. Lines
	// spreads the running bots over the product's X.Y lines.
	AutoFixes bool          `json:"auto_fixes"`
	Lines     []VersionLine `json:"lines"`

	// SecurityFloor is the release name of the product's security floor
	// ("" when no security release was ever published). Releases older than
	// it can be installed by nobody.
	SecurityFloor string `json:"security_floor,omitempty"`
}

// VersionInfo is one release of a product.
type VersionInfo struct {
	ID       string `json:"id"`
	Version  string `json:"version"`
	Released bool   `json:"released"`

	// Latest marks the newest released version.
	Latest bool `json:"latest"`

	// ArtifactRef is the pinned image; the operator needs it to put it on
	// every server and in ALLOWED_IMAGES.
	ArtifactRef string `json:"artifact_ref"`

	// RollbackFloor is the oldest release this one's schema still works
	// with, or "" when there is no limit.
	RollbackFloor string `json:"rollback_floor,omitempty"`

	CreatedAt time.Time `json:"created_at"`

	// Security marks a release that fixes a security problem: the only kind
	// an operator may roll out to the whole fleet, and releasing one moves
	// the product's security floor to it. Notes is the release note the
	// customer reads. ReleasedAt is when it was released (zero for a draft).
	Security   bool      `json:"security,omitempty"`
	Notes      string    `json:"notes,omitempty"`
	ReleasedAt time.Time `json:"released_at,omitempty"`

	// Kind is feature, fix or security; it can change until the release.
	// AutoInstall is how many running bots releasing this fix updates (or,
	// once released, still has to update).
	Kind        VersionKind `json:"kind,omitempty"`
	AutoInstall int         `json:"auto_install,omitempty"`

	// State is dev, released or withdrawn (Released is State == released).
	// IsFloor marks the product's security floor, which cannot be hidden.
	// Plans lists the plans that sell this release, CanDelete whether it was
	// never used and can be removed for real (DeleteBlock says what blocks
	// it otherwise: a short word such as "instances" or "plans").
	State           VersionState  `json:"state"`
	WithdrawnAt     time.Time     `json:"withdrawn_at,omitempty"`
	WithdrawnReason string        `json:"withdrawn_reason,omitempty"`
	WithdrawnBy     string        `json:"withdrawn_by,omitempty"`
	IsFloor         bool          `json:"is_floor,omitempty"`
	Plans           []VersionPlan `json:"plans"`
	CanDelete       bool          `json:"can_delete"`
	DeleteBlock     string        `json:"delete_block,omitempty"`

	// Instances is how many live (not removed) instances run it, and Running
	// how many of those are healthy right now.
	Instances int `json:"instances"`
	Running   int `json:"running"`

	// Servers say, per server that holds the image or hosts an instance of
	// it, whether the image is there and the migration has run.
	Servers []VersionServer `json:"servers,omitempty"`
}

// VersionServer is one server's readiness for a release.
type VersionServer struct {
	Server   string `json:"server"`
	HasImage bool   `json:"has_image"` // from the heartbeat's Images
	// Migration is "" (not needed or not asked), pending, running,
	// succeeded or failed.
	Migration string `json:"migration,omitempty"`
	Reason    string `json:"reason,omitempty"`
}

// PrepareVersion asks for a release's migration to run now on the servers
// that host instances of its product (and any server named).
type PrepareVersion struct {
	Caller  Caller `json:"caller"`
	Key     string `json:"key"`
	Product string `json:"product"` // slug
	Version string `json:"version"`
	// Servers narrows it; empty means every server that hosts an instance of
	// the product.
	Servers []string `json:"servers,omitempty"`
	By      string   `json:"by"`
}

// Validate checks the request.
func (r PrepareVersion) Validate() error {
	if err := r.Caller.Validate(); err != nil {
		return err
	}
	switch {
	case r.Key == "":
		return fmt.Errorf("creatorv1: key is required")
	case r.Product == "" || r.Version == "":
		return fmt.Errorf("creatorv1: product and version are required")
	case r.By == "":
		return fmt.Errorf("creatorv1: by is required")
	}
	return nil
}

// VersionPrep is where the preparation stands, per server.
type VersionPrep struct {
	Product string          `json:"product"`
	Version string          `json:"version"`
	Servers []VersionServer `json:"servers"`
}

// RolloutsRequest lists rollouts.
type RolloutsRequest struct {
	Caller  Caller       `json:"caller"`
	Product string       `json:"product,omitempty"` // slug
	State   RolloutState `json:"state,omitempty"`
	Kind    RolloutKind  `json:"kind,omitempty"`
	// Instance narrows to rollouts that have an item for this instance.
	Instance string `json:"instance,omitempty"`
	Limit    int    `json:"limit"`
	Offset   int    `json:"offset"`
}

// RolloutList is a page of rollouts.
type RolloutList struct {
	Items []Rollout `json:"items"`
	Total int       `json:"total"`
}

// RolloutRequest asks for one rollout and a page of its items.
type RolloutRequest struct {
	Caller  Caller `json:"caller"`
	Rollout string `json:"rollout"`
	// ItemState narrows the items; empty means all. Limit defaults to 100.
	ItemState ItemState `json:"item_state,omitempty"`
	Limit     int       `json:"limit,omitempty"`
	Offset    int       `json:"offset,omitempty"`
}

// RolloutDetail is a rollout with a page of its items.
type RolloutDetail struct {
	Rollout    Rollout       `json:"rollout"`
	Items      []RolloutItem `json:"items"`
	ItemsTotal int           `json:"items_total"`
}

// Rollout is one version rollout.
type Rollout struct {
	ID   string      `json:"id"`
	Kind RolloutKind `json:"kind"`

	Product      string `json:"product"` // slug
	ProductTitle string `json:"product_title"`

	// FromVersion is the filter ("" means any older release); ToVersion the
	// target. Both are release names ("1.4.0").
	FromVersion string `json:"from_version,omitempty"`
	ToVersion   string `json:"to_version"`

	BatchSize int `json:"batch_size"`

	State          RolloutState  `json:"state"`
	PausedBy       PauseCause    `json:"paused_by,omitempty"`
	PauseNote      string        `json:"pause_note,omitempty"` // for failure: "<instance>: <reason>"
	Counts         RolloutCounts `json:"counts"`
	AllowDowngrade bool          `json:"allow_downgrade,omitempty"`
	IncludeGrace   bool          `json:"include_grace"`

	CreatedBy  string    `json:"created_by"` // operator id, "user:<id>" for a customer change, or "renewal" (historical)
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
	FinishedAt time.Time `json:"finished_at,omitempty"`
}

// RolloutCounts is how many items are in each state.
type RolloutCounts struct {
	Total      int `json:"total"`
	Pending    int `json:"pending"`
	Upgrading  int `json:"upgrading"`
	Done       int `json:"done"`
	RolledBack int `json:"rolled_back"`
	Failed     int `json:"failed"`
	Skipped    int `json:"skipped"`
}

// RolloutItem is one instance in a rollout.
type RolloutItem struct {
	Instance string `json:"instance"`
	Title    string `json:"title"`
	Username string `json:"username"`
	Server   string `json:"server"`

	FromVersion string `json:"from_version"`
	ToVersion   string `json:"to_version"`

	State  ItemState `json:"state"`
	Reason string    `json:"reason,omitempty"`

	// Attempt counts the agent commands sent for this item (1 for the
	// first). Phase is the agent's live word while the item is upgrading
	// (agent/v1 UpgradePhase), "" otherwise.
	Attempt int    `json:"attempt"`
	Phase   string `json:"phase,omitempty"`

	StartedAt  time.Time `json:"started_at,omitempty"`
	FinishedAt time.Time `json:"finished_at,omitempty"`
}

// InstanceUpgrade is an instance's latest upgrade attempt, for its own view.
type InstanceUpgrade struct {
	Rollout string      `json:"rollout"`
	Kind    RolloutKind `json:"kind"`
	State   ItemState   `json:"state"`
	Target  string      `json:"target"` // release name
	Reason  string      `json:"reason,omitempty"`
	Phase   string      `json:"phase,omitempty"`
	At      time.Time   `json:"at"`
}

// ── commands ───────────────────────────────────────────────────────────────

// MaxRolloutBatch is the largest batch an operator may ask for.
const MaxRolloutBatch = 50

// StartRollout starts a fleet rollout of a product.
type StartRollout struct {
	Caller Caller `json:"caller"`

	// Key makes the start idempotent: a repeat returns the rollout the first
	// one created. The panel derives it from a form id.
	Key string `json:"key"`

	Product string `json:"product"` // slug

	// FromVersion limits the rollout to instances running exactly this
	// release; empty means every instance running an older one.
	FromVersion string `json:"from_version,omitempty"`
	ToVersion   string `json:"to_version"`

	// BatchSize is how many instances are upgraded at once; 0 means 1.
	BatchSize int `json:"batch_size,omitempty"`

	// IncludeGrace: instances whose subscription is in its grace period are
	// upgraded too when true. Instances that are suspended (desired stopped)
	// are never included: an upgrade starts a container, and nothing but
	// the operator's resume may start a suspended bot.
	IncludeGrace bool `json:"include_grace"`

	// AllowDowngrade is refused: a fleet rollout only moves instances UP
	// (UPGRADE-CHOICE.md R4). Kept on the wire for compatibility.
	AllowDowngrade bool `json:"allow_downgrade,omitempty"`

	By string `json:"by"`
}

// Validate checks the request's shape. Whether the versions exist and the
// product has no active rollout is creator's decision.
func (r StartRollout) Validate() error {
	if err := r.Caller.Validate(); err != nil {
		return err
	}
	switch {
	case r.Key == "":
		return fmt.Errorf("creatorv1: key is required")
	case r.Product == "" || r.ToVersion == "":
		return fmt.Errorf("creatorv1: product and to_version are required")
	case r.FromVersion != "" && r.FromVersion == r.ToVersion:
		return fmt.Errorf("creatorv1: from_version and to_version are the same release")
	case r.BatchSize < 0 || r.BatchSize > MaxRolloutBatch:
		return fmt.Errorf("creatorv1: batch_size must be 0..%d", MaxRolloutBatch)
	case strings.TrimSpace(r.By) == "":
		return fmt.Errorf("creatorv1: by is required")
	}
	return nil
}

// RolloutAction pauses, resumes or aborts a rollout.
type RolloutAction struct {
	Caller  Caller `json:"caller"`
	Rollout string `json:"rollout"`
	By      string `json:"by"`
	Note    string `json:"note,omitempty"`
}

// Validate checks the request.
func (r RolloutAction) Validate() error {
	if err := r.Caller.Validate(); err != nil {
		return err
	}
	switch {
	case r.Rollout == "":
		return fmt.Errorf("creatorv1: rollout is required")
	case strings.TrimSpace(r.By) == "":
		return fmt.Errorf("creatorv1: by is required")
	case len(r.Note) > 200:
		return fmt.Errorf("creatorv1: note is too long")
	}
	return nil
}

// UpgradeInstance upgrades one instance to a release.
type UpgradeInstance struct {
	Caller   Caller `json:"caller"`
	Key      string `json:"key"`
	Instance string `json:"instance"`

	// ToVersion is a release name of the instance's product.
	ToVersion string `json:"to_version"`

	// AllowDowngrade lets ToVersion be older than what runs.
	AllowDowngrade bool `json:"allow_downgrade,omitempty"`

	By string `json:"by"`
}

// Validate checks the request.
func (r UpgradeInstance) Validate() error {
	if err := r.Caller.Validate(); err != nil {
		return err
	}
	switch {
	case r.Key == "":
		return fmt.Errorf("creatorv1: key is required")
	case r.Instance == "" || r.ToVersion == "":
		return fmt.Errorf("creatorv1: instance and to_version are required")
	case strings.TrimSpace(r.By) == "":
		return fmt.Errorf("creatorv1: by is required")
	}
	return nil
}

// RollbackInstance returns one instance to the release it ran before its last
// successful upgrade.
type RollbackInstance struct {
	Caller   Caller `json:"caller"`
	Key      string `json:"key"`
	Instance string `json:"instance"`
	By       string `json:"by"`
}

// Validate checks the request.
func (r RollbackInstance) Validate() error {
	if err := r.Caller.Validate(); err != nil {
		return err
	}
	switch {
	case r.Key == "":
		return fmt.Errorf("creatorv1: key is required")
	case r.Instance == "":
		return fmt.Errorf("creatorv1: instance is required")
	case strings.TrimSpace(r.By) == "":
		return fmt.Errorf("creatorv1: by is required")
	}
	return nil
}
