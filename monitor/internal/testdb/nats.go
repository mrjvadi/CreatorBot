package testdb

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

const serverIn = "devstack/deploy-prod/.build/redesign/natsbin/nats-server"

// NATS starts a real nats-server on a free port and returns its URL. Without
// a binary the test fails: a skipped link test proves nothing.
func NATS(t testing.TB) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	_ = l.Close()
	cmd := exec.Command(binary(t), "-a", "127.0.0.1", "-p", fmt.Sprint(port)) //nolint:gosec // the test binary this repository ships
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

func binary(t testing.TB) string {
	t.Helper()
	if p, err := exec.LookPath("nats-server"); err == nil {
		return p
	}
	wd, _ := os.Getwd()
	for dir := wd; dir != filepath.Dir(dir); dir = filepath.Dir(dir) {
		if p := filepath.Join(dir, serverIn); exists(p) {
			return p
		}
	}
	t.Fatal("no nats-server on PATH or in " + serverIn)
	return ""
}

func exists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}
