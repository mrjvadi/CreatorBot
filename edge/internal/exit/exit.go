// Package exit is how a bot's request leaves an edge server: the main server
// asks, through the tunnel, for a connection to a customer's panel, and the
// edge makes it only to an ordinary address of the public internet
// (SPEC-FLEET.md, "Requests out").
package exit

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"time"

	"github.com/mrjvadi/platform-sdk-go/netguard"

	"github.com/mrjvadi/edge/internal/relay"
)

// Headers the main server sends with a CONNECT: addresses and a domain that
// are the platform's own and must not be reached.
const (
	HeaderDeny       = "X-Edge-Deny"
	HeaderDenyDomain = "X-Edge-Deny-Domain"
)

// Ports of services a panel is never on, refused so a bot cannot use an edge to
// reach them on somebody's server.
var closedPorts = []uint16{22, 23, 25, 445, 465, 587, 3389}

const dialTimeout = 10 * time.Second

// Handler answers CONNECT requests from the main server.
type Handler struct {
	// Own are addresses of this machine and of the main server, asked for on
	// every request because the main server's can change.
	Own func() []netip.Addr
	// Guard replaces the public-internet rule; tests only.
	Guard *netguard.Guard
	// Limits of one tunnel; zero means the defaults.
	Limits relay.Limits
	Log    *slog.Logger
}

func (h *Handler) guard(r *http.Request) *netguard.Guard {
	if h.Guard != nil {
		return h.Guard
	}
	var deny []netip.Addr
	if h.Own != nil {
		deny = h.Own()
	}
	for _, v := range strings.Split(r.Header.Get(HeaderDeny), ",") {
		if a, err := netip.ParseAddr(strings.TrimSpace(v)); err == nil {
			deny = append(deny, a.Unmap())
		}
	}
	return &netguard.Guard{
		Timeout: dialTimeout,
		Ports:   func(p uint16) bool { return p != 0 && !slices.Contains(closedPorts, p) },
		Deny:    func(a netip.Addr) bool { return slices.Contains(deny, a) },
	}
}

// underDomain reports whether host is domain or a name under it.
func underDomain(host, domain string) bool {
	host, domain = strings.ToLower(strings.TrimSuffix(host, ".")), strings.ToLower(domain)
	return domain != "" && (host == domain || strings.HasSuffix(host, "."+domain))
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodConnect {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	host, _, err := net.SplitHostPort(r.Host)
	if err != nil || underDomain(host, r.Header.Get(HeaderDenyDomain)) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), dialTimeout)
	defer cancel()
	upstream, err := h.guard(r).DialContext(ctx, "tcp", r.Host)
	if err != nil {
		// The destination is a customer's panel: it is not logged.
		status := http.StatusBadGateway
		if errors.Is(err, netguard.ErrForbidden) {
			status = http.StatusForbidden
		}
		h.log().Debug("a connection was not made", "status", status)
		http.Error(w, http.StatusText(status), status)
		return
	}
	limits := h.Limits
	if limits.Idle == 0 {
		limits.Idle, limits.Max = relay.DefaultIdle, relay.DefaultMax
	}
	relay.Serve(w, upstream, nil, limits)
}

func (h *Handler) log() *slog.Logger {
	if h.Log == nil {
		return slog.New(slog.DiscardHandler)
	}
	return h.Log
}
