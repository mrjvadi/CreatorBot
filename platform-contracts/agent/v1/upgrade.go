package agentv1

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// This file adds two commands to the agent contract, additively (PC-01): the
// upgrade of a running instance to another image of the same product, and the
// one-shot job that must precede it when the new image changes a shared
// database. Design and failure analysis: agentmanager/UPGRADE.md.
//
// Metadata for both commands (PC-05) unless stated otherwise:
//
//	kind: command, request/reply, accepted-then-observed · version: v1
//	producer: creator (the only role that may publish them; platform-nats)
//	consumer: the agent of the addressed server
//	authorization: Caller HMAC AND the service id in the agent's
//	               ALLOWED_CALLERS, as for every command
//	timeout: 5s. The reply means "recorded durably, will be carried out";
//	         the result is never in the reply, it is in the heartbeat
//	         (InstanceStatus.Upgrade, Heartbeat.Jobs) and in status.
//	retry: safe at any time with the same Key (the agent answers what it did
//	       the first time, Duplicate=true). A new Key for the same target
//	       image is also safe: an instance that already runs the target
//	       answers AlreadyCurrent and nothing restarts.
//	idempotency: per (instance, Key) and per (instance, target image) for
//	             upgrade; per (server, Key) and per (product, kind) in
//	             flight for job.
//	correlation: Key. Creator derives it from its rollout item
//	             ("up:<item id>"; re-sends of the same item reuse the key and the agent answers Duplicate, a retry after a rollback is a new item, hence a new key), so a log line on the server and
//	             a row in creator's database share one string.

// ── upgrade ────────────────────────────────────────────────────────────────

// UpgradeRequest asks for a running instance to move to another image.
//
// The container is stopped, then a new one is made from ArtifactRef with the
// same data directory, environment, labels and limits (only the image and
// PRODUCT_VERSION change), then it is watched until healthy. If it is not,
// the old container is started again and the result says rolled_back. Stop
// comes first because a Telegram bot token cannot be polled by two
// processes; the price is a few seconds without the bot (UPGRADE.md §6).
type UpgradeRequest struct {
	Caller   Caller `json:"caller"`
	Key      string `json:"key"`
	Instance string `json:"instance"`

	// ArtifactRef is the exact target image, pinned by digest and on the
	// agent's whitelist. The agent never pulls: the image must already be
	// on the machine (Heartbeat.Images says whether it is).
	ArtifactRef string `json:"artifact_ref"`

	// Version becomes PRODUCT_VERSION and the platform.version label. It is
	// creator's name for the release; the agent does not interpret it.
	Version string `json:"version"`

	// MemoryMB is the new memory limit when the target needs a different one;
	// zero keeps the current limit. A raise is admitted against free memory
	// before anything is stopped.
	MemoryMB int64 `json:"memory_mb,omitempty"`

	// MonitorSeconds overrides how long the agent watches the new container
	// before calling the upgrade failed (UpgradeDefaultMonitorSeconds when
	// zero). Bounded by UpgradeMinMonitorSeconds..UpgradeMaxMonitorSeconds.
	MonitorSeconds int `json:"monitor_seconds,omitempty"`

	// Settings, when present, replaces PRODUCT_SETTINGS in the new container:
	// the renter's own configuration, today the one thing that changes this
	// way is the Telegram bot token (creator's «تعویض ربات»). It is SECRET.
	// The old container, with its own environment untouched, is what a
	// rollback starts again, so a settings change gets the same guarantee as
	// an image change: if the new container is not healthy for the whole
	// window, the old settings run again.
	//
	// ArtifactRef may then name the image that already runs. The request is
	// AlreadyCurrent only when the image is the same AND the running
	// settings equal these; so the idempotency is per (instance, target image,
	// settings). Omitted: the settings are copied from the running container,
	// as before.
	Settings json.RawMessage `json:"settings,omitempty"`
}

// Bounds of UpgradeRequest.MonitorSeconds.
const (
	UpgradeDefaultMonitorSeconds = 120
	UpgradeMinMonitorSeconds     = 30
	UpgradeMaxMonitorSeconds     = 300
)

// Validate checks the request is one the agent can act on.
func (r UpgradeRequest) Validate() error {
	if err := r.Caller.Validate(); err != nil {
		return err
	}
	switch {
	case r.Key == "":
		return fmt.Errorf("agentv1: key is required")
	case r.Instance == "":
		return fmt.Errorf("agentv1: instance is required")
	case r.ArtifactRef == "" || !strings.Contains(r.ArtifactRef, "@sha256:"):
		return fmt.Errorf("agentv1: artifact_ref must be pinned by digest")
	case r.Version == "":
		return fmt.Errorf("agentv1: version is required")
	case r.MemoryMB < 0:
		return fmt.Errorf("agentv1: memory_mb must not be negative")
	case len(r.Settings) > 0 && !json.Valid(r.Settings):
		return fmt.Errorf("agentv1: settings are not valid JSON")
	case r.MonitorSeconds != 0 && (r.MonitorSeconds < UpgradeMinMonitorSeconds || r.MonitorSeconds > UpgradeMaxMonitorSeconds):
		return fmt.Errorf("agentv1: monitor_seconds must be 0 or %d..%d", UpgradeMinMonitorSeconds, UpgradeMaxMonitorSeconds)
	}
	return nil
}

// UpgradeReply says the upgrade was recorded and will be carried out. Whether
// it worked is InstanceStatus.Upgrade, later.
type UpgradeReply struct {
	Instance string         `json:"instance"`
	Phase    UpgradePhase   `json:"phase"`
	Outcome  UpgradeOutcome `json:"outcome,omitempty"`

	// Duplicate is true when this Key was seen before and nothing was done
	// again; Phase and Outcome are then where that upgrade stands now.
	Duplicate bool `json:"duplicate,omitempty"`

	// AlreadyCurrent is true when the instance already runs ArtifactRef and
	// no upgrade is in flight: nothing will restart. Outcome is succeeded.
	AlreadyCurrent bool `json:"already_current,omitempty"`
}

// UpgradePhase is where an upgrade is. A consumer must treat a phase it does
// not know as "in progress" (PC-02).
type UpgradePhase string

const (
	UpgradeStopping    UpgradePhase = "stopping"     // old container being stopped
	UpgradeStarting    UpgradePhase = "starting"     // new container being made and started
	UpgradeVerifying   UpgradePhase = "verifying"    // new container up, in the health window
	UpgradeCommitting  UpgradePhase = "committing"   // healthy; old container being removed
	UpgradeRollingBack UpgradePhase = "rolling_back" // new container failed; old one coming back
	UpgradeDone        UpgradePhase = "done"         // Outcome says how it ended
)

// UpgradeOutcome is how an upgrade ended. Empty while it is in progress.
type UpgradeOutcome string

const (
	// UpgradeSucceeded — the new image is up and stayed healthy for the
	// whole window; the old container is gone.
	UpgradeSucceeded UpgradeOutcome = "succeeded"

	// UpgradeRolledBack — the new image failed the gate (Reason says how)
	// and the old one runs again, healthy. The instance is as before.
	UpgradeRolledBack UpgradeOutcome = "rolled_back"

	// UpgradeFailed — neither image is healthy: the new one failed and the
	// old one did not come back (or could not be started). The instance is
	// down and needs an operator; it is also reported Observed=failed.
	UpgradeFailed UpgradeOutcome = "failed"
)

// Reasons an upgrade (or a rollback inside it) reports in
// UpgradeStatus.Reason. A fixed vocabulary, never a log line (G-35); a
// consumer treats an unknown one as opaque text.
const (
	UpgradeReasonUnhealthy         = "unhealthy"          // no healthy /healthz within the window
	UpgradeReasonUnstable          = "unstable"           // went healthy, then failed inside the window
	UpgradeReasonCrashLoop         = "crash_loop"         // the new container exited or restarted
	UpgradeReasonConfigInvalid     = "config_invalid"     // exit 78: the new image rejects the instance's config
	UpgradeReasonUnsupported       = "unsupported"        // exit 69: the new image cannot serve this instance
	UpgradeReasonStartFailed       = "start_failed"       // the engine could not create or start the new container
	UpgradeReasonStopFailed        = "stop_failed"        // the old container would not stop; nothing was changed
	UpgradeReasonImageNotPresent   = "image_not_present"  // target vanished from the machine after acceptance
	UpgradeReasonRollbackUnhealthy = "rollback_unhealthy" // the old image started again but is not healthy (Outcome failed)
	UpgradeReasonPreviousLost      = "previous_lost"      // the old container was removed behind the agent's back (Outcome failed)
	UpgradeReasonInstanceGone      = "instance_gone"      // a teardown won
)

// UpgradeStatus is the latest upgrade of one instance on this server.
type UpgradeStatus struct {
	Key string `json:"key"`

	// Target and Version are what the upgrade moves to; Previous is the
	// image it moves from (what a rollback returns to).
	Target   string `json:"target"`
	Version  string `json:"version"`
	Previous string `json:"previous"`

	Phase   UpgradePhase   `json:"phase"`
	Outcome UpgradeOutcome `json:"outcome,omitempty"`

	// Reason says why, when Outcome is rolled_back or failed.
	Reason string `json:"reason,omitempty"`

	// StartedAt is when the agent accepted it and At the last time it
	// changed phase, both the agent's clock.
	StartedAt time.Time `json:"started_at"`
	At        time.Time `json:"at"`
}

// Finished reports whether the upgrade has ended.
func (u UpgradeStatus) Finished() bool { return u.Phase == UpgradeDone }

// Validate checks the status is internally consistent.
func (u UpgradeStatus) Validate() error {
	switch {
	case u.Key == "":
		return fmt.Errorf("agentv1: upgrade: key is required")
	case u.Target == "":
		return fmt.Errorf("agentv1: upgrade: target is required")
	case u.Phase == "":
		return fmt.Errorf("agentv1: upgrade: phase is required")
	case (u.Phase == UpgradeDone) != (u.Outcome != ""):
		return fmt.Errorf("agentv1: upgrade: outcome is set exactly when the phase is done")
	case u.Outcome != "" && u.Outcome != UpgradeSucceeded && u.Outcome != UpgradeRolledBack && u.Outcome != UpgradeFailed:
		return fmt.Errorf("agentv1: upgrade: unknown outcome %q", u.Outcome)
	case (u.Outcome == UpgradeRolledBack || u.Outcome == UpgradeFailed) && u.Reason == "":
		return fmt.Errorf("agentv1: upgrade: a %s upgrade says why", u.Outcome)
	}
	return nil
}

// ── job ────────────────────────────────────────────────────────────────────

// JobKind is what a job does. Only one exists.
type JobKind string

// JobMigrate runs the product image with the single argument "migrate"
// (product/v1 MigrateArg), no data directory, and the database credentials of
// the product's migrate env file (product/v1 EnvMigrateDSN). It applies the
// image's pending expand-only schema migrations and exits (UPGRADE.md §4).
const JobMigrate JobKind = "migrate"

// Bounds of JobRequest.TimeoutSeconds.
const (
	JobDefaultTimeoutSeconds = 600
	JobMaxTimeoutSeconds     = 3600
)

// JobRequest asks a server to run a one-shot task from a product image. It is
// not tied to an instance: a migration belongs to the product's database.
type JobRequest struct {
	Caller Caller  `json:"caller"`
	Key    string  `json:"key"`
	Kind   JobKind `json:"kind"`

	Product     string `json:"product"`
	Version     string `json:"version"`
	ArtifactRef string `json:"artifact_ref"`

	// TimeoutSeconds bounds the run; zero means JobDefaultTimeoutSeconds.
	// A job still running at the deadline is killed and reports "timeout".
	TimeoutSeconds int `json:"timeout_seconds,omitempty"`
}

// Validate checks the request.
func (r JobRequest) Validate() error {
	if err := r.Caller.Validate(); err != nil {
		return err
	}
	switch {
	case r.Key == "":
		return fmt.Errorf("agentv1: key is required")
	case r.Kind != JobMigrate:
		return fmt.Errorf("agentv1: unknown job kind %q", r.Kind)
	case r.Product == "":
		return fmt.Errorf("agentv1: product is required")
	case r.Version == "":
		return fmt.Errorf("agentv1: version is required")
	case r.ArtifactRef == "" || !strings.Contains(r.ArtifactRef, "@sha256:"):
		return fmt.Errorf("agentv1: artifact_ref must be pinned by digest")
	case r.TimeoutSeconds < 0 || r.TimeoutSeconds > JobMaxTimeoutSeconds:
		return fmt.Errorf("agentv1: timeout_seconds must be 0..%d", JobMaxTimeoutSeconds)
	}
	return nil
}

// JobReply says the job was accepted (or was already known). The result is
// Heartbeat.Jobs.
type JobReply struct {
	Key       string   `json:"key"`
	State     JobState `json:"state"`
	Duplicate bool     `json:"duplicate,omitempty"`
}

// JobState is where a job is. A consumer treats an unknown state as running.
type JobState string

const (
	JobRunning   JobState = "running"
	JobSucceeded JobState = "succeeded"
	JobFailed    JobState = "failed"
)

// Reasons a failed job reports (a fixed vocabulary, G-35).
const (
	JobReasonMigrateFailed = "migrate_failed" // exit 1: a migration statement failed; it was rolled back
	JobReasonConfigInvalid = "config_invalid" // exit 78: no or unusable migrate credentials
	JobReasonLocked        = "locked"         // exit 75: another migration holds the lock; retry later
	JobReasonTimeout       = "timeout"        // killed at the deadline
	JobReasonKilled        = "killed"         // out of memory or killed by the engine
	JobReasonStartFailed   = "start_failed"   // the engine could not create or start it
)

// JobStatus is one job as the agent sees it.
type JobStatus struct {
	Key         string   `json:"key"`
	Kind        JobKind  `json:"kind"`
	Product     string   `json:"product"`
	Version     string   `json:"version"`
	ArtifactRef string   `json:"artifact_ref"`
	State       JobState `json:"state"`
	Reason      string   `json:"reason,omitempty"`

	// StartedAt and FinishedAt are the agent's clock; FinishedAt is zero
	// while running.
	StartedAt  time.Time `json:"started_at"`
	FinishedAt time.Time `json:"finished_at,omitempty"`
}

// Error reasons (errors/v1 Details["reason"]) the agent attaches to refusals
// of the commands above and of the older ones. Callers match on these, never
// on message text. Additive: the older commands already used these words.
const (
	ReasonWrongServer           = "wrong_server"
	ReasonImageNotAllowed       = "image_not_allowed"
	ReasonImageNotPresent       = "image_not_present"
	ReasonNotFound              = "not_found"
	ReasonInstanceGone          = "instance_gone"
	ReasonNoMemory              = "no_memory"
	ReasonOtherKey              = "other_key"
	ReasonDraining              = "draining"
	ReasonReconfigureInProgress = "reconfigure_in_progress"

	// ReasonUpgradeInProgress — an upgrade of this instance with another
	// Key is running. Wait for it; do not retry with the same Key (that is
	// the duplicate answer, not an error).
	ReasonUpgradeInProgress = "upgrade_in_progress"

	// ReasonJobInProgress — another job of the same product and kind with a
	// different Key is running.
	ReasonJobInProgress = "job_in_progress"
)
