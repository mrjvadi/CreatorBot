package main

import (
	"context"
	"net"
	"strconv"

	"github.com/mrjvadi/edge/internal/outproxy"
	"github.com/mrjvadi/edge/internal/tunnel"
)

// The fleet is where the outgoing proxy learns each instance's way out.

// Route is the tie of one instance. It has no way to dial while its edge takes
// no requests or is not heard.
func (f *fleet) Route(instance string) (outproxy.Route, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	x, ok := f.exits[instance]
	if !ok {
		return outproxy.Route{}, false
	}
	route := outproxy.Route{Address: x.Address, Stay: x.Stay, DenyDomain: f.domain()}
	s := f.edges[x.Edge]
	if s == nil || !s.out.Load() || !s.link.Alive() {
		return route, true
	}
	link := s.link
	route.Deny = s.node.Address + "," + x.Address
	route.Used = func() { s.panel.Add(1) }
	route.Dial = func(ctx context.Context) (net.Conn, error) {
		return link.Dial(ctx, "tcp", net.JoinHostPort(tunnel.EdgeAddr.String(), strconv.Itoa(tunnel.ExitPort)))
	}
	return route, true
}

// Stay passes an instance's choice to creator and keeps it here meanwhile.
func (f *fleet) Stay(ctx context.Context, instance string, stay bool) error {
	if err := f.reg.Stay(ctx, instance, stay); err != nil {
		return err
	}
	f.mu.Lock()
	if x, ok := f.exits[instance]; ok {
		x.Stay = stay
		f.exits[instance] = x
	}
	f.mu.Unlock()
	f.changed()
	return nil
}
