// Package netguard guards outgoing connections to addresses somebody else
// named: a dialer that connects to public addresses on allowed ports and
// nowhere else, the HTTP client built on it, and a forward proxy for a
// browser confined to it.
package netguard

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"strconv"
	"time"
)

var (
	// ErrForbidden is an address, port or scheme that may not be reached.
	ErrForbidden = errors.New("netguard: that address is not allowed")
	// ErrResolve is a name that has no address.
	ErrResolve = errors.New("netguard: the name did not resolve")
)

// Resolver looks names up; net.DefaultResolver implements it.
type Resolver interface {
	LookupNetIP(ctx context.Context, network, host string) ([]netip.Addr, error)
}

// Guard decides where a connection may go and makes it.
type Guard struct {
	// Resolver is nil for net.DefaultResolver.
	Resolver Resolver
	// Allow replaces the whole rule (public address, allowed port) for tests
	// that serve on loopback; nil in service.
	Allow func(netip.AddrPort) bool
	// Ports says which ports may be reached; nil means 80 and 443.
	Ports func(uint16) bool
	// Deny refuses public addresses that are still not to be reached, such as
	// the platform's own servers.
	Deny func(netip.Addr) bool
	// Timeout bounds one connection attempt; zero means 10 seconds.
	Timeout time.Duration
}

// blocked are the special-use ranges that netip's own predicates do not cover.
func blocked() []netip.Prefix {
	var out []netip.Prefix
	for _, p := range []string{
		"0.0.0.0/8", "100.64.0.0/10", "192.0.0.0/24", "192.0.2.0/24", "192.88.99.0/24",
		"198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24", "240.0.0.0/4",
		// Inside global unicast, but each can carry an address of another kind.
		"2001::/23", "2001:db8::/32", "2002::/16", "3fff::/20",
	} {
		out = append(out, netip.MustParsePrefix(p))
	}
	return out
}

// Public reports whether ip is an ordinary address of the public internet.
// IPv6 is allowed only inside 2000::/3, which leaves out loopback, link-local,
// ULA, multicast, v4-mapped, v4-compatible and NAT64 forms.
func Public(ip netip.Addr) bool {
	if !ip.IsValid() || ip.Zone() != "" || ip.Is4In6() {
		return false
	}
	if !ip.IsGlobalUnicast() || ip.IsPrivate() {
		return false
	}
	if ip.Is6() && !netip.MustParsePrefix("2000::/3").Contains(ip) {
		return false
	}
	for _, p := range blocked() {
		if p.Contains(ip) {
			return false
		}
	}
	return true
}

func (g *Guard) allowed(a netip.AddrPort) bool {
	if g.Allow != nil {
		return g.Allow(a)
	}
	port := a.Port() == 80 || a.Port() == 443
	if g.Ports != nil {
		port = g.Ports(a.Port())
	}
	return port && Public(a.Addr()) && (g.Deny == nil || !g.Deny(a.Addr()))
}

// DialContext resolves address once, refuses it unless every address of the
// name is allowed, and connects to the checked address itself, so a second
// lookup can never send the connection elsewhere.
func (g *Guard) DialContext(ctx context.Context, network, address string) (net.Conn, error) {
	if network != "tcp" && network != "tcp4" && network != "tcp6" {
		return nil, ErrForbidden
	}
	addrs, err := g.resolve(ctx, address)
	if err != nil {
		return nil, err
	}
	timeout := g.Timeout
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	d := net.Dialer{Timeout: timeout}
	for _, a := range addrs {
		var c net.Conn
		if c, err = d.DialContext(ctx, "tcp", a.String()); err == nil {
			return c, nil
		}
	}
	return nil, fmt.Errorf("netguard: connect: %w", err)
}

func (g *Guard) resolve(ctx context.Context, address string) ([]netip.AddrPort, error) {
	host, portText, err := net.SplitHostPort(address)
	if err != nil {
		return nil, ErrForbidden
	}
	port, err := strconv.ParseUint(portText, 10, 16)
	if err != nil {
		return nil, ErrForbidden
	}
	ips, err := g.lookup(ctx, host)
	if err != nil {
		return nil, err
	}
	out := make([]netip.AddrPort, 0, len(ips))
	for _, ip := range ips {
		a := netip.AddrPortFrom(ip, uint16(port))
		if !g.allowed(a) {
			return nil, ErrForbidden
		}
		out = append(out, a)
	}
	return out, nil
}

// lookup is the address a literal names, or the addresses of a name. The
// system resolver answers IPv4 as v4-mapped on some paths, so a looked-up
// address is unmapped before it is judged; a literal v4-mapped one is refused.
func (g *Guard) lookup(ctx context.Context, host string) ([]netip.Addr, error) {
	if ip, err := netip.ParseAddr(host); err == nil {
		return []netip.Addr{ip}, nil
	}
	r := g.Resolver
	if r == nil {
		r = net.DefaultResolver
	}
	ips, err := r.LookupNetIP(ctx, "ip", host)
	if err != nil || len(ips) == 0 {
		return nil, ErrResolve
	}
	for i := range ips {
		ips[i] = ips[i].Unmap()
	}
	return ips, nil
}
