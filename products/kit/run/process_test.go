package run

import (
	"context"
	"errors"
	"net"
	"net/http"
	"syscall"
	"testing"
	"time"

	productv1 "github.com/mrjvadi/platform-contracts/product/v1"
)

func freeAddr(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().String()
}

func setInstance(t *testing.T, health string) {
	t.Helper()
	t.Setenv(productv1.EnvInstanceID, "i1")
	t.Setenv(productv1.EnvProduct, "kit")
	t.Setenv(productv1.EnvVersion, "1")
	t.Setenv(productv1.EnvOwner, "user:5")
	t.Setenv(productv1.EnvHealthAddr, health)
	t.Setenv(productv1.EnvDataDir, t.TempDir())
	t.Setenv(productv1.EnvSubscription, "s1")
}

func healthStatus(t *testing.T, addr string) int {
	t.Helper()
	resp, err := http.Get("http://" + addr + productv1.HealthPath)
	if err != nil {
		return 0
	}
	defer resp.Body.Close()
	return resp.StatusCode
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for " + what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestMainServesHealthRunsItsLoopsAndStopsOnSIGTERM(t *testing.T) {
	addr := freeAddr(t)
	setInstance(t, addr)
	var loopEnded, closed bool
	code := make(chan int, 1)
	go func() {
		code <- Main(quiet, Options{Version: "t"}, func(p *Process) error {
			p.Cleanup(func() { closed = true })
			p.Loops.Go(func() { <-p.Ctx.Done(); loopEnded = true })
			p.Ready(func(context.Context) error { return nil })
			return nil
		})
	}()
	waitFor(t, "health ok", func() bool { return healthStatus(t, addr) == http.StatusOK })
	if err := syscall.Kill(syscall.Getpid(), syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	select {
	case c := <-code:
		if c != productv1.ExitOK || !loopEnded || !closed {
			t.Fatalf("code %d, loop ended %v, closed %v", c, loopEnded, closed)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("did not stop")
	}
}

func TestMainReturnsTheCodeOfTheErrorWireFailedWith(t *testing.T) {
	setInstance(t, freeAddr(t))
	closed := false
	got := Main(quiet, Options{}, func(p *Process) error {
		p.Cleanup(func() { closed = true })
		return Fail(productv1.ExitConfigInvalid, errors.New("bad"))
	})
	if got != productv1.ExitConfigInvalid || !closed {
		t.Fatalf("code %d, closed %v", got, closed)
	}
}

func TestMainWithoutAnInstanceIsAFinalConfigurationError(t *testing.T) {
	t.Setenv(productv1.EnvInstanceID, "")
	if got := Main(quiet, Options{}, func(*Process) error { return nil }); got != productv1.ExitConfigInvalid {
		t.Fatalf("code %d", got)
	}
}

func TestACrashedAdminServerStopsTheProcess(t *testing.T) {
	setInstance(t, freeAddr(t))
	t.Setenv(productv1.EnvAdminAddr, "256.0.0.1:1") // cannot be bound
	got := make(chan int, 1)
	go func() {
		got <- Main(quiet, Options{}, func(p *Process) error {
			p.Admin(http.NotFoundHandler())
			return nil
		})
	}()
	select {
	case c := <-got:
		if c != productv1.ExitOK {
			t.Fatalf("code %d", c)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a dead admin server left the process running")
	}
}

// A product with no public address serves nothing and is told so.
func TestPublicWithoutAnAddressServesNothing(t *testing.T) {
	p := &Process{}
	if p.Public(http.NotFoundHandler()) {
		t.Fatal("served without PRODUCT_PUBLIC_ADDR")
	}
}
