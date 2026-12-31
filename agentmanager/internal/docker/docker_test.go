package docker

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mrjvadi/agentmanager/internal/runtime"
)

const imgID = "sha256:8b9f712ae214aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

func goodSpec() runtime.Spec {
	return runtime.Spec{
		Name:         "inst-1",
		Image:        imgID,
		Env:          []string{"TOKEN=supersecret"},
		Labels:       map[string]string{"platform.managed": "true"},
		User:         "65532:65532",
		MemoryBytes:  128 << 20,
		NanoCPUs:     500_000_000,
		PidsLimit:    64,
		Network:      "agentnet",
		DataHostPath: "/srv/data/inst-1",
		DataPath:     "/data",
		MaxRestarts:  3,
		StopTimeout:  20 * time.Second,
	}
}

func newClient(t *testing.T, h http.HandlerFunc) *Client {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	c, err := New(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestNewHosts(t *testing.T) {
	for _, h := range []string{"", "unix:///x.sock", "tcp://proxy:2375", "http://proxy:2375"} {
		if _, err := New(h); err != nil {
			t.Errorf("New(%q): %v", h, err)
		}
	}
	for _, h := range []string{"ftp://x", "https://x", "unix://", "tcp://", "nonsense"} {
		if _, err := New(h); err == nil {
			t.Errorf("New(%q) should fail", h)
		}
	}
}

func TestCreateRequest(t *testing.T) {
	var gotPath string
	var raw []byte
	c := newClient(t, func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.RequestURI()
		raw, _ = io.ReadAll(r.Body)
		w.WriteHeader(201)
		io.WriteString(w, `{"Id":"abc123"}`)
	})
	id, err := c.Create(context.Background(), goodSpec())
	if err != nil || id != "abc123" {
		t.Fatalf("Create = %q, %v", id, err)
	}
	if gotPath != "/v1.44/containers/create?name=inst-1" {
		t.Errorf("path = %q", gotPath)
	}
	var b map[string]any
	if err := json.Unmarshal(raw, &b); err != nil {
		t.Fatal(err)
	}
	if b["Image"] != imgID || b["User"] != "65532:65532" || b["StopTimeout"] != float64(20) {
		t.Errorf("top level: %v", b)
	}
	hc := b["HostConfig"].(map[string]any)
	eq := func(k string, want any) {
		t.Helper()
		got, _ := json.Marshal(hc[k])
		w, _ := json.Marshal(want)
		if string(got) != string(w) {
			t.Errorf("HostConfig.%s = %s, want %s", k, got, w)
		}
	}
	eq("Privileged", false)
	eq("CapDrop", []string{"ALL"})
	eq("SecurityOpt", []string{"no-new-privileges:true"})
	eq("ReadonlyRootfs", true)
	eq("Tmpfs", map[string]string{"/tmp": "rw,noexec,nosuid,size=64m"})
	eq("Memory", 128<<20)
	eq("MemorySwap", 128<<20)
	eq("NanoCpus", 500_000_000)
	eq("PidsLimit", 64)
	eq("RestartPolicy", map[string]any{"Name": "on-failure", "MaximumRetryCount": 3})
	eq("LogConfig", map[string]any{"Type": "json-file", "Config": map[string]string{"max-size": "10m", "max-file": "3"}})
	eq("Binds", []string{"/srv/data/inst-1:/data:rw"})
	eq("NetworkMode", "agentnet")
	for _, k := range []string{"PortBindings", "PublishAllPorts"} {
		if _, ok := hc[k]; ok {
			t.Errorf("HostConfig has %s", k)
		}
	}
}

func TestCreateDefaults(t *testing.T) {
	var hc map[string]any
	c := newClient(t, func(w http.ResponseWriter, r *http.Request) {
		var b map[string]any
		json.NewDecoder(r.Body).Decode(&b)
		hc = b["HostConfig"].(map[string]any)
		w.WriteHeader(201)
		io.WriteString(w, `{"Id":"x"}`)
	})
	s := goodSpec()
	s.DataHostPath, s.DataPath = "", ""
	if _, err := c.Create(context.Background(), s); err != nil {
		t.Fatal(err)
	}
	if hc["NetworkMode"] != "agentnet" {
		t.Errorf("network = %v", hc["NetworkMode"])
	}
	if _, ok := hc["Binds"]; ok {
		t.Error("Binds present without a data dir")
	}
}

func TestCreateRefusesBadSpec(t *testing.T) {
	c := newClient(t, func(w http.ResponseWriter, r *http.Request) {
		t.Error("a bad spec reached the daemon")
	})
	cases := map[string]func(*runtime.Spec){
		"no name":        func(s *runtime.Spec) { s.Name = "" },
		"image by name":  func(s *runtime.Spec) { s.Image = "nats:2.10-alpine" },
		"no image":       func(s *runtime.Spec) { s.Image = "" },
		"no user":        func(s *runtime.Spec) { s.User = "" },
		"zero memory":    func(s *runtime.Spec) { s.MemoryBytes = 0 },
		"zero cpu":       func(s *runtime.Spec) { s.NanoCPUs = 0 },
		"zero pids":      func(s *runtime.Spec) { s.PidsLimit = 0 },
		"relative host":  func(s *runtime.Spec) { s.DataHostPath = "data/x" },
		"colon in host":  func(s *runtime.Spec) { s.DataHostPath = "/a:/etc" },
		"comma in host":  func(s *runtime.Spec) { s.DataHostPath = "/a,b" },
		"relative data":  func(s *runtime.Spec) { s.DataPath = "data" },
		"empty datapath": func(s *runtime.Spec) { s.DataPath = "" },
		"root user":      func(s *runtime.Spec) { s.User = "0:0" },
		"named user":     func(s *runtime.Spec) { s.User = "root" },
		"host network":   func(s *runtime.Spec) { s.Network = "host" },
		"bridge network": func(s *runtime.Spec) { s.Network = "bridge" },
		"empty network":  func(s *runtime.Spec) { s.Network = "" },
		"short image id": func(s *runtime.Spec) { s.Image = "sha256:aa" },
		"etc datapath":   func(s *runtime.Spec) { s.DataPath = "/etc" },
		"socket bind":    func(s *runtime.Spec) { s.DataHostPath = "/var/run" },
		"zero restarts":  func(s *runtime.Spec) { s.MaxRestarts = 0 },
	}
	for name, mut := range cases {
		s := goodSpec()
		mut(&s)
		_, err := c.Create(context.Background(), s)
		if err == nil {
			t.Errorf("%s: accepted", name)
			continue
		}
		if errors.Is(err, runtime.ErrConflict) || errors.Is(err, runtime.ErrNotFound) || errors.Is(err, runtime.ErrUnavailable) {
			t.Errorf("%s: spec error wrongly typed: %v", name, err)
		}
	}
}

func TestStatusMapping(t *testing.T) {
	status := 0
	c := newClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(status)
		io.WriteString(w, `{"message":"boom from daemon"}`)
	})
	ctx := context.Background()

	status = 409
	if _, err := c.Create(ctx, goodSpec()); !errors.Is(err, runtime.ErrConflict) {
		t.Errorf("409: %v", err)
	}
	status = 404
	_, err := c.Create(ctx, goodSpec())
	if !errors.Is(err, runtime.ErrNotFound) || !strings.Contains(err.Error(), "boom from daemon") {
		t.Errorf("create 404 should carry the daemon message: %v", err)
	}
	if err := c.Remove(ctx, "x"); !errors.Is(err, runtime.ErrNotFound) {
		t.Errorf("remove 404: %v", err)
	}
	if _, err := c.Inspect(ctx, "x"); !errors.Is(err, runtime.ErrNotFound) {
		t.Errorf("inspect 404: %v", err)
	}
	status = 304
	if err := c.Start(ctx, "x"); err != nil {
		t.Errorf("start 304: %v", err)
	}
	if err := c.Stop(ctx, "x", time.Second); err != nil {
		t.Errorf("stop 304: %v", err)
	}
	status = 204
	if err := c.Start(ctx, "x"); err != nil {
		t.Errorf("start 204: %v", err)
	}
	if err := c.Remove(ctx, "x"); err != nil {
		t.Errorf("remove 204: %v", err)
	}
	status = 500
	err = c.Start(ctx, "x")
	if err == nil || !strings.Contains(err.Error(), "500") || !strings.Contains(err.Error(), "boom from daemon") {
		t.Errorf("start 500: %v", err)
	}
}

func TestStopAndRemoveRequests(t *testing.T) {
	var got []string
	c := newClient(t, func(w http.ResponseWriter, r *http.Request) {
		got = append(got, r.Method+" "+r.URL.RequestURI())
		w.WriteHeader(204)
	})
	ctx := context.Background()
	c.Start(ctx, "abc")
	c.Stop(ctx, "abc", 5*time.Second)
	c.Remove(ctx, "abc")
	want := []string{
		"POST /v1.44/containers/abc/start",
		"POST /v1.44/containers/abc/stop?t=5",
		"DELETE /v1.44/containers/abc?force=1&v=1",
	}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("got %v", got)
	}
}

func TestUnavailable(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	url := srv.URL
	srv.Close()
	c, _ := New(url)
	ctx := context.Background()
	if _, err := c.Inspect(ctx, "x"); !errors.Is(err, runtime.ErrUnavailable) {
		t.Errorf("dead server: %v", err)
	}
	if _, err := c.Create(ctx, goodSpec()); !errors.Is(err, runtime.ErrUnavailable) {
		t.Errorf("dead server create: %v", err)
	}
	// EOF before any response is also the engine being unavailable.
	eof := newClient(t, func(w http.ResponseWriter, r *http.Request) {
		conn, _, _ := w.(http.Hijacker).Hijack()
		conn.Close()
	})
	if _, err := eof.Images(ctx); !errors.Is(err, runtime.ErrUnavailable) {
		t.Errorf("eof: %v", err)
	}
	// A cancelled caller is not an unavailable engine.
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := c.Inspect(cctx, "x"); errors.Is(err, runtime.ErrUnavailable) || !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: %v", err)
	}
}

func TestListAndInspectMapping(t *testing.T) {
	var listURI string
	c := newClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/v1.44/containers/json":
			listURI = r.URL.RawQuery
			io.WriteString(w, `[{"Id":"c1"},{"Id":"c2"},{"Id":"gone"}]`)
		case r.URL.Path == "/v1.44/containers/c1/json":
			io.WriteString(w, `{"Id":"c1","Name":"/inst-1","Image":"sha256:aa","RestartCount":2,
			"State":{"Status":"running","ExitCode":0,"OOMKilled":false,"StartedAt":"2026-10-30T10:00:00.123456789Z","FinishedAt":"0001-01-01T00:00:00Z"},
			"Config":{"Labels":{"platform.managed":"true"},"Env":["A=1","PRODUCT_PUBLIC_URL=https://x.example.com"]},"HostConfig":{"Memory":134217728}}`)
		case r.URL.Path == "/v1.44/containers/c2/json":
			io.WriteString(w, `{"Id":"c2","Name":"/inst-2","Image":"sha256:bb",
			"State":{"Status":"created","StartedAt":"0001-01-01T00:00:00Z","FinishedAt":"0001-01-01T00:00:00Z"},
			"Config":{"Labels":{"platform.managed":"true"}},"HostConfig":{"Memory":1}}`)
		default:
			w.WriteHeader(404)
		}
	})
	got, err := c.List(context.Background(), "platform.managed", "true")
	if err != nil {
		t.Fatal(err)
	}
	if want := "all=1&filters=%7B%22label%22%3A%5B%22platform.managed%3Dtrue%22%5D%7D"; listURI != want {
		t.Errorf("query = %q\nwant    %q", listURI, want)
	}
	if len(got) != 2 {
		t.Fatalf("got %d states", len(got))
	}
	a, b := got[0], got[1]
	if a.Name != "inst-1" || a.Status != "running" || a.RestartCount != 2 || a.MemoryBytes != 134217728 ||
		a.Image != "sha256:aa" || a.Labels["platform.managed"] != "true" {
		t.Errorf("a = %+v", a)
	}
	if len(a.Env) != 2 || a.Env[1] != "PRODUCT_PUBLIC_URL=https://x.example.com" {
		t.Errorf("a env = %v", a.Env)
	}
	if a.StartedAt.IsZero() || a.StartedAt.Nanosecond() != 123456789 || !a.FinishedAt.IsZero() {
		t.Errorf("a times = %v %v", a.StartedAt, a.FinishedAt)
	}
	if b.Status != "created" || !b.StartedAt.IsZero() || !b.FinishedAt.IsZero() {
		t.Errorf("b = %+v", b)
	}
}

func TestImages(t *testing.T) {
	c := newClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1.44/images/json" {
			t.Errorf("path %s", r.URL.Path)
		}
		io.WriteString(w, `[{"Id":"sha256:aa","RepoDigests":["nats@sha256:11"]},{"Id":"sha256:bb","RepoDigests":null}]`)
	})
	imgs, err := c.Images(context.Background())
	if err != nil || len(imgs) != 2 || imgs[0].RepoDigests[0] != "nats@sha256:11" || imgs[1].ID != "sha256:bb" {
		t.Errorf("%+v %v", imgs, err)
	}
}

func TestErrorNeverHoldsEnv(t *testing.T) {
	c := newClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(500)
		io.WriteString(w, `{"message":"daemon exploded"}`)
	})
	_, err := c.Create(context.Background(), goodSpec())
	if err == nil {
		t.Fatal("want error")
	}
	if strings.Contains(err.Error(), "supersecret") || strings.Contains(err.Error(), "TOKEN") {
		t.Errorf("error leaks env: %v", err)
	}
	// The same must hold when the connection fails.
	srv := httptest.NewServer(http.NotFoundHandler())
	u := srv.URL
	srv.Close()
	dead, _ := New(u)
	_, err = dead.Create(context.Background(), goodSpec())
	if err == nil || strings.Contains(err.Error(), "supersecret") {
		t.Errorf("dead: %v", err)
	}
}

func TestUnixSocket(t *testing.T) {
	sock := filepath.Join(t.TempDir(), "d.sock")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Skip("cannot listen on unix socket:", err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1.44/images/json" {
			t.Errorf("path %s", r.URL.Path)
		}
		io.WriteString(w, `[{"Id":"sha256:aa"}]`)
	})}
	go srv.Serve(l)
	t.Cleanup(func() { srv.Close() })
	c, err := New("unix://" + sock)
	if err != nil {
		t.Fatal(err)
	}
	imgs, err := c.Images(context.Background())
	if err != nil || len(imgs) != 1 {
		t.Fatalf("%v %v", imgs, err)
	}
}

func TestCreate404NamesWhatIsMissing(t *testing.T) {
	body := `{"message":"network pn not found"}`
	c := newClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(404)
		io.WriteString(w, body)
	})
	_, err := c.Create(context.Background(), goodSpec())
	if !errors.Is(err, runtime.ErrNotFound) || !strings.Contains(err.Error(), "network pn not found") {
		t.Errorf("network 404: %v", err)
	}
	if strings.Contains(err.Error(), "is not on this machine") {
		t.Errorf("old image-only wording leaked: %v", err)
	}
	body = ``
	_, err = c.Create(context.Background(), goodSpec())
	if !errors.Is(err, runtime.ErrNotFound) || !strings.Contains(err.Error(), "image or network") {
		t.Errorf("empty-message 404: %v", err)
	}
}

func TestRenameRequestAndErrors(t *testing.T) {
	var got []string
	status := 204
	c := newClient(t, func(w http.ResponseWriter, r *http.Request) {
		got = append(got, r.Method+" "+r.URL.RequestURI())
		w.WriteHeader(status)
		if status >= 400 {
			io.WriteString(w, `{"message":"Conflict. The container name \"/x\" is already in use"}`)
		}
	})
	ctx := context.Background()
	if err := c.Rename(ctx, "abc", "inst-1-prev"); err != nil {
		t.Fatal(err)
	}
	if want := "POST /v1.44/containers/abc/rename?name=inst-1-prev"; len(got) != 1 || got[0] != want {
		t.Errorf("got %v, want %q", got, want)
	}
	status = 404
	if err := c.Rename(ctx, "abc", "x"); !errors.Is(err, runtime.ErrNotFound) {
		t.Errorf("404: %v", err)
	}
	status = 409
	if err := c.Rename(ctx, "abc", "x"); !errors.Is(err, runtime.ErrConflict) {
		t.Errorf("409: %v", err)
	}
	status = 500
	err := c.Rename(ctx, "abc", "x")
	if err == nil || errors.Is(err, runtime.ErrNotFound) || errors.Is(err, runtime.ErrConflict) {
		t.Errorf("500: %v", err)
	}
	// The new name travels as a query value, escaped.
	status = 204
	got = nil
	_ = c.Rename(ctx, "abc", "a b&c=d")
	if len(got) != 1 || !strings.Contains(got[0], "name=a+b%26c%3Dd") {
		t.Errorf("name not escaped: %v", got)
	}
}

// A job: the command replaces the image's CMD, the restart policy is "no"
// (on-failure with a count of 0 means forever to the engine), and no data
// directory is bound even if one is set.
func TestCreateOneShotJobSpec(t *testing.T) {
	var raw []byte
	c := newClient(t, func(w http.ResponseWriter, r *http.Request) {
		raw, _ = io.ReadAll(r.Body)
		w.WriteHeader(201)
		io.WriteString(w, `{"Id":"job1"}`)
	})
	s := goodSpec()
	s.Name, s.Cmd, s.OneShot, s.NoData, s.MaxRestarts = "job-1", []string{"migrate"}, true, true, 0
	if _, err := c.Create(context.Background(), s); err != nil {
		t.Fatal(err)
	}
	var b struct {
		Cmd        []string
		HostConfig struct {
			RestartPolicy struct {
				Name              string
				MaximumRetryCount int
			}
			Binds          []string
			CapDrop        []string
			ReadonlyRootfs bool
			Privileged     bool
		}
	}
	if err := json.Unmarshal(raw, &b); err != nil {
		t.Fatal(err)
	}
	if len(b.Cmd) != 1 || b.Cmd[0] != "migrate" {
		t.Errorf("Cmd = %v", b.Cmd)
	}
	if b.HostConfig.RestartPolicy.Name != "no" || b.HostConfig.RestartPolicy.MaximumRetryCount != 0 {
		t.Errorf("RestartPolicy = %+v", b.HostConfig.RestartPolicy)
	}
	if len(b.HostConfig.Binds) != 0 {
		t.Errorf("Binds = %v", b.HostConfig.Binds)
	}
	// The template is the same as for an instance.
	if b.HostConfig.Privileged || !b.HostConfig.ReadonlyRootfs || len(b.HostConfig.CapDrop) != 1 || b.HostConfig.CapDrop[0] != "ALL" {
		t.Errorf("hardening lost: %+v", b.HostConfig)
	}

	// An ordinary instance has neither.
	raw = nil
	if _, err := c.Create(context.Background(), goodSpec()); err != nil {
		t.Fatal(err)
	}
	var plain map[string]any
	_ = json.Unmarshal(raw, &plain)
	if _, ok := plain["Cmd"]; ok {
		t.Error("an instance has a Cmd")
	}
	rp := plain["HostConfig"].(map[string]any)["RestartPolicy"].(map[string]any)
	if rp["Name"] != "on-failure" || len(plain["HostConfig"].(map[string]any)["Binds"].([]any)) != 1 {
		t.Errorf("instance template changed: %v", plain["HostConfig"])
	}
}

// NoData skips the data-path validation too: a job has no data directory.
func TestNoDataIgnoresTheDataPath(t *testing.T) {
	c := newClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(201)
		io.WriteString(w, `{"Id":"x"}`)
	})
	s := goodSpec()
	s.NoData, s.DataHostPath = true, "relative,bad"
	if _, err := c.Create(context.Background(), s); err != nil {
		t.Errorf("NoData with an unused bad path: %v", err)
	}
	s.NoData = false
	if _, err := c.Create(context.Background(), s); err == nil {
		t.Error("a bad data path was accepted for an instance")
	}
}
