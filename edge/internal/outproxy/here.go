package outproxy

import (
	"context"
	"fmt"
	"net"
	"strings"

	"github.com/mrjvadi/platform-sdk-go/netguard"
)

// Here lists the panels that stand on the main server itself: the edges refuse
// that address, and a connection to it leaves no server. Each belongs to one
// instance and is matched exactly, so nothing else goes direct.
type Here struct {
	list map[string]bool // "instance@host:port"
	dial func(ctx context.Context, address string) (net.Conn, error)
}

// ParseHere reads "instance@host:port,...". A listed name that comes to
// resolve to an address inside the platform is refused by the guard.
func ParseHere(value string) (*Here, error) {
	guard := &netguard.Guard{Timeout: reachTimeout, Ports: func(p uint16) bool { return p != 0 }}
	h := &Here{list: map[string]bool{}, dial: func(ctx context.Context, address string) (net.Conn, error) {
		return guard.DialContext(ctx, "tcp", address)
	}}
	for _, item := range strings.Split(value, ",") {
		if item = strings.TrimSpace(item); item == "" {
			continue
		}
		inst, address, ok := strings.Cut(item, "@")
		host, port, err := net.SplitHostPort(address)
		if !ok || inst == "" || err != nil || host == "" || port == "" {
			return nil, fmt.Errorf("outproxy: entries are instance@host:port")
		}
		h.list[inst+"@"+strings.ToLower(address)] = true
	}
	return h, nil
}

func (h *Here) has(instance, address string) bool {
	return h != nil && h.list[instance+"@"+strings.ToLower(address)]
}
