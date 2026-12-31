// Package docker is a hand-written client for the slice of the Docker Engine
// API the agent needs, implementing runtime.Runtime (DESIGN.md §1).
//
// It is deliberately not the Docker SDK: the SDK module is mid-migration and
// we use seven endpoints. The part that matters is not the HTTP but the
// create body: HostConfig comes from a fixed template, because the socket
// proxy in front of the daemon sees only method and path and so cannot stop
// a hostile create body (DESIGN.md §2–3).
package docker

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/mrjvadi/agentmanager/internal/runtime"
)

// apiVersion is pinned: v1.44 is served by Docker 25 and later, and pinning
// means a daemon upgrade cannot silently change the shape of what we send.
const apiVersion = "v1.44"

const (
	defaultHost    = "unix:///var/run/docker.sock"
	defaultTimeout = 30 * time.Second

	// stopMargin is added to the container's stop timeout so the client does
	// not give up on the request at the very moment the daemon is about to
	// kill the container and answer.
	stopMargin = 15 * time.Second

	// maxErrBody bounds how much of a daemon error we read; the message is
	// all we want from it.
	maxErrBody = 64 << 10
	maxMessage = 512
)

// Client talks to one Docker daemon. It is safe for concurrent use.
type Client struct {
	base    string // scheme://host with no trailing slash; "http://docker" for unix sockets
	http    *http.Client
	timeout time.Duration
}

var _ runtime.Runtime = (*Client)(nil)

// Option customises a Client.
type Option func(*Client)

// WithTimeout sets the per-request timeout for ordinary calls. A shorter
// deadline already on the caller's ctx still wins.
func WithTimeout(d time.Duration) Option {
	return func(c *Client) {
		if d > 0 {
			c.timeout = d
		}
	}
}

// New builds a Client for a DOCKER_HOST value. Empty means the local socket.
func New(host string, opts ...Option) (*Client, error) {
	if host == "" {
		host = defaultHost
	}
	u, err := url.Parse(host)
	if err != nil {
		return nil, fmt.Errorf("docker: bad host %q: %w", host, err)
	}
	c := &Client{timeout: defaultTimeout}
	switch u.Scheme {
	case "unix":
		if u.Path == "" {
			return nil, fmt.Errorf("docker: unix host %q has no socket path", host)
		}
		sock := u.Path
		// The URL host is never dialled for a unix socket; it only has to be
		// a valid Host header.
		c.base = "http://docker"
		c.http = &http.Client{Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				var d net.Dialer
				return d.DialContext(ctx, "unix", sock)
			},
		}}
	case "tcp", "http":
		if u.Host == "" {
			return nil, fmt.Errorf("docker: host %q has no address", host)
		}
		c.base = "http://" + u.Host
		c.http = &http.Client{Transport: &http.Transport{}}
	default:
		return nil, fmt.Errorf("docker: unsupported host scheme %q (want unix, tcp or http)", u.Scheme)
	}
	for _, o := range opts {
		o(c)
	}
	return c, nil
}

// createBody is the JSON for POST /containers/create. Every security field
// of HostConfig is set in buildCreate, never taken from a Spec.
type createBody struct {
	Image       string            `json:"Image"`
	Env         []string          `json:"Env,omitempty"`
	Cmd         []string          `json:"Cmd,omitempty"`
	Labels      map[string]string `json:"Labels,omitempty"`
	User        string            `json:"User"`
	StopTimeout int               `json:"StopTimeout"`
	HostConfig  hostConfig        `json:"HostConfig"`
}

type hostConfig struct {
	Privileged     bool              `json:"Privileged"`
	CapDrop        []string          `json:"CapDrop"`
	SecurityOpt    []string          `json:"SecurityOpt"`
	ReadonlyRootfs bool              `json:"ReadonlyRootfs"`
	Tmpfs          map[string]string `json:"Tmpfs"`
	Memory         int64             `json:"Memory"`
	MemorySwap     int64             `json:"MemorySwap"`
	NanoCpus       int64             `json:"NanoCpus"`
	PidsLimit      int64             `json:"PidsLimit"`
	RestartPolicy  restartPolicy     `json:"RestartPolicy"`
	LogConfig      logConfig         `json:"LogConfig"`
	Binds          []string          `json:"Binds,omitempty"`
	NetworkMode    string            `json:"NetworkMode"`
}

type restartPolicy struct {
	Name              string `json:"Name"`
	MaximumRetryCount int    `json:"MaximumRetryCount"`
}

type logConfig struct {
	Type   string            `json:"Type"`
	Config map[string]string `json:"Config"`
}

func validate(s runtime.Spec) error {
	switch {
	case s.Name == "":
		return errors.New("docker: spec: name is required")
	case s.Image == "":
		return errors.New("docker: spec: image is required")
	case !validImageID(s.Image):
		// A name, tag or truncated id could resolve to something nobody checked.
		return errors.New("docker: spec: image must be a local image id (sha256:<64 lower hex>)")
	case !validUser(s.User):
		// An empty or named user means the image's own, which may be root.
		return errors.New("docker: spec: user must be non-root numeric uid:gid")
	case !validNetwork(s.Network):
		return errors.New("docker: spec: network must be one named operator network, never host/none/bridge/container:*")
	case s.MemoryBytes <= 0:
		return errors.New("docker: spec: memory must be positive")
	case s.NanoCPUs <= 0:
		return errors.New("docker: spec: cpus must be positive")
	case s.PidsLimit <= 0:
		return errors.New("docker: spec: pids limit must be positive")
	case !s.OneShot && s.MaxRestarts <= 0:
		// on-failure with 0 means unlimited restarts to the engine.
		return errors.New("docker: spec: max restarts must be positive")
	}
	if s.DataHostPath != "" && !s.NoData {
		// ":" and "," would let a path smuggle extra bind options or fields.
		if !strings.HasPrefix(s.DataHostPath, "/") || strings.ContainsAny(s.DataHostPath, ":,") {
			return errors.New("docker: spec: data host path must be absolute without ':' or ','")
		}
		if s.DataPath != "/data" {
			return errors.New("docker: spec: data path must be exactly /data")
		}
		if !validDataHostPath(s.DataHostPath) {
			return errors.New("docker: spec: data host path must not be a system path")
		}
	}
	return nil
}

func validImageID(id string) bool {
	hexpart, ok := strings.CutPrefix(id, "sha256:")
	if !ok || len(hexpart) != 64 {
		return false
	}
	for _, r := range hexpart {
		if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f') {
			return false
		}
	}
	return true
}

func validUser(u string) bool {
	uid, gid, ok := strings.Cut(u, ":")
	if !ok {
		return false
	}
	a, err1 := strconv.Atoi(uid)
	b, err2 := strconv.Atoi(gid)
	return err1 == nil && err2 == nil && a > 0 && b > 0 && a <= 1000000 && b <= 1000000 && strconv.Itoa(a) == uid && strconv.Itoa(b) == gid
}

func validNetwork(n string) bool {
	return n != "" && n != "host" && n != "none" && n != "bridge" && n != "default" && !strings.HasPrefix(n, "container:") && !strings.ContainsAny(n, ":/")
}

func validDataHostPath(p string) bool {
	clean := filepath.Clean(p)
	if resolved, err := filepath.EvalSymlinks(clean); err == nil {
		clean = resolved
	}
	if clean == "/" || clean == "." {
		return false
	}
	for _, sys := range []string{"/etc", "/proc", "/sys", "/dev", "/run", "/var/run", "/var/lib/docker", "/var/log", "/var/spool", "/root", "/boot", "/usr", "/bin", "/sbin", "/lib", "/lib64"} {
		if clean == sys || strings.HasPrefix(clean, sys+"/") {
			return false
		}
	}
	if clean == "/var" || clean == "/home" || clean == "/root" {
		return false
	}
	return true
}

func buildCreate(s runtime.Spec) createBody {
	network := s.Network
	hc := hostConfig{
		Privileged:     false,
		CapDrop:        []string{"ALL"},
		SecurityOpt:    []string{"no-new-privileges:true"},
		ReadonlyRootfs: true,
		Tmpfs:          map[string]string{"/tmp": "rw,noexec,nosuid,size=64m"},
		Memory:         s.MemoryBytes,
		MemorySwap:     s.MemoryBytes, // equal to Memory means no swap
		NanoCpus:       s.NanoCPUs,
		PidsLimit:      s.PidsLimit,
		RestartPolicy:  restartPolicy{Name: "on-failure", MaximumRetryCount: s.MaxRestarts},
		LogConfig: logConfig{Type: "json-file", Config: map[string]string{
			"max-size": "10m", "max-file": "3",
		}},
		NetworkMode: network,
	}
	if s.OneShot {
		// "no", not on-failure:0 — a zero retry count with on-failure means
		// unlimited restarts to the engine.
		hc.RestartPolicy = restartPolicy{Name: "no"}
	}
	if s.DataHostPath != "" && !s.NoData {
		hc.Binds = []string{filepath.Clean(s.DataHostPath) + ":" + s.DataPath + ":rw"}
	}
	return createBody{
		Image:       s.Image,
		Env:         s.Env,
		Cmd:         s.Cmd,
		Labels:      s.Labels,
		User:        s.User,
		StopTimeout: int(s.StopTimeout / time.Second),
		HostConfig:  hc,
	}
}

// Create makes a container and does not start it. It never pulls: the image
// is a local id, so a missing image is an error, not a download.
func (c *Client) Create(ctx context.Context, spec runtime.Spec) (string, error) {
	if err := validate(spec); err != nil {
		return "", err
	}
	body, err := json.Marshal(buildCreate(spec))
	if err != nil {
		return "", fmt.Errorf("docker: encode create: %w", err)
	}
	q := url.Values{"name": {spec.Name}}
	resp, err := c.do(ctx, c.timeout, http.MethodPost, "/containers/create?"+q.Encode(), body)
	if err != nil {
		return "", fmt.Errorf("docker: create %s: %w", spec.Name, err)
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusCreated:
		var out struct{ Id string }
		if err := json.NewDecoder(resp.Body).Decode(&out); err != nil || out.Id == "" {
			return "", fmt.Errorf("docker: create %s: unreadable response", spec.Name)
		}
		return out.Id, nil
	case http.StatusConflict:
		return "", fmt.Errorf("docker: create %s: %w", spec.Name, runtime.ErrConflict)
	case http.StatusNotFound:
		// A 404 on create is a missing image or a missing network; the
		// daemon's own message says which.
		if msg := daemonMessage(resp); msg != "" {
			return "", fmt.Errorf("docker: create %s: %s: %w", spec.Name, msg, runtime.ErrNotFound)
		}
		return "", fmt.Errorf("docker: create %s: image or network not found: %w", spec.Name, runtime.ErrNotFound)
	}
	return "", statusError("create "+spec.Name, resp)
}

// Start starts a container; already started is success.
func (c *Client) Start(ctx context.Context, id string) error {
	return c.simple(ctx, c.timeout, http.MethodPost, "/containers/"+url.PathEscape(id)+"/start", "start "+id,
		http.StatusNoContent, http.StatusNotModified)
}

// Stop asks the container to stop and has the daemon kill it after timeout.
// The request may legitimately take that long, so the client waits for it
// plus a margin rather than the ordinary timeout.
func (c *Client) Stop(ctx context.Context, id string, timeout time.Duration) error {
	secs := int(timeout / time.Second)
	if secs < 0 {
		secs = 0
	}
	path := "/containers/" + url.PathEscape(id) + "/stop?t=" + strconv.Itoa(secs)
	return c.simple(ctx, timeout+stopMargin, http.MethodPost, path, "stop "+id,
		http.StatusNoContent, http.StatusNotModified)
}

// Rename gives a container a new name (POST /containers/{id}/rename).
func (c *Client) Rename(ctx context.Context, id, name string) error {
	q := url.Values{"name": {name}}
	resp, err := c.do(ctx, c.timeout, http.MethodPost, "/containers/"+url.PathEscape(id)+"/rename?"+q.Encode(), nil)
	if err != nil {
		return fmt.Errorf("docker: rename %s: %w", id, err)
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusNoContent:
		return nil
	case http.StatusNotFound:
		return fmt.Errorf("docker: rename %s: %w", id, runtime.ErrNotFound)
	case http.StatusConflict:
		// The name is taken; the caller inspects what is there.
		return fmt.Errorf("docker: rename %s to %s: %w", id, name, runtime.ErrConflict)
	}
	return statusError("rename "+id, resp)
}

// Remove deletes a container (forcing, with its anonymous volumes).
func (c *Client) Remove(ctx context.Context, id string) error {
	return c.simple(ctx, c.timeout, http.MethodDelete, "/containers/"+url.PathEscape(id)+"?force=1&v=1", "remove "+id,
		http.StatusNoContent)
}

// simple runs a call whose success is a bare status and whose 404 is
// ErrNotFound.
func (c *Client) simple(ctx context.Context, timeout time.Duration, method, path, what string, ok ...int) error {
	resp, err := c.do(ctx, timeout, method, path, nil)
	if err != nil {
		return fmt.Errorf("docker: %s: %w", what, err)
	}
	defer resp.Body.Close()
	for _, s := range ok {
		if resp.StatusCode == s {
			return nil
		}
	}
	if resp.StatusCode == http.StatusNotFound {
		return fmt.Errorf("docker: %s: %w", what, runtime.ErrNotFound)
	}
	return statusError(what, resp)
}

// inspectJSON is the part of GET /containers/{id}/json we read.
type inspectJSON struct {
	ID           string
	Name         string
	Image        string
	RestartCount int
	State        struct {
		Status     string
		ExitCode   int
		OOMKilled  bool
		StartedAt  string
		FinishedAt string
	}
	Config struct {
		Labels map[string]string
		Env    []string
	}
	HostConfig struct{ Memory int64 }
}

// Inspect returns one container by name or id.
func (c *Client) Inspect(ctx context.Context, nameOrID string) (runtime.State, error) {
	what := "inspect " + nameOrID
	resp, err := c.do(ctx, c.timeout, http.MethodGet, "/containers/"+url.PathEscape(nameOrID)+"/json", nil)
	if err != nil {
		return runtime.State{}, fmt.Errorf("docker: %s: %w", what, err)
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		return runtime.State{}, fmt.Errorf("docker: %s: %w", what, runtime.ErrNotFound)
	default:
		return runtime.State{}, statusError(what, resp)
	}
	var j inspectJSON
	if err := json.NewDecoder(resp.Body).Decode(&j); err != nil {
		return runtime.State{}, fmt.Errorf("docker: %s: unreadable response: %w", what, err)
	}
	return runtime.State{
		ID:           j.ID,
		Name:         strings.TrimPrefix(j.Name, "/"),
		Image:        j.Image,
		Labels:       j.Config.Labels,
		Env:          j.Config.Env,
		Status:       j.State.Status,
		ExitCode:     j.State.ExitCode,
		OOMKilled:    j.State.OOMKilled,
		RestartCount: j.RestartCount,
		StartedAt:    parseTime(j.State.StartedAt),
		FinishedAt:   parseTime(j.State.FinishedAt),
		MemoryBytes:  j.HostConfig.Memory,
	}, nil
}

// List returns every container carrying label=value, in any state.
//
// The list endpoint's summary has no HostConfig.Memory, and the agent's memory
// budget needs it, so each hit is inspected. Correctness over speed: a host
// runs a handful of product containers.
func (c *Client) List(ctx context.Context, label, value string) ([]runtime.State, error) {
	filters, err := json.Marshal(map[string][]string{"label": {label + "=" + value}})
	if err != nil {
		return nil, fmt.Errorf("docker: encode filters: %w", err)
	}
	q := url.Values{"all": {"1"}, "filters": {string(filters)}}
	resp, err := c.do(ctx, c.timeout, http.MethodGet, "/containers/json?"+q.Encode(), nil)
	if err != nil {
		return nil, fmt.Errorf("docker: list: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, statusError("list", resp)
	}
	var items []struct{ Id string }
	if err := json.NewDecoder(resp.Body).Decode(&items); err != nil {
		return nil, fmt.Errorf("docker: list: unreadable response: %w", err)
	}
	out := make([]runtime.State, 0, len(items))
	for _, it := range items {
		st, err := c.Inspect(ctx, it.Id)
		if errors.Is(err, runtime.ErrNotFound) {
			continue // removed between the list and the inspect
		}
		if err != nil {
			return nil, err
		}
		out = append(out, st)
	}
	return out, nil
}

// Images lists the images on the machine.
func (c *Client) Images(ctx context.Context) ([]runtime.Image, error) {
	resp, err := c.do(ctx, c.timeout, http.MethodGet, "/images/json", nil)
	if err != nil {
		return nil, fmt.Errorf("docker: images: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, statusError("images", resp)
	}
	var items []struct {
		Id          string
		RepoDigests []string
	}
	if err := json.NewDecoder(resp.Body).Decode(&items); err != nil {
		return nil, fmt.Errorf("docker: images: unreadable response: %w", err)
	}
	out := make([]runtime.Image, 0, len(items))
	for _, it := range items {
		out = append(out, runtime.Image{ID: it.Id, RepoDigests: it.RepoDigests})
	}
	return out, nil
}

// do sends one request. A transport failure becomes ErrUnavailable unless the
// caller's own ctx ended, in which case that error is returned as it is: a
// cancelled caller is not a sick engine.
//
// The per-request timeout covers the whole exchange including the body read,
// so the cancel is tied to the response body and runs when it is closed.
func (c *Client) do(ctx context.Context, timeout time.Duration, method, path string, body []byte) (*http.Response, error) {
	rctx, cancel := context.WithTimeout(ctx, timeout)
	var rd io.Reader
	if body != nil {
		rd = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(rctx, method, c.base+"/"+apiVersion+path, rd)
	if err != nil {
		cancel()
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		cancel()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		// Only the cause's text is kept, never the request: its body holds
		// env secrets (G-35).
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return nil, errors.Join(runtime.ErrUnavailable, err)
	}
	resp.Body = &cancelBody{ReadCloser: resp.Body, cancel: cancel}
	return resp, nil
}

type cancelBody struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (b *cancelBody) Close() error {
	err := b.ReadCloser.Close()
	b.cancel()
	return err
}

// daemonMessage reads the daemon's "message" field, trimmed and capped.
func daemonMessage(resp *http.Response) string {
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrBody))
	var m struct{ Message string }
	_ = json.Unmarshal(raw, &m)
	msg := strings.TrimSpace(m.Message)
	if len(msg) > maxMessage {
		msg = msg[:maxMessage] + "..."
	}
	return msg
}

// statusError reports an unexpected status with the daemon's own message. It
// never includes the request, which can carry env values (G-35).
func statusError(what string, resp *http.Response) error {
	msg := daemonMessage(resp)
	if msg == "" {
		return fmt.Errorf("docker: %s: status %d", what, resp.StatusCode)
	}
	return fmt.Errorf("docker: %s: status %d: %s", what, resp.StatusCode, msg)
}

// parseTime reads the engine's RFC3339Nano stamps. "Never" is year 1 and
// becomes the zero time; anything unreadable is also zero.
func parseTime(s string) time.Time {
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil || t.Year() <= 1 {
		return time.Time{}
	}
	return t
}
