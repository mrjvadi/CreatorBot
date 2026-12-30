// Package agentv1 is the contract between creator and agentmanager.
//
// Creator decides what should run: which artifact, for whom, with what
// settings, on which server. Agentmanager runs it: pulls nothing (images are
// pre-placed and whitelisted), starts the container, sets its environment from
// product/v1, watches it, and says what it sees. Neither knows the other's
// internals; this package is all they share (CB-03).
//
// # Subjects
//
// Commands are request/reply, addressed to one server, so a request cannot
// land on a machine that was not chosen for it:
//
//	svc.v1.agent.<server>.provision   ProvisionRequest → ProvisionReply
//	svc.v1.agent.<server>.teardown    TeardownRequest  → TeardownReply
//	svc.v1.agent.<server>.status      StatusRequest    → StatusReply
//	svc.v1.agent.<server>.reconfigure ReconfigureRequest → ReconfigureReply
//	svc.v1.agent.<server>.upgrade     UpgradeRequest → UpgradeReply   (upgrade.go)
//	svc.v1.agent.<server>.job         JobRequest → JobReply           (upgrade.go)
//
// Every command carries a Key. A request repeated with the same key is the
// same request: the agent answers what it did the first time and does nothing
// again. This is what lets creator's saga re-send a provision after a crash
// without ever getting two containers for one purchase — it is a promise the
// agent makes, not a hope the saga has.
//
// Observation is a heartbeat the agent publishes about itself and every
// instance it holds, so creator's placement and reconciler read one message
// per server rather than asking each instance:
//
//	evt.v1.agent.heartbeat            Heartbeat (publish, no reply)
//
// # Clocks
//
// Observed times in a heartbeat are the agent's clock; creator stamps the
// moment it received the heartbeat with its own. Placement compares the
// receipt time with creator's now; the reconciler compares an instance's
// observed_at with the agent's, never across the two.
package agentv1

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"time"
)

// Service is the subject prefix.
const Service = "svc.v1.agent"

// SubjHeartbeat is where every agent reports.
const SubjHeartbeat = "evt.v1.agent.heartbeat"

// Subject names the command subject for one server.
func Subject(server, command string) string {
	return Service + "." + server + "." + command
}

// Command names.
const (
	CmdProvision = "provision"
	CmdTeardown  = "teardown"
	CmdStatus    = "status"

	// CmdReconfigure restarts an instance with a changed environment. Today
	// the only thing that changes is its public URL (edge DESIGN §۸).
	CmdReconfigure = "reconfigure"

	// CmdUpgrade moves an instance to another image of the same product with
	// a health gate and an automatic rollback (upgrade.go, agentmanager
	// UPGRADE.md). CmdJob runs a one-shot task from a product image, today
	// only the schema migration that must precede an upgrade.
	CmdUpgrade = "upgrade"
	CmdJob     = "job"
)

// SubjQueue is the agent's queue group. One agent per server, but a restart
// overlapping the old process must not double-answer.
const SubjQueue = "agent-workers"

// Caller identifies the calling service, the same way wallet/v1 does.
type Caller struct {
	ServiceID  string `json:"service_id"`
	ServiceKey string `json:"service_key"`
}

// Validate checks the caller identified itself.
func (c Caller) Validate() error {
	switch {
	case c.ServiceID == "" || strings.ContainsAny(c.ServiceID, " \t\n"):
		return fmt.Errorf("agentv1: service_id is required")
	case c.ServiceKey == "":
		return fmt.Errorf("agentv1: service_key is required")
	}
	return nil
}

// ── observed states ────────────────────────────────────────────────────────

// Observed is what the agent sees an instance doing. The words match
// creator's instance.Observed so no translation table has to exist.
type Observed string

const (
	ObservedUnknown      Observed = "unknown" // never heard of it
	ObservedProvisioning Observed = "provisioning"
	ObservedRunning      Observed = "running"
	ObservedStopped      Observed = "stopped"
	ObservedFailed       Observed = "failed"
	ObservedGone         Observed = "gone"
)

// ── provision ──────────────────────────────────────────────────────────────

// ProvisionRequest asks for one instance to be created and started.
type ProvisionRequest struct {
	Caller Caller `json:"caller"`

	// Key makes the request idempotent (see the package comment).
	Key string `json:"key"`

	Instance string `json:"instance"`
	Server   string `json:"server"`

	// ArtifactRef is the exact image, by digest. The agent refuses one that
	// is not on its whitelist and never pulls.
	ArtifactRef string `json:"artifact_ref"`

	// Owner is who the instance belongs to, for labelling and for
	// PRODUCT_OWNER.
	Owner string `json:"owner"`

	// What becomes the product's environment (product/v1).
	Product       string          `json:"product"`
	Version       string          `json:"version"`
	Subscription  string          `json:"subscription"`
	Settings      json.RawMessage `json:"settings,omitempty"`
	Free          bool            `json:"free"`
	PlatformSlots int             `json:"platform_slots"`
	Title         string          `json:"title"`

	// MemoryMB is the container's memory limit. Zero means the agent's
	// default.
	MemoryMB int64 `json:"memory_mb,omitempty"`

	// PublicURL becomes PRODUCT_PUBLIC_URL: the instance's canonical public
	// base. Empty for a product with no public surface.
	PublicURL string `json:"public_url,omitempty"`
	// Egress is how the instance reaches the outside; nil means directly.
	Egress *Egress `json:"egress,omitempty"`
}

// Validate checks the request is one the agent can act on.
func (r ProvisionRequest) Validate() error {
	if err := r.Caller.Validate(); err != nil {
		return err
	}
	switch {
	case r.Key == "":
		return fmt.Errorf("agentv1: key is required")
	case r.Instance == "":
		return fmt.Errorf("agentv1: instance is required")
	case r.Server == "":
		return fmt.Errorf("agentv1: server is required")
	case r.ArtifactRef == "" || !strings.Contains(r.ArtifactRef, "@sha256:"):
		return fmt.Errorf("agentv1: artifact_ref must be pinned by digest")
	case r.Owner == "":
		return fmt.Errorf("agentv1: owner is required")
	case r.Product == "" || r.Version == "" || r.Subscription == "":
		return fmt.Errorf("agentv1: product, version and subscription are required")
	case r.PlatformSlots < 0 || r.PlatformSlots > 10:
		return fmt.Errorf("agentv1: platform_slots must be 0..10")
	case r.Free && r.PlatformSlots < 1:
		return fmt.Errorf("agentv1: a free instance carries at least one platform slot")
	case len(r.Settings) > 0 && !json.Valid(r.Settings):
		return fmt.Errorf("agentv1: settings are not valid JSON")
	case r.MemoryMB < 0:
		return fmt.Errorf("agentv1: memory_mb must not be negative")
	}
	if err := r.Egress.validate(); err != nil {
		return err
	}
	return validPublicURL(r.PublicURL)
}

// validPublicURL accepts "" or an absolute http(s) URL with a host and no
// query, fragment or credentials: it is pasted in front of paths to make the
// links end users keep, so anything else would hand them broken links.
func validPublicURL(raw string) error {
	if raw == "" {
		return nil
	}
	u, err := url.Parse(raw)
	switch {
	case err != nil, u.Scheme != "https" && u.Scheme != "http", u.Host == "",
		u.RawQuery != "", u.ForceQuery, u.Fragment != "", u.User != nil:
		return fmt.Errorf("agentv1: public_url must be an absolute http(s) URL without query, fragment or credentials")
	}
	return nil
}

// ProvisionReply says the request was accepted. Whether the container came up
// is a later status or heartbeat, not this reply: starting takes longer than
// a request should wait.
type ProvisionReply struct {
	Instance string   `json:"instance"`
	Observed Observed `json:"observed"` // provisioning, or running if already up

	// Duplicate is true when the key was seen before and nothing was done
	// again. Informational; a caller treats both answers the same.
	Duplicate bool `json:"duplicate,omitempty"`
}

// ── reconfigure ────────────────────────────────────────────────────────────

// ReconfigureRequest restarts a running instance with a new public URL. The
// container is recreated from the same artifact with the same data directory;
// what the product loses is a few seconds, never state. Keyed like every
// command: a repeat with the same key does nothing again.
type ReconfigureRequest struct {
	Caller   Caller `json:"caller"`
	Key      string `json:"key"`
	Instance string `json:"instance"`

	// PublicURL is the new PRODUCT_PUBLIC_URL. Empty removes it.
	PublicURL string `json:"public_url"`
	// Egress, when set, replaces how the instance reaches the outside; nil
	// leaves it as it is.
	Egress *Egress `json:"egress,omitempty"`
}

// Validate checks the request.
func (r ReconfigureRequest) Validate() error {
	if err := r.Caller.Validate(); err != nil {
		return err
	}
	switch {
	case r.Key == "":
		return fmt.Errorf("agentv1: key is required")
	case r.Instance == "":
		return fmt.Errorf("agentv1: instance is required")
	}
	if err := r.Egress.validate(); err != nil {
		return err
	}
	return validPublicURL(r.PublicURL)
}

// ReconfigureReply says the restart was accepted. Like provision, whether the
// instance came back is a later status or heartbeat.
type ReconfigureReply struct {
	Instance  string   `json:"instance"`
	Observed  Observed `json:"observed"`
	Duplicate bool     `json:"duplicate,omitempty"`
}

// ── teardown ───────────────────────────────────────────────────────────────

// TeardownRequest asks for an instance to be stopped and removed, data
// included.
type TeardownRequest struct {
	Caller   Caller `json:"caller"`
	Key      string `json:"key"`
	Instance string `json:"instance"`
}

// Validate checks the request.
func (r TeardownRequest) Validate() error {
	if err := r.Caller.Validate(); err != nil {
		return err
	}
	switch {
	case r.Key == "":
		return fmt.Errorf("agentv1: key is required")
	case r.Instance == "":
		return fmt.Errorf("agentv1: instance is required")
	}
	return nil
}

// TeardownReply says the removal was accepted (or had already happened).
type TeardownReply struct {
	Instance string   `json:"instance"`
	Observed Observed `json:"observed"` // gone, or stopped while removal runs
}

// ── status ─────────────────────────────────────────────────────────────────

// StatusRequest asks what one instance is doing right now.
type StatusRequest struct {
	Caller   Caller `json:"caller"`
	Instance string `json:"instance"`
}

// Validate checks the request.
func (r StatusRequest) Validate() error {
	if err := r.Caller.Validate(); err != nil {
		return err
	}
	if r.Instance == "" {
		return fmt.Errorf("agentv1: instance is required")
	}
	return nil
}

// StatusReply is the answer. An instance the agent has never heard of is
// ObservedUnknown with no error: a resumed saga asking about something that
// was never created is normal.
type StatusReply = InstanceStatus

// InstanceStatus is one instance as the agent sees it.
type InstanceStatus struct {
	Instance string   `json:"instance"`
	Observed Observed `json:"observed"`

	// Reason says why, when Observed is failed. Never a raw log line with
	// secrets in it (G-35).
	Reason string `json:"reason,omitempty"`

	// AdminURL is where the instance's admin panel listens, once it runs:
	// the container's PRODUCT_ADMIN_ADDR as reachable from the hub, internal
	// network only.
	AdminURL string `json:"admin_url,omitempty"`

	// PublicUpstream is where the instance's public surface listens, as the
	// edge on the same network reaches it (PRODUCT_PUBLIC_ADDR), e.g.
	// http://inst-<hash>:8082. Internal network only, like AdminURL; empty for
	// a product with no public surface or an instance not running.
	PublicUpstream string `json:"public_upstream,omitempty"`

	// ArtifactRef is what is actually running, for drift detection. During an
	// upgrade it is the image of the container that is up right now: the old
	// one until the new one has started, the new one while it is verified,
	// the old one again after a rollback.
	ArtifactRef string `json:"artifact_ref,omitempty"`
	// Egress is the Mark of the egress the container runs with.
	Egress string `json:"egress,omitempty"`

	// Upgrade is the latest upgrade of this instance, in progress or
	// finished. Absent when the instance has never been upgraded on this
	// server. It stays after the upgrade ends (until the next one or the
	// teardown) so that a creator that missed the heartbeat that carried the
	// ending still learns it from the next one: the report is level, not an
	// edge.
	Upgrade *UpgradeStatus `json:"upgrade,omitempty"`

	// ObservedAt is the agent's clock.
	ObservedAt time.Time `json:"observed_at"`
}

// ── heartbeat ──────────────────────────────────────────────────────────────

// Heartbeat is what an agent publishes about itself, every few seconds.
type Heartbeat struct {
	Server string `json:"server"`
	Region string `json:"region"`

	// Capacity is the operator's policy number; Used is how many instances
	// the agent holds right now, in any state but gone.
	Capacity int `json:"capacity"`
	Used     int `json:"used"`

	MemoryFreeMB int64 `json:"memory_free_mb"`

	// Host facts, for the operator's capacity advice. All additive: an older
	// agent omits them and the reader treats the server as "unknown" (see
	// HostKnown). MemAvailableMB is the host's own figure, not reduced by the
	// agent's memory budget (MemoryFreeMB is that).
	MemTotalMB     int64   `json:"mem_total_mb,omitempty"`
	MemAvailableMB int64   `json:"mem_available_mb,omitempty"`
	CPUCount       int     `json:"cpu_count,omitempty"`
	Load1          float64 `json:"load1,omitempty"`
	Load5          float64 `json:"load5,omitempty"`

	// Images is what is on the machine and allowed to run, by digest
	// reference. Placement must not choose a server for an artifact it
	// does not hold: the deploy there is a certain failure after the money
	// is already held.
	Images []string `json:"images"`

	// Draining tells placement to stop choosing this server.
	Draining bool `json:"draining,omitempty"`

	Instances []InstanceStatus `json:"instances"`

	// Jobs are the one-shot tasks (CmdJob) this server has run or is running,
	// until they are reaped (an hour after they end). Level, like Upgrade.
	Jobs []JobStatus `json:"jobs,omitempty"`

	// At is the agent's clock.
	At time.Time `json:"at"`
}

// Validate checks the heartbeat names a server and is internally consistent.
func (h Heartbeat) Validate() error {
	switch {
	case h.Server == "" || strings.ContainsAny(h.Server, " \t\n."):
		return fmt.Errorf("agentv1: heartbeat: server is required and must not contain dots")
	case h.Capacity < 0 || h.Used < 0:
		return fmt.Errorf("agentv1: heartbeat: capacity and used must not be negative")
	case h.MemoryFreeMB < 0:
		return fmt.Errorf("agentv1: heartbeat: memory_free_mb must not be negative")
	case h.MemTotalMB < 0 || h.MemAvailableMB < 0 || h.CPUCount < 0 || h.Load1 < 0 || h.Load5 < 0:
		return fmt.Errorf("agentv1: heartbeat: host facts must not be negative")
	case h.At.IsZero():
		return fmt.Errorf("agentv1: heartbeat: at is required")
	}
	return nil
}

// HostKnown reports whether the heartbeat carries host facts at all. Zero
// memory total or zero cores means "the agent did not say", never "no CPU".
func (h Heartbeat) HostKnown() bool { return h.MemTotalMB > 0 && h.CPUCount > 0 }

// Holds reports whether the server has an artifact.
func (h Heartbeat) Holds(artifactRef string) bool {
	for _, img := range h.Images {
		if img == artifactRef {
			return true
		}
	}
	return false
}
