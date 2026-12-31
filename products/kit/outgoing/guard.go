package outgoing

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"os"
	"strings"
	"time"

	productv1 "github.com/mrjvadi/platform-contracts/product/v1"
)

// ErrForbiddenDestination means the address a customer named resolves to a
// destination a product may never reach directly: loopback, private,
// link-local (cloud metadata), CGNAT, documentation, NAT64/6to4/Teredo
// translation, multicast or unspecified. It is distinct from ErrNoExit and
// from a panel that does not answer, so the owner is told the real reason.
var ErrForbiddenDestination = errors.New("outgoing: that address is not a public destination")

// allowFromEnv reads the host-only CIDR exception. A malformed value fails
// closed: every direct connection is refused until the host fixes it.
func allowFromEnv() (allow []netip.Prefix, broken bool) {
	raw := strings.TrimSpace(os.Getenv(productv1.EnvOutgoingAllowPrivateCIDRs))
	if raw == "" {
		return nil, false
	}
	for _, part := range strings.Split(raw, ",") {
		p, err := netip.ParsePrefix(strings.TrimSpace(part))
		if err != nil {
			return nil, true
		}
		allow = append(allow, p.Masked())
	}
	slog.Default().Warn("outgoing: private destinations allowed by host exception",
		"cidrs", raw)
	return allow, false
}

// publicDestination reports whether ip may be reached directly.
func publicDestination(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.IsValid() || ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() ||
		ip.IsLinkLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified() ||
		!ip.IsGlobalUnicast() {
		return false
	}
	// Translation and documentation ranges IsGlobalUnicast does not exclude:
	// reaching them would let a name smuggle an inner IPv4 destination.
	for _, p := range []string{
		"64:ff9b::/96", "64:ff9b:1::/48", // NAT64
		"2002::/16",                                         // 6to4
		"2001::/32",                                         // Teredo
		"192.0.2.0/24", "198.51.100.0/24", "203.0.113.0/24", // documentation
		"198.18.0.0/15", // benchmarking
		"240.0.0.0/4",   // reserved
		"100.64.0.0/10", // CGNAT (also IsPrivate, kept explicit)
		"2001:db8::/32", // IPv6 documentation
		"fec0::/10",     // site-local, deprecated
		"100::/64",      // discard-only
	} {
		if netip.MustParsePrefix(p).Contains(ip) {
			return false
		}
	}
	return true
}

func (e Exit) allowed(ip netip.Addr) bool {
	if publicDestination(ip) {
		return true
	}
	for _, p := range e.allow {
		if p.Contains(ip.Unmap()) {
			return true
		}
	}
	return false
}

// lookup resolves host once; tests replace it.
var lookup = func(ctx context.Context, host string) ([]netip.Addr, error) {
	addrs, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil {
		return nil, err
	}
	out := make([]netip.Addr, 0, len(addrs))
	for _, a := range addrs {
		if ip, ok := netip.AddrFromSlice(a.IP); ok {
			out = append(out, ip)
		}
	}
	return out, nil
}

// dialDirect is the guarded dialer for direct mode. It resolves the name
// once, refuses the whole connection if any answer is a forbidden
// destination (a mixed answer is a rebinding attempt, not a choice), and
// dials only a validated address, so DNS cannot change its answer between
// the check and the connection. The transport still uses the original host
// name for TLS SNI and certificate verification.
func (e Exit) dialDirect(ctx context.Context, network, address string) (net.Conn, error) {
	if e.allowBroken {
		return nil, ErrForbiddenDestination
	}
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	var ips []netip.Addr
	if ip, err := netip.ParseAddr(host); err == nil {
		ips = []netip.Addr{ip}
	} else {
		if ips, err = lookup(ctx, host); err != nil {
			return nil, err
		}
	}
	if len(ips) == 0 {
		return nil, fmt.Errorf("outgoing: no address for %s", host)
	}
	for _, ip := range ips {
		if !e.allowed(ip) {
			return nil, ErrForbiddenDestination
		}
	}
	d := net.Dialer{Timeout: 15 * time.Second}
	var lastErr error
	for _, ip := range ips {
		conn, err := d.DialContext(ctx, network, net.JoinHostPort(ip.Unmap().String(), port))
		if err == nil {
			return conn, nil
		}
		lastErr = err
	}
	return nil, lastErr
}
