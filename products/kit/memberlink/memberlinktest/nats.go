// Package memberlinktest is a fake ممبر bot over a real nats-server, for the
// tests of the bots that ask it (uploader, guardian). It is test support: no
// product code imports it.
package memberlinktest

import (
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/nats-io/nats.go"
)

// NATS starts a real nats-server on a free port for the test and returns its
// URL. The binary comes from PATH (devstack/check.sh puts it there) or the
// repository's devstack folder; without one the test fails, because a skipped
// link test proves nothing.
func NATS(t testing.TB) string {
	t.Helper()
	bin := binary(t)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	_ = l.Close()
	cmd := exec.Command(bin, "-a", "127.0.0.1", "-p", fmt.Sprint(port))
	cmd.Stdout, cmd.Stderr = io.Discard, io.Discard
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	url := fmt.Sprintf("nats://127.0.0.1:%d", port)
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if c, err := nats.Connect(url); err == nil {
			c.Close()
			return url
		}
	}
	t.Fatal("nats-server did not come up")
	return ""
}

// Connect opens a connection that closes with the test.
func Connect(t testing.TB, url string) *nats.Conn {
	t.Helper()
	c, err := nats.Connect(url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)
	return c
}

func binary(t testing.TB) string {
	t.Helper()
	if p, err := exec.LookPath("nats-server"); err == nil {
		return p
	}
	wd, _ := os.Getwd()
	for dir := wd; dir != filepath.Dir(dir); dir = filepath.Dir(dir) {
		p := filepath.Join(dir, "devstack/deploy-prod/.build/redesign/natsbin/nats-server")
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	t.Fatal("no nats-server on PATH or in devstack/deploy-prod/.build/redesign/natsbin")
	return ""
}
