package edgenode

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/caddyserver/certmagic"
	"golang.org/x/time/rate"
)

// With a wildcard DNS record anybody can send endless server names, and each
// one would be a question to the main server through the tunnel. The gate
// refuses here what it can and limits what it passes on.
const (
	refusalFor   = 30 * time.Second
	maxRefusals  = 4096
	maxClients   = 4096
	clientPerSec = 1
	clientBurst  = 20
	totalPerSec  = 10
	totalBurst   = 100
)

// errBusy is a question not asked; it is not remembered as a refusal.
var errBusy = errors.New("too many certificate questions")

// slug is the label of a bot's default address under the base domain.
var slug = regexp.MustCompile(`^[a-z][a-z2-7]{9}$`)

type gate struct {
	next interface {
		Allow(ctx context.Context, host string) (bool, error)
	}
	now    func() time.Time
	domain atomic.Value // string: the base domain, "" until the main server said
	// confirmed, when set, is told the names the main server said yes to.
	confirmed func(host string)

	mu      sync.Mutex
	refused map[string]time.Time
	clients map[netip.Prefix]*rate.Limiter
	total   *rate.Limiter
}

func newGate(next interface {
	Allow(ctx context.Context, host string) (bool, error)
}) *gate {
	g := &gate{next: next, now: time.Now, refused: map[string]time.Time{},
		clients: map[netip.Prefix]*rate.Limiter{}, total: rate.NewLimiter(totalPerSec, totalBurst)}
	g.domain.Store("")
	return g
}

// Allow asks the main server unless the answer is already known to be no.
func (g *gate) Allow(ctx context.Context, host string) (bool, error) {
	if !g.possible(host) {
		return false, nil
	}
	now := g.now()
	g.mu.Lock()
	if until, ok := g.refused[host]; ok && now.Before(until) {
		g.mu.Unlock()
		return false, nil
	}
	ok := g.within(clientOf(ctx), now)
	g.mu.Unlock()
	if !ok {
		return false, errBusy
	}
	allowed, err := g.next.Allow(ctx, host)
	if err == nil && !allowed {
		g.refuse(host)
	}
	if err == nil && allowed && g.confirmed != nil {
		g.confirmed(host)
	}
	return allowed, err
}

// possible says whether any instance could have this name.
func (g *gate) possible(host string) bool {
	if len(host) > 253 || !strings.Contains(host, ".") || net.ParseIP(host) != nil {
		return false
	}
	base, _ := g.domain.Load().(string)
	if base == "" {
		return true
	}
	if label, under := strings.CutSuffix(host, "."+base); under {
		return slug.MatchString(label)
	}
	return host != base
}

// within takes a token of the client's and one of the total. g.mu is held.
func (g *gate) within(client netip.Prefix, now time.Time) bool {
	l := g.clients[client]
	if l == nil {
		if len(g.clients) >= maxClients {
			clear(g.clients)
		}
		l = rate.NewLimiter(clientPerSec, clientBurst)
		g.clients[client] = l
	}
	return l.AllowN(now, 1) && g.total.AllowN(now, 1)
}

func (g *gate) refuse(host string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	now := g.now()
	if len(g.refused) >= maxRefusals {
		for h, until := range g.refused {
			if now.After(until) {
				delete(g.refused, h)
			}
		}
		if len(g.refused) >= maxRefusals {
			clear(g.refused)
		}
	}
	g.refused[host] = now.Add(refusalFor)
}

// clientOf is the network a handshake comes from: an IPv4 address or an
// IPv6 /64.
func clientOf(ctx context.Context) netip.Prefix {
	hello, _ := ctx.Value(certmagic.ClientHelloInfoCtxKey).(*tls.ClientHelloInfo)
	if hello == nil || hello.Conn == nil {
		return netip.Prefix{}
	}
	addr, err := netip.ParseAddrPort(hello.Conn.RemoteAddr().String())
	if err != nil {
		return netip.Prefix{}
	}
	ip := addr.Addr().Unmap()
	bits := 32
	if ip.Is6() {
		bits = 64
	}
	p, _ := ip.Prefix(bits)
	return p
}

// learn asks the main server for the base domain until ctx ends.
func (g *gate) learn(ctx context.Context, client *http.Client, base string, every time.Duration, takesPay func(bool)) {
	for {
		wait := every
		if set, err := settings(ctx, client, base); err == nil {
			g.domain.Store(set.BotsDomain)
			takesPay(set.Pay != "")
		} else {
			wait = min(every, 2*time.Second)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}

// mainSettings is what the main server says of itself; Pay is empty from one
// without the payment routes.
type mainSettings struct {
	BotsDomain string `json:"bots_domain"`
	Pay        string `json:"pay"`
}

func settings(ctx context.Context, client *http.Client, base string) (mainSettings, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/config", nil)
	if err != nil {
		return mainSettings{}, err
	}
	res, err := client.Do(req)
	if err != nil {
		return mainSettings{}, err
	}
	defer res.Body.Close()
	var body mainSettings
	if res.StatusCode != http.StatusOK {
		return mainSettings{}, errors.New("no settings")
	}
	err = json.NewDecoder(res.Body).Decode(&body)
	return body, err
}
