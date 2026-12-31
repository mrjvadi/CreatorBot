package outgoing

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"

	productv1 "github.com/mrjvadi/platform-contracts/product/v1"
)

func TestDirectDialRefusesInternalDestinations(t *testing.T) {
	for _, host := range []string{
		"127.0.0.1", "::1", "10.0.0.5", "172.16.0.5", "192.168.1.5",
		"169.254.169.254", "100.64.0.5", "fd00::5", "fe80::5",
		"224.0.0.5", "0.0.0.0", "::ffff:127.0.0.1", "192.0.2.5",
		"64:ff9b::a9fe:a9fe", "2002:7f00:1::1", "2001:db8::5", "fec0::5", "100::5",
	} {
		addr := host + ":443"
		if strings.Contains(host, ":") {
			addr = "[" + host + "]:443"
		}
		_, err := (Exit{}).dialDirect(context.Background(), "tcp", addr)
		if !errors.Is(err, ErrForbiddenDestination) {
			t.Errorf("%s: %v, want ErrForbiddenDestination", host, err)
		}
	}
}

func TestDirectDialRefusesMixedDNSAnswers(t *testing.T) {
	old := lookup
	t.Cleanup(func() { lookup = old })
	lookup = func(context.Context, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("93.184.216.34"), netip.MustParseAddr("127.0.0.1")}, nil
	}
	_, err := (Exit{}).dialDirect(context.Background(), "tcp", "panel.example:443")
	if !errors.Is(err, ErrForbiddenDestination) {
		t.Fatalf("mixed answer: %v", err)
	}
	// A name that resolves only inside is refused the same way.
	lookup = func(context.Context, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("169.254.169.254")}, nil
	}
	_, err = (Exit{}).dialDirect(context.Background(), "tcp", "metadata.example:80")
	if !errors.Is(err, ErrForbiddenDestination) {
		t.Fatalf("internal name: %v", err)
	}
}

func TestHostCIDRExceptionIsExplicitAndFailClosed(t *testing.T) {
	panel := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("panel"))
	}))
	defer panel.Close()

	// Without the host exception the loopback panel is refused distinctly.
	t.Setenv(productv1.EnvOutgoingURL, "")
	t.Setenv(productv1.EnvOutgoingAllowPrivateCIDRs, "")
	if _, err := get(FromEnv(), panel.URL); !errors.Is(err, ErrForbiddenDestination) {
		t.Fatalf("no exception: %v", err)
	}
	// With the exact loopback CIDR from the host environment it connects.
	t.Setenv(productv1.EnvOutgoingAllowPrivateCIDRs, "127.0.0.0/8,::1/128")
	if got, err := get(FromEnv(), panel.URL); err != nil || got != "panel" {
		t.Fatalf("with exception: %q %v", got, err)
	}
	// A malformed exception refuses everything instead of opening the guard.
	t.Setenv(productv1.EnvOutgoingAllowPrivateCIDRs, "not-a-cidr")
	if _, err := get(FromEnv(), panel.URL); !errors.Is(err, ErrForbiddenDestination) {
		t.Fatalf("malformed exception: %v", err)
	}
}
