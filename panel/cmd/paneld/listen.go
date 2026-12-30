package main

import (
	"fmt"
	"net"

	"github.com/mrjvadi/platform-sdk-go/netguard"
)

// listen opens the panel's port. paneld is on the restricted network only to
// reach the bots' own pages, so connections arriving from there are refused.
func listen(addr, restricted string) (net.Listener, error) {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("listen: %w", err)
	}
	guarded, err := netguard.RefuseOn(ln, restricted)
	if err != nil {
		_ = ln.Close()
		return nil, err
	}
	return guarded, nil
}
