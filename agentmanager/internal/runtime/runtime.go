// Package runtime is the seam between the agent and the container engine.
//
// The agent decides what should be running; a Runtime makes it so and says
// what is there. Keeping that line here is what lets the agent be tested with
// a fake, and lets the one implementation that talks to Docker stay small
// enough to read in one sitting (DESIGN.md §1).
//
// Nothing security-relevant is a field of Spec. Privileges, capabilities,
// the read-only root filesystem and the tmpfs are fixed by the implementation,
// not chosen per container: the socket proxy cannot see a create body, so the
// only safe template is one a caller has no way to change (DESIGN.md §2–3).
package runtime

import (
	"context"
	"errors"
	"time"
)

// ErrNotFound reports that no container or image has the given name or id.
var ErrNotFound = errors.New("runtime: not found")

// ErrConflict reports that a container with the requested name already
// exists. Names are how the agent makes creation idempotent, so this is an
// answer, not a failure: the caller inspects what is there.
var ErrConflict = errors.New("runtime: name already in use")

// ErrUnavailable reports that the engine could not be reached. It is the one
// failure a caller should retry.
var ErrUnavailable = errors.New("runtime: engine unavailable")

// Spec is everything that varies between product containers.
type Spec struct {
	// Name is the container name. The agent always uses agent.LocalName(instance).
	Name string

	// Image is a local image id ("sha256:..."), never a reference that could
	// resolve to something the agent did not check.
	Image string

	Env    []string
	Labels map[string]string

	// User is "uid:gid". Never empty: an empty user means the image's,
	// which may be root.
	User string

	MemoryBytes int64
	NanoCPUs    int64
	PidsLimit   int64

	// Network is the one network the container joins.
	Network string

	// DataHostPath is bound read-write at DataPath. It is the only host path
	// a product container ever sees.
	DataHostPath string
	DataPath     string

	// MaxRestarts bounds the engine's on-failure restarts.
	MaxRestarts int

	// Cmd, when set, replaces the image's default command (not its
	// entrypoint). Only agent code sets it, never a request: a migrate job
	// runs the product entrypoint with the single argument "migrate".
	Cmd []string

	// OneShot makes the container run once: restart policy "no". (A
	// MaxRestarts of 0 with on-failure means "forever" to the engine, so it
	// cannot express it.)
	OneShot bool

	// NoData means the container gets no data directory, whatever
	// DataHostPath says.
	NoData bool

	// StopTimeout is how long a stop waits before killing.
	StopTimeout time.Duration
}

// State is one container as the engine reports it.
type State struct {
	ID     string
	Name   string // without a leading slash
	Image  string // the local image id it was created from
	Labels map[string]string

	// Env is the container's environment as KEY=VALUE, so the agent can
	// rebuild its spec. Never log it.
	Env []string

	// Status is the engine's word: created, running, paused, restarting,
	// removing, exited or dead.
	Status string

	ExitCode     int
	OOMKilled    bool
	RestartCount int
	StartedAt    time.Time
	FinishedAt   time.Time

	// MemoryBytes is the container's limit, for the agent's memory budget.
	MemoryBytes int64
}

// Image is one image on the machine.
type Image struct {
	ID          string   // "sha256:..."
	RepoDigests []string // "name@sha256:...", empty for a loaded image
}

// Runtime runs containers.
type Runtime interface {
	// Create makes a container from spec and does not start it. A name that
	// is taken returns ErrConflict.
	Create(ctx context.Context, spec Spec) (id string, err error)

	// Start starts a created or stopped container. Starting a running one is
	// not an error.
	Start(ctx context.Context, id string) error

	// Stop asks the container to stop and kills it after timeout. Stopping a
	// stopped one is not an error.
	Stop(ctx context.Context, id string, timeout time.Duration) error

	// Remove deletes the container, forcing if it still runs. A missing
	// container returns ErrNotFound.
	Remove(ctx context.Context, id string) error

	// Rename gives a container a new name. A name that is taken returns
	// ErrConflict, a missing container ErrNotFound. Renaming to the name the
	// container already has is not an error.
	Rename(ctx context.Context, id, name string) error

	// Inspect returns one container by name or id, or ErrNotFound.
	Inspect(ctx context.Context, nameOrID string) (State, error)

	// List returns every container, in any state, carrying label=value.
	List(ctx context.Context, label, value string) ([]State, error)

	// Images lists the images on the machine.
	Images(ctx context.Context) ([]Image, error)
}
