//go:build netproof

// Package netproof shows on a real Docker engine what the restricted network
// of deploy/compose.restricted.yml lets an instance reach. It makes and
// removes its own zz-edge-net-* containers and networks:
//
//	go test -tags netproof ./netproof/ -v
//
// NETPROOF_IMAGE is any local image with a filesystem (no pull is made).
package netproof

import (
	"encoding/json"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const (
	restricted = "zz-edge-net-restricted"
	outside    = "zz-edge-net-outside"
	service    = "zz-edge-net-service"
	stranger   = "zz-edge-net-stranger"
	subnet     = "10.214.77.0/24"
	gateway    = "10.214.77.1"
)

func docker(t *testing.T, args ...string) string {
	t.Helper()
	out, err := exec.Command("docker", args...).CombinedOutput()
	if err != nil {
		t.Fatalf("docker %s: %v\n%s", args[0], err, out)
	}
	return strings.TrimSpace(string(out))
}

func cleanup() {
	_ = exec.Command("docker", "rm", "-f", service, stranger).Run()
	_ = exec.Command("docker", "network", "rm", restricted, outside).Run()
}

func build(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "probe")
	cmd := exec.Command("go", "build", "-tags", "netproof", "-o", bin, "./probe")
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build probe: %v\n%s", err, out)
	}
	return bin
}

// hostListener is a service of the host itself, on every address it has.
func hostListener(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", ":0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			_, _ = c.Write([]byte("hello"))
			_ = c.Close()
		}
	}()
	_, port, err := net.SplitHostPort(ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	return port
}

// hostAddresses are the host's own addresses an instance might try, with the
// restricted bridge's link-local one reached through the container's eth0.
func hostAddresses(t *testing.T, port string) []string {
	t.Helper()
	out := []string{"tcp:" + net.JoinHostPort(gateway, port)}
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok && !n.IP.IsLoopback() && !n.IP.IsLinkLocalUnicast() {
			out = append(out, "tcp:"+net.JoinHostPort(n.IP.String(), port))
		}
	}
	id := docker(t, "network", "inspect", "-f", "{{.Id}}", restricted)
	if bridge, err := net.InterfaceByName("br-" + id[:12]); err == nil {
		local, _ := bridge.Addrs()
		for _, a := range local {
			if n, ok := a.(*net.IPNet); ok {
				t.Logf("the bridge has the address %s", n.IP)
				if n.IP.IsLinkLocalUnicast() {
					out = append(out, "tcp:["+n.IP.String()+"%eth0]:"+port)
				}
			}
		}
	}
	return out
}

func TestAnInstanceOnTheRestrictedNetworkReachesOnlyWhatIsThere(t *testing.T) {
	image := os.Getenv("NETPROOF_IMAGE")
	if image == "" {
		image = "postgres:17-alpine"
	}
	bin := build(t)
	cleanup()
	t.Cleanup(cleanup)
	docker(t, "network", "create", "--internal", "--subnet", subnet,
		"-o", "com.docker.network.bridge.gateway_mode_ipv4=isolated", restricted)
	docker(t, "network", "create", outside)
	run := []string{"run", "--pull", "never", "-v", bin + ":/probe:ro", "--entrypoint", "/probe"}
	start := func(name, network string, args ...string) {
		docker(t, append(append(append([]string{}, run...), "-d", "--name", name, "--network", network, image), args...)...)
	}
	// A platform service: on both networks, one port open and one guarded.
	start(service, outside, "serve", ":7000", ":7001", subnet)
	docker(t, "network", "connect", restricted, service)
	start(stranger, outside, "serve", ":7000", ":7001", "")
	address := func(name, network string) string {
		return docker(t, "inspect", "-f", `{{(index .NetworkSettings.Networks "`+network+`").IPAddress}}`, name)
	}

	allowed := []string{"tcp:" + service + ":7000"}
	forbidden := []string{
		"tcp:" + net.JoinHostPort(address(stranger, outside), "7000"),
		"tcp:" + net.JoinHostPort(address(service, outside), "7000"),
		"tcp:1.1.1.1:443", "tcp:[2606:4700:4700::1111]:443",
		"ip:api.telegram.org", "ip:example.com",
		"dns:1.1.1.1:53", "dns:" + gateway + ":53", "dns:127.0.0.11:53",
	}
	forbidden = append(forbidden, hostAddresses(t, hostListener(t))...)
	guarded := "tcp:" + service + ":7001"

	args := append(append([]string{}, run...), "--rm", "--network", restricted, image, "try", guarded)
	raw := docker(t, append(append(args, allowed...), forbidden...)...)
	got := map[string]string{}
	if err := json.Unmarshal([]byte(raw), &got); err != nil {
		t.Fatalf("%v: %s", err, raw)
	}
	t.Log(raw)
	for _, what := range allowed {
		if got[what] != "hello" {
			t.Errorf("%s: %s, want hello", what, got[what])
		}
	}
	for _, what := range forbidden {
		if r := got[what]; r != "unreachable" && r != "unresolved" && !strings.HasPrefix(r, "refused") {
			t.Errorf("%s: %s, want no way there", what, r)
		}
	}
	if got[guarded] != "connected, told nothing" {
		t.Errorf("the guarded port said %q", got[guarded])
	}
	if got["ipv6"] != "" {
		t.Errorf("the instance has IPv6 addresses: %s", got["ipv6"])
	}
}
