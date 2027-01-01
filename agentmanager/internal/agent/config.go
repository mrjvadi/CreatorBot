// Package agent runs product containers on one server, on command from
// creator, and says what it sees.
//
// The agent decides nothing about what should exist (CB-03): creator asks,
// the agent makes it so, watches it and reports. It keeps no database. The
// container engine is the source of truth for what is running, and a
// tombstone file per torn-down instance is the source of truth for what must
// never run again (DESIGN.md §5, G-21). After a restart the agent knows
// everything it needs by listing containers and reading the tombstone
// directory.
package agent

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"regexp"
	"strings"
	"time"

	agentv1 "github.com/mrjvadi/platform-contracts/agent/v1"

	"github.com/mrjvadi/agentmanager/internal/auth"
	"github.com/mrjvadi/agentmanager/internal/runtime"
)

// Config is everything the operator sets (DESIGN.md §12). Plain values: the
// cmd layer reads the environment and fills it.
type Config struct {
	ServerID string
	Region   string
	Capacity int
	Draining bool

	// AllowedImages is the whitelist of pinned references. A request for
	// anything else is refused, exactly as written (DESIGN.md §9).
	AllowedImages []string

	// DataRoot must be absolute and, when the agent itself runs in a
	// container, mounted at the same path as on the host: the engine
	// interprets bind paths on the host (DESIGN.md §12).
	DataRoot string
	EnvDir   string
	// IdentityDir holds one product-<token>.env per instance (the
	// env/instances directory platform-nats generates). Empty: no
	// per-instance identity is injected. Set: provision and upgrade fail
	// closed when an instance's file is missing or names another instance
	// (identity.go).
	IdentityDir string
	Network     string
	// RestrictedNetwork has no route out; empty when this server has none.
	RestrictedNetwork string

	// User is "uid:gid" the product runs as.
	User string

	// PlatformKey is the hex Ed25519 public key handed to products. Empty
	// means PRODUCT_PLATFORM_KEY is not set at all.
	PlatformKey string

	DefaultMemoryMB int64
	MaxMemoryMB     int64
	// MemoryBudgetMB is what the operator allows all containers together to
	// reserve. Zero means no budget: only the host's MemAvailable limits.
	MemoryBudgetMB int64
	CPUs           float64
	PidsLimit      int64
	MaxRestarts    int

	// StartupGrace is how long a running container may fail its health probe
	// and still be called provisioning.
	StartupGrace time.Duration
	HealthProbe  bool

	// ChownData hands each instance's data directory to User. It needs the
	// agent to run as root (or with CAP_CHOWN); a dev run as the same user
	// turns it off.
	ChownData bool

	// TickEvery is the supervision period the cmd layer uses. The agent only
	// needs it to judge how old a cached health probe may be. Default 5s.
	TickEvery time.Duration

	// RestartBackoff is the first wait before the agent restarts an exited
	// container itself; each further attempt doubles it up to
	// MaxRestartBackoff. Defaults 5s and 5m.
	RestartBackoff    time.Duration
	MaxRestartBackoff time.Duration

	// ProbeTimeout bounds one health probe. Default 2s.
	ProbeTimeout time.Duration

	// The upgrade health gate (UPGRADE.md §3). The new container must answer
	// /healthz 200 continuously for UpgradeStable, within UpgradeMonitor of
	// being started; it is probed every UpgradeProbeEvery. After a rollback
	// the old container gets UpgradeRollbackWait to become healthy again.
	// Defaults 120s, 15s, 1s and 60s.
	UpgradeMonitor      time.Duration
	UpgradeStable       time.Duration
	UpgradeProbeEvery   time.Duration
	UpgradeRollbackWait time.Duration

	// JobRetention is how long a finished job's container stays, for the
	// operator's logs and for the heartbeat to report it. Default 1h.
	JobRetention time.Duration
}

// Deps are the things a test replaces.
type Deps struct {
	Runtime runtime.Runtime
	Auth    *auth.Authorizer

	// Prober answers health probes. Nil means the real HTTP prober.
	Prober Prober

	// MemAvailable reports the host's available memory in MB. Nil means
	// /proc/meminfo.
	MemAvailable func() (int64, error)

	// Host reports the machine's facts for the heartbeat. Nil means /proc.
	Host func() HostFacts

	// Sleep waits d or until ctx ends, returning ctx's error in that case.
	// The upgrade gate paces its probes with it. Nil means a real timer; a
	// test passes one that advances its fake clock instead of waiting.
	Sleep func(ctx context.Context, d time.Duration) error

	Now    func() time.Time
	Logger *slog.Logger
}

// Prober asks a product's health endpoint what it thinks of itself.
type Prober interface {
	// Probe GETs url and returns the HTTP status. A connection that cannot
	// be made is an error, never a status.
	Probe(ctx context.Context, url string) (status int, err error)
}

var (
	userRE = regexp.MustCompile(`^[0-9]+:[0-9]+$`)
	// instanceRE is the id creator uses ("inst:<purchase id>"). Colons are
	// legal on the wire; the id never reaches a file or DNS name as it is,
	// see LocalName.
	instanceRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_:-]{0,127}$`)
	productRE  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,99}$`)
)

func (c *Config) applyDefaults() {
	if c.TickEvery <= 0 {
		c.TickEvery = 5 * time.Second
	}
	if c.RestartBackoff <= 0 {
		c.RestartBackoff = 5 * time.Second
	}
	if c.MaxRestartBackoff <= 0 {
		c.MaxRestartBackoff = 5 * time.Minute
	}
	if c.ProbeTimeout <= 0 {
		c.ProbeTimeout = 2 * time.Second
	}
	if c.UpgradeMonitor <= 0 {
		c.UpgradeMonitor = time.Duration(agentv1.UpgradeDefaultMonitorSeconds) * time.Second
	}
	if c.UpgradeStable <= 0 {
		c.UpgradeStable = 15 * time.Second
	}
	if c.UpgradeProbeEvery <= 0 {
		c.UpgradeProbeEvery = time.Second
	}
	if c.UpgradeRollbackWait <= 0 {
		c.UpgradeRollbackWait = time.Minute
	}
	if c.JobRetention <= 0 {
		c.JobRetention = time.Hour
	}
}

func (c Config) validate() error {
	switch {
	case !validServerID(c.ServerID):
		return errors.New("agent: ServerID must be one literal token, never a wildcard")
	case !strings.HasPrefix(c.DataRoot, "/"):
		return errors.New("agent: DataRoot must be an absolute path")
	case c.IdentityDir != "" && !strings.HasPrefix(c.IdentityDir, "/"):
		return errors.New("agent: IdentityDir must be an absolute path")
	case !validNonRootUser(c.User):
		return errors.New("agent: User must be non-root numeric uid:gid")
	case !validNetworkName(c.Network):
		return errors.New("agent: Network must be one named operator network, never host/none/bridge/container:*")
	case c.RestrictedNetwork != "" && (!validNetworkName(c.RestrictedNetwork) || c.RestrictedNetwork == c.Network):
		return errors.New("agent: RestrictedNetwork must be a different named operator network")
	case c.DefaultMemoryMB <= 0:
		return errors.New("agent: DefaultMemoryMB must be positive")
	case c.MaxMemoryMB < c.DefaultMemoryMB:
		return errors.New("agent: MaxMemoryMB must not be below DefaultMemoryMB")
	case !validAllowedImages(c.AllowedImages):
		return errors.New("agent: AllowedImages entries must be name@sha256:<64 lower hex> without tag")
	case c.MemoryBudgetMB <= 0:
		return errors.New("agent: MemoryBudgetMB must be positive")
	case c.Capacity <= 0 || c.CPUs <= 0 || c.PidsLimit <= 0 || c.MaxRestarts <= 0:
		return errors.New("agent: Capacity, CPUs, PidsLimit and MaxRestarts must be positive")
	}
	return nil
}

func validNonRootUser(u string) bool {
	if !userRE.MatchString(u) {
		return false
	}
	parts := strings.Split(u, ":")
	for _, s := range parts {
		n := 0
		for _, r := range s {
			n = n*10 + int(r-'0')
			if n > 1000000 {
				return false
			}
		}
		if n == 0 || (len(s) > 1 && s[0] == '0') {
			return false
		}
	}
	return true
}

func validAllowedImages(refs []string) bool {
	for _, ref := range refs {
		name, digest, ok := strings.Cut(ref, "@sha256:")
		if !ok || name == "" || strings.Contains(name, "@") || len(digest) != 64 {
			return false
		}
		last := name[strings.LastIndex(name, "/")+1:]
		if strings.Contains(last, ":") {
			return false
		}
		for _, r := range digest {
			if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f') {
				return false
			}
		}
	}
	return true
}

func validServerID(id string) bool {
	if id == "" {
		return false
	}
	for _, r := range id {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-') {
			return false
		}
	}
	return true
}

func validNetworkName(n string) bool {
	return n != "" && n != "host" && n != "none" && n != "bridge" && n != "default" && !strings.HasPrefix(n, "container:") && !strings.ContainsAny(n, ":/")
}

func discardLogger() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func (d Deps) validate() error {
	if d.Runtime == nil {
		return fmt.Errorf("agent: Runtime is required")
	}
	if d.Auth == nil {
		return fmt.Errorf("agent: Auth is required")
	}
	return nil
}
