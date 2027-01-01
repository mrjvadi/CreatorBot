package main

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

// config is everything agentd reads from the environment (G-60). Nothing in
// it is ever logged except through summary().
type config struct {
	ServerID string
	Region   string
	Capacity int64
	Draining bool

	NATSURL        string
	AllowedCallers []string
	// MonitorCallers may observe containers and error lines, nothing else.
	MonitorCallers []string

	DockerHost    string
	AllowedImages []string

	// AllowedImagesEnv is the ALLOWED_IMAGES part of AllowedImages, which
	// cannot change in a running process, and AllowedImagesFile the optional
	// ALLOWED_IMAGES_FILE, which is re-read on SIGHUP.
	AllowedImagesEnv  []string
	AllowedImagesFile string
	DataRoot          string
	EnvDir            string
	// IdentityDir is IDENTITY_DIR: the env/instances directory holding one
	// product-<token>.env per instance. Empty means no per-instance
	// identity is injected; set means provision and upgrade fail closed
	// without the instance's own file.
	IdentityDir string
	Network     string
	ProductUser string
	PlatformKey string
	// RestrictedNetwork is the network without a route out, for instances
	// whose outside traffic goes through the platform's proxies. Empty: this
	// server cannot run such an instance. RestrictedSubnet is its subnet: the
	// agent's own port refuses connections that arrive on it.
	RestrictedNetwork string
	RestrictedSubnet  string

	DefaultMemoryMB int64
	MaxMemoryMB     int64
	MemoryBudgetMB  int64
	CPUs            float64
	PidsLimit       int64
	MaxRestarts     int64

	TickEvery         time.Duration
	StartupGrace      time.Duration
	ProbeTimeout      time.Duration
	RestartBackoff    time.Duration
	MaxRestartBackoff time.Duration

	UpgradeMonitor      time.Duration
	UpgradeStable       time.Duration
	UpgradeProbeEvery   time.Duration
	UpgradeRollbackWait time.Duration
	JobRetention        time.Duration

	HealthProbe bool
	ChownData   bool

	HealthAddr string
	Instance   string
}

func loadConfig() (config, error) {
	c := config{
		ServerID:          os.Getenv("SERVER_ID"),
		Region:            os.Getenv("REGION"),
		NATSURL:           envOr("NATS_URL", "nats://127.0.0.1:4222"),
		DockerHost:        os.Getenv("DOCKER_HOST"),
		DataRoot:          os.Getenv("DATA_ROOT"),
		EnvDir:            envOr("ENV_DIR", "/etc/agentd/env"),
		IdentityDir:       os.Getenv("IDENTITY_DIR"),
		Network:           envOr("PRODUCT_NETWORK", "platform-products"),
		RestrictedNetwork: os.Getenv("PRODUCT_RESTRICTED_NETWORK"),
		RestrictedSubnet:  os.Getenv("RESTRICTED_SUBNET"),
		ProductUser:       envOr("PRODUCT_USER", "65532:65532"),
		PlatformKey:       os.Getenv("PRODUCT_PLATFORM_KEY"),
		HealthAddr:        envOr("HEALTH_ADDR", ":8089"),
		Instance:          os.Getenv("INSTANCE_ID"),
	}
	if !validLiteralToken(c.ServerID) {
		return config{}, fmt.Errorf("config: SERVER_ID must be one literal token, never a wildcard")
	}
	if !strings.HasPrefix(c.DataRoot, "/") || c.DataRoot == "/" || strings.HasPrefix(c.DataRoot, "/etc/") || c.DataRoot == "/etc" || strings.Contains(c.DataRoot, "/./") || strings.Contains(c.DataRoot, "..") || strings.HasPrefix(c.DataRoot, "//") || strings.HasPrefix(c.DataRoot, "/var/run") || strings.HasPrefix(c.DataRoot, "/run") || strings.HasPrefix(c.DataRoot, "/proc") || strings.HasPrefix(c.DataRoot, "/sys") || strings.HasPrefix(c.DataRoot, "/dev") {
		return config{}, fmt.Errorf("config: DATA_ROOT must be an absolute non-system path")
	}
	if !validProductUser(c.ProductUser) {
		return config{}, fmt.Errorf("config: PRODUCT_USER must be non-root numeric uid:gid")
	}
	if !validNetworkName(c.Network) || (c.RestrictedNetwork != "" && (!validNetworkName(c.RestrictedNetwork) || c.RestrictedNetwork == c.Network)) {
		return config{}, fmt.Errorf("config: product networks must be named operator networks, never host/none/bridge/container:*")
	}
	c.AllowedCallers = splitList(envOr("ALLOWED_CALLERS", "creator"))
	c.MonitorCallers = splitList(envOr("MONITOR_CALLERS", "monitor"))
	c.AllowedImagesEnv = splitList(os.Getenv("ALLOWED_IMAGES"))
	for i, ref := range c.AllowedImagesEnv {
		if !validArtifactRef(ref) {
			return config{}, fmt.Errorf("config: ALLOWED_IMAGES entry %d is not pinned by full digest (name@sha256:<64 lower hex>)", i)
		}
	}
	c.AllowedImagesFile = os.Getenv("ALLOWED_IMAGES_FILE")
	var err error
	if c.AllowedImages, err = c.loadAllowedImages(); err != nil {
		return config{}, err
	}

	if c.Draining, err = envBool("DRAINING", false); err != nil {
		return config{}, err
	}
	if c.HealthProbe, err = envBool("HEALTH_PROBE", true); err != nil {
		return config{}, err
	}
	if c.ChownData, err = envBool("CHOWN_DATA", true); err != nil {
		return config{}, err
	}
	if c.Capacity, err = envInt("CAPACITY", 0); err != nil {
		return config{}, err
	}
	if c.DefaultMemoryMB, err = envInt("DEFAULT_MEMORY_MB", 256); err != nil {
		return config{}, err
	}
	if c.MaxMemoryMB, err = envInt("MAX_MEMORY_MB", 2048); err != nil {
		return config{}, err
	}
	if c.MemoryBudgetMB, err = envInt("MEMORY_BUDGET_MB", 0); err != nil {
		return config{}, err
	}
	if c.PidsLimit, err = envInt("PIDS_LIMIT", 256); err != nil {
		return config{}, err
	}
	if c.MaxRestarts, err = envInt("MAX_RESTARTS", 5); err != nil {
		return config{}, err
	}
	if c.CPUs, err = envFloat("CPUS", 1.0); err != nil {
		return config{}, err
	}
	if c.TickEvery, err = envDur("TICK_EVERY", 5*time.Second); err != nil {
		return config{}, err
	}
	if c.StartupGrace, err = envDur("STARTUP_GRACE", 2*time.Minute); err != nil {
		return config{}, err
	}
	if c.ProbeTimeout, err = envDur("PROBE_TIMEOUT", 2*time.Second); err != nil {
		return config{}, err
	}
	if c.RestartBackoff, err = envDur("RESTART_BACKOFF", 5*time.Second); err != nil {
		return config{}, err
	}
	if c.MaxRestartBackoff, err = envDur("MAX_RESTART_BACKOFF", 5*time.Minute); err != nil {
		return config{}, err
	}
	if c.UpgradeMonitor, err = envDurRange("UPGRADE_MONITOR", 120*time.Second, 30*time.Second, 300*time.Second); err != nil {
		return config{}, err
	}
	if c.UpgradeStable, err = envDurRange("UPGRADE_STABLE", 15*time.Second, 5*time.Second, 60*time.Second); err != nil {
		return config{}, err
	}
	if c.UpgradeProbeEvery, err = envDurRange("UPGRADE_PROBE_EVERY", time.Second, 500*time.Millisecond, 5*time.Second); err != nil {
		return config{}, err
	}
	if c.UpgradeRollbackWait, err = envDurRange("UPGRADE_ROLLBACK_WAIT", time.Minute, 10*time.Second, 120*time.Second); err != nil {
		return config{}, err
	}
	if c.JobRetention, err = envDur("JOB_RETENTION", time.Hour); err != nil {
		return config{}, err
	}
	if c.UpgradeStable >= c.UpgradeMonitor {
		return config{}, fmt.Errorf("config: UPGRADE_STABLE must be shorter than UPGRADE_MONITOR")
	}
	if c.Capacity <= 0 || c.DefaultMemoryMB <= 0 || c.MaxMemoryMB < c.DefaultMemoryMB || c.MemoryBudgetMB <= 0 || c.PidsLimit <= 0 || c.MaxRestarts <= 0 || c.CPUs <= 0 {
		return config{}, fmt.Errorf("config: CAPACITY, memory, MEMORY_BUDGET_MB, PIDS_LIMIT, MAX_RESTARTS and CPUS must be positive")
	}
	if c.Instance == "" {
		var b [4]byte
		if _, err := rand.Read(b[:]); err != nil {
			return config{}, fmt.Errorf("config: generate instance id: %w", err)
		}
		c.Instance = "agentd-" + hex.EncodeToString(b[:])
	}
	return c, nil
}

func validLiteralToken(id string) bool {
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

func validProductUser(u string) bool {
	uid, gid, ok := strings.Cut(u, ":")
	if !ok {
		return false
	}
	a, err1 := strconv.Atoi(uid)
	b, err2 := strconv.Atoi(gid)
	return err1 == nil && err2 == nil && a > 0 && b > 0 && a <= 1000000 && b <= 1000000 && strconv.Itoa(a) == uid && strconv.Itoa(b) == gid
}

func validArtifactRef(ref string) bool {
	name, digest, ok := strings.Cut(ref, "@sha256:")
	if !ok || name == "" || strings.Contains(name, "@") || len(digest) != 64 {
		return false
	}
	// A tag before the digest is refused: name may contain a registry port
	// colon, but the last path element must not carry :tag.
	last := name[strings.LastIndex(name, "/")+1:]
	if strings.Contains(last, ":") {
		return false
	}
	for _, r := range digest {
		if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f') {
			return false
		}
	}
	return true
}

// loadAllowedImages is the image whitelist: ALLOWED_IMAGES, which a process
// cannot see change, plus the entries of ALLOWED_IMAGES_FILE when set. The
// file (one reference per line or comma-separated, # comments allowed) is the
// part SIGHUP re-reads, so a new version's digest needs no restart of agentd
// (UPGRADE.md §9). A missing or malformed file is an error, and the caller
// keeps the list it had.
func (c config) loadAllowedImages() ([]string, error) {
	out := append([]string(nil), c.AllowedImagesEnv...)
	if c.AllowedImagesFile != "" {
		raw, err := os.ReadFile(c.AllowedImagesFile)
		if err != nil {
			return nil, fmt.Errorf("config: ALLOWED_IMAGES_FILE: %w", err)
		}
		var lines []string
		for _, line := range strings.Split(string(raw), "\n") {
			if i := strings.Index(line, "#"); i >= 0 {
				line = line[:i]
			}
			lines = append(lines, line)
		}
		for i, ref := range splitList(strings.Join(lines, "\n")) {
			if !validArtifactRef(ref) {
				return nil, fmt.Errorf("config: ALLOWED_IMAGES_FILE entry %d is not pinned by full digest (name@sha256:<64 lower hex>)", i)
			}
			out = append(out, ref)
		}
	}
	seen := map[string]bool{}
	uniq := out[:0]
	for _, ref := range out {
		if !seen[ref] {
			seen[ref] = true
			uniq = append(uniq, ref)
		}
	}
	return uniq, nil
}

// dockerScheme is all of DOCKER_HOST a log line may show: the address of an
// internal proxy is not a secret, but the scheme is all anyone needs.
func (c config) dockerScheme() string {
	if c.DockerHost == "" {
		return "unix"
	}
	u, err := url.Parse(c.DockerHost)
	if err != nil || u.Scheme == "" {
		return "invalid"
	}
	return u.Scheme
}

// splitList splits on commas and newlines and drops blanks.
func splitList(s string) []string {
	var out []string
	for _, part := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == '\n' || r == '\r' }) {
		if part = strings.TrimSpace(part); part != "" {
			out = append(out, part)
		}
	}
	return out
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func envInt(key string, fallback int64) (int64, error) {
	v := os.Getenv(key)
	if v == "" {
		return fallback, nil
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil || n < 0 {
		return 0, fmt.Errorf("config: %s must be a non-negative integer", key)
	}
	return n, nil
}

func envFloat(key string, fallback float64) (float64, error) {
	v := os.Getenv(key)
	if v == "" {
		return fallback, nil
	}
	f, err := strconv.ParseFloat(v, 64)
	if err != nil || f < 0 {
		return 0, fmt.Errorf("config: %s must be a non-negative number", key)
	}
	return f, nil
}

func envBool(key string, fallback bool) (bool, error) {
	v := os.Getenv(key)
	if v == "" {
		return fallback, nil
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		return false, fmt.Errorf("config: %s must be true or false", key)
	}
	return b, nil
}

func envDur(key string, fallback time.Duration) (time.Duration, error) {
	v := os.Getenv(key)
	if v == "" {
		return fallback, nil
	}
	d, err := time.ParseDuration(v)
	if err != nil || d <= 0 {
		return 0, fmt.Errorf("config: %s must be a positive duration", key)
	}
	return d, nil
}

func envDurRange(key string, fallback, lo, hi time.Duration) (time.Duration, error) {
	d, err := envDur(key, fallback)
	if err != nil {
		return 0, err
	}
	if d < lo || d > hi {
		return 0, fmt.Errorf("config: %s must be between %s and %s", key, lo, hi)
	}
	return d, nil
}
