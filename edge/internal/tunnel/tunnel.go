// Package tunnel is a WireGuard link that lives entirely inside the process
// (golang.zx2c4.com/wireguard with its netstack): no kernel interface, no
// NET_ADMIN, no firewall rule, and nothing is reachable through it except the
// ports the two programs listen on.
//
// The main server dials each edge and keeps the link open, so an edge is never
// configured with the main server's address.
package tunnel

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.zx2c4.com/wireguard/conn"
	"golang.zx2c4.com/wireguard/device"
	"golang.zx2c4.com/wireguard/tun/netstack"
)

// The two ends have the same addresses on every link: each edge has its own
// link, so there is nothing to allocate.
var (
	EdgeAddr = netip.MustParseAddr("10.77.0.1")
	MainAddr = netip.MustParseAddr("10.77.0.2")
)

// Ports the main server listens on inside a link.
const (
	SubPort     = 8080 // subscription requests
	ControlPort = 8091 // certificate questions and storage
)

// StatusPort is what an edge listens on inside a link: its version.
const StatusPort = 8093

// ExitPort is what an edge listens on inside a link for connections to make to
// customers' panels.
const ExitPort = 8094

const (
	mtu       = 1420
	keepalive = 25 * time.Second
	// A link that has not shaken hands for this long is down (WireGuard
	// renews the handshake every two minutes while traffic flows).
	staleAfter = 3 * time.Minute
)

// Replaced by tests.
var (
	lookupIP     = net.DefaultResolver.LookupNetIP
	resolveEvery = 5 * time.Second
)

// Config is one end of a link.
type Config struct {
	Key  Key
	Peer string // the other end's public key, base64
	// Local is this end's address inside the link.
	Local netip.Addr
	// ListenPort is set on an edge; 0 picks a port nobody needs to know.
	ListenPort int
	// Endpoint is the other end's public host:port. Set on the main server
	// only; it also turns the keepalive on.
	Endpoint string
}

// Link is one running end.
type Link struct {
	dev *device.Device
	net *netstack.Net
	// stop ends the goroutine that looks the endpoint up again.
	stop context.CancelFunc
	done sync.WaitGroup
}

// Up starts a link. An endpoint whose name does not resolve yet is not an
// error: it is looked up again until the other end answers.
func Up(ctx context.Context, c Config) (*Link, error) {
	uapi, err := c.uapi()
	if err != nil {
		return nil, err
	}
	tdev, tnet, err := netstack.CreateNetTUN([]netip.Addr{c.Local}, nil, mtu)
	if err != nil {
		return nil, fmt.Errorf("tunnel: network stack: %w", err)
	}
	// Silent: the library's messages carry the other end's address, which on
	// an edge is the main server's.
	dev := device.NewDevice(tdev, conn.NewDefaultBind(), device.NewLogger(device.LogLevelSilent, ""))
	if err := dev.IpcSet(uapi); err != nil {
		dev.Close()
		return nil, fmt.Errorf("tunnel: configure: the device refused the settings")
	}
	if err := dev.Up(); err != nil {
		dev.Close()
		return nil, fmt.Errorf("tunnel: start: %w", err)
	}
	l := &Link{dev: dev, net: tnet, stop: func() {}}
	if c.Endpoint != "" {
		peer, _ := publicHex(c.Peer) // checked by uapi
		ctx, l.stop = context.WithCancel(ctx)
		l.point(ctx, peer, c.Endpoint)
		l.done.Add(1)
		go l.follow(ctx, peer, c.Endpoint)
	}
	return l, nil
}

// follow points the link at the endpoint's current address for as long as the
// other end is not heard: the name may not resolve yet, or may have moved.
func (l *Link) follow(ctx context.Context, peer, endpoint string) {
	defer l.done.Done()
	tick := time.NewTicker(resolveEvery)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			if !l.Alive() {
				l.point(ctx, peer, endpoint)
			}
		}
	}
}

// point tells the device where the other end is. A failure is left for the
// next round; Alive is what reports a link that is down.
func (l *Link) point(ctx context.Context, peer, endpoint string) {
	ep, err := resolve(ctx, endpoint)
	if err != nil {
		return
	}
	_ = l.dev.IpcSet(fmt.Sprintf("public_key=%s\nendpoint=%s\npersistent_keepalive_interval=%d\n", peer, ep, int(keepalive.Seconds())))
}

func (c Config) uapi() (string, error) {
	peer, err := publicHex(c.Peer)
	if err != nil {
		return "", err
	}
	other := MainAddr
	if c.Local == MainAddr {
		other = EdgeAddr
	}
	var b strings.Builder
	fmt.Fprintf(&b, "private_key=%s\n", c.Key.hex())
	if c.ListenPort != 0 {
		fmt.Fprintf(&b, "listen_port=%d\n", c.ListenPort)
	}
	fmt.Fprintf(&b, "public_key=%s\nallowed_ip=%s/32\n", peer, other)
	if c.Endpoint != "" {
		if _, _, err := net.SplitHostPort(c.Endpoint); err != nil {
			return "", fmt.Errorf("tunnel: endpoint must be host:port")
		}
	}
	return b.String(), nil
}

func resolve(ctx context.Context, hostport string) (string, error) {
	host, port, err := net.SplitHostPort(hostport)
	if err != nil {
		return "", fmt.Errorf("tunnel: endpoint must be host:port")
	}
	ips, err := lookupIP(ctx, "ip4", host)
	if err != nil || len(ips) == 0 {
		return "", fmt.Errorf("tunnel: cannot resolve the endpoint")
	}
	return net.JoinHostPort(ips[0].Unmap().String(), port), nil
}

// Listen accepts TCP connections arriving through the link.
func (l *Link) Listen(port int) (net.Listener, error) {
	return l.net.ListenTCP(&net.TCPAddr{Port: port})
}

// Dial connects to the other end.
func (l *Link) Dial(ctx context.Context, network, address string) (net.Conn, error) {
	return l.net.DialContext(ctx, network, address)
}

// Peer is the public address the other end was last heard from, when known.
func (l *Link) Peer() (netip.Addr, bool) {
	state, err := l.dev.IpcGet()
	if err != nil {
		return netip.Addr{}, false
	}
	for _, line := range strings.Split(state, "\n") {
		if v, ok := strings.CutPrefix(line, "endpoint="); ok {
			a, err := netip.ParseAddrPort(v)
			return a.Addr().Unmap(), err == nil
		}
	}
	return netip.Addr{}, false
}

// Alive reports whether the other end has been heard lately.
func (l *Link) Alive() bool {
	state, err := l.dev.IpcGet()
	if err != nil {
		return false
	}
	for _, line := range strings.Split(state, "\n") {
		if v, ok := strings.CutPrefix(line, "last_handshake_time_sec="); ok {
			sec, err := strconv.ParseInt(v, 10, 64)
			return err == nil && sec > 0 && time.Since(time.Unix(sec, 0)) < staleAfter
		}
	}
	return false
}

// Close stops the link.
func (l *Link) Close() {
	l.stop()
	l.done.Wait()
	l.dev.Close()
}
