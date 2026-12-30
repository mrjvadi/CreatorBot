package netguard

import (
	"fmt"
	"net"
	"net/netip"
)

// RefuseOn wraps a listener so that connections arriving on an address inside
// subnet are closed. A service that joins a restricted network only to call
// into it uses this, so the containers there cannot call it back. An empty
// subnet leaves the listener as it is.
func RefuseOn(ln net.Listener, subnet string) (net.Listener, error) {
	if subnet == "" {
		return ln, nil
	}
	p, err := netip.ParsePrefix(subnet)
	if err != nil {
		return nil, fmt.Errorf("netguard: the restricted subnet must be like 10.0.0.0/24")
	}
	return &refusing{Listener: ln, subnet: p.Masked()}, nil
}

type refusing struct {
	net.Listener
	subnet netip.Prefix
}

func (r *refusing) Accept() (net.Conn, error) {
	for {
		c, err := r.Listener.Accept()
		if err != nil {
			return nil, err
		}
		if local, err := netip.ParseAddrPort(c.LocalAddr().String()); err == nil && !r.subnet.Contains(local.Addr().Unmap()) {
			return c, nil
		}
		_ = c.Close()
	}
}
