// Package lookup is edged's only line to creator: "may I get a certificate
// for this host" (edge.allow) and "where does this host go" (edge.route),
// asked over NATS with a short cache in front (DESIGN §۴).
package lookup

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
	"github.com/mrjvadi/platform-sdk-go/natsx"
)

// Lookup is what the certificate decision and the proxy ask. It is an
// interface so tests (and a future multi-host edge) can stand in for creator.
type Lookup interface {
	// Allow reports whether a certificate may be obtained for host. Any error
	// must be treated as "no".
	Allow(ctx context.Context, host string) (bool, error)
	// Route says where host's requests go.
	Route(ctx context.Context, host string) (creatorv1.EdgeRoute, error)
}

// ErrNotConfigured is returned when SERVICE_HMAC_SECRET is empty: edged
// cannot authenticate to creator, so it answers nothing (G-32).
var ErrNotConfigured = errors.New("lookup: SERVICE_HMAC_SECRET is not set")

// ServiceKey is hex(HMAC-SHA256(secret, serviceID)), the same derivation as
// creator/internal/auth.ComputeServiceKey.
func ServiceKey(secret, serviceID string) string {
	return computeKey(secret, serviceID)
}

// NATS asks creator over a natsx connection.
type NATS struct {
	Conn      *natsx.Conn
	ServiceID string
	Secret    string
	Timeout   time.Duration
}

func (n *NATS) caller() creatorv1.Caller {
	return creatorv1.Caller{ServiceID: n.ServiceID, ServiceKey: ServiceKey(n.Secret, n.ServiceID)}
}

func (n *NATS) timeout() time.Duration {
	if n.Timeout > 0 {
		return n.Timeout
	}
	return 3 * time.Second
}

// Allow implements Lookup.
func (n *NATS) Allow(ctx context.Context, host string) (bool, error) {
	if n.Secret == "" {
		return false, ErrNotConfigured
	}
	ctx, cancel := context.WithTimeout(ctx, n.timeout())
	defer cancel()
	res, err := natsx.Request[creatorv1.EdgeHostRequest, creatorv1.EdgeAllow](ctx, n.Conn, creatorv1.SubjEdgeAllow,
		creatorv1.EdgeHostRequest{Caller: n.caller(), Host: host})
	if err != nil {
		return false, err
	}
	return res.Allowed, nil
}

// Route implements Lookup.
func (n *NATS) Route(ctx context.Context, host string) (creatorv1.EdgeRoute, error) {
	if n.Secret == "" {
		return creatorv1.EdgeRoute{}, ErrNotConfigured
	}
	ctx, cancel := context.WithTimeout(ctx, n.timeout())
	defer cancel()
	return natsx.Request[creatorv1.EdgeHostRequest, creatorv1.EdgeRoute](ctx, n.Conn, creatorv1.SubjEdgeRoute,
		creatorv1.EdgeHostRequest{Caller: n.caller(), Host: host})
}

// TTLs are the cache lifetimes.
type TTLs struct {
	AllowYes, AllowNo time.Duration
	RouteYes, RouteNo time.Duration
}

// DefaultTTLs: a yes for a certificate is kept 5m, a no 30s; a route 30s, a
// miss 5s. Errors are never cached.
var DefaultTTLs = TTLs{AllowYes: 5 * time.Minute, AllowNo: 30 * time.Second, RouteYes: 30 * time.Second, RouteNo: 5 * time.Second}

const maxEntries = 10000

// Cached wraps a Lookup with a bounded TTL cache and one in-flight call per
// host.
type Cached struct {
	Inner Lookup
	TTL   TTLs
	Now   func() time.Time

	mu     sync.Mutex
	allow  map[string]allowEntry
	route  map[string]routeEntry
	flight map[string]*call
}

type allowEntry struct {
	ok  bool
	exp time.Time
}
type routeEntry struct {
	r   creatorv1.EdgeRoute
	exp time.Time
}
type call struct {
	done chan struct{}
	ok   bool
	r    creatorv1.EdgeRoute
	err  error
}

// NewCached builds a Cached with DefaultTTLs unless ttl is non-zero.
func NewCached(inner Lookup, ttl TTLs) *Cached {
	if ttl == (TTLs{}) {
		ttl = DefaultTTLs
	}
	return &Cached{Inner: inner, TTL: ttl, Now: time.Now,
		allow: map[string]allowEntry{}, route: map[string]routeEntry{}, flight: map[string]*call{}}
}

func evict[V any](m map[string]V, exp func(V) time.Time, now time.Time) {
	if len(m) < maxEntries {
		return
	}
	for k, v := range m {
		if !exp(v).After(now) {
			delete(m, k)
		}
	}
	for k := range m { // still full: drop arbitrary entries, a cache miss is cheap
		if len(m) < maxEntries {
			break
		}
		delete(m, k)
	}
}

// do runs fn once per key among concurrent callers. fresh is asked under the
// lock first (a hit returns nil), and store runs under the lock before the
// flight ends, so a latecomer finds the cache filled instead of starting a
// second call.
func (c *Cached) do(key string, fresh func() bool, fn func() *call, store func(*call)) *call {
	c.mu.Lock()
	if fresh() {
		c.mu.Unlock()
		return nil
	}
	if cl, ok := c.flight[key]; ok {
		c.mu.Unlock()
		<-cl.done
		return cl
	}
	cl := &call{done: make(chan struct{})}
	c.flight[key] = cl
	c.mu.Unlock()

	res := fn()
	cl.ok, cl.r, cl.err = res.ok, res.r, res.err

	c.mu.Lock()
	if cl.err == nil {
		store(cl)
	}
	delete(c.flight, key)
	c.mu.Unlock()
	close(cl.done)
	return cl
}

// Allow implements Lookup.
func (c *Cached) Allow(ctx context.Context, host string) (bool, error) {
	host = strings.ToLower(host)
	now := c.Now()
	var hit allowEntry
	cl := c.do("a|"+host, func() bool {
		e, ok := c.allow[host]
		hit = e
		return ok && e.exp.After(now)
	}, func() *call {
		ok, err := c.Inner.Allow(ctx, host)
		return &call{ok: ok, err: err}
	}, func(cl *call) {
		ttl := c.TTL.AllowNo
		if cl.ok {
			ttl = c.TTL.AllowYes
		}
		evict(c.allow, func(e allowEntry) time.Time { return e.exp }, now)
		c.allow[host] = allowEntry{ok: cl.ok, exp: now.Add(ttl)}
	})
	if cl == nil {
		return hit.ok, nil
	}
	if cl.err != nil {
		return false, cl.err
	}
	return cl.ok, nil
}

// Route implements Lookup.
func (c *Cached) Route(ctx context.Context, host string) (creatorv1.EdgeRoute, error) {
	host = strings.ToLower(host)
	now := c.Now()
	var hit routeEntry
	cl := c.do("r|"+host, func() bool {
		e, ok := c.route[host]
		hit = e
		return ok && e.exp.After(now)
	}, func() *call {
		r, err := c.Inner.Route(ctx, host)
		return &call{r: r, err: err}
	}, func(cl *call) {
		ttl := c.TTL.RouteNo
		if cl.r.Found && cl.r.Upstream != "" {
			ttl = c.TTL.RouteYes
		}
		evict(c.route, func(e routeEntry) time.Time { return e.exp }, now)
		c.route[host] = routeEntry{r: cl.r, exp: now.Add(ttl)}
	})
	if cl == nil {
		return hit.r, nil
	}
	if cl.err != nil {
		return creatorv1.EdgeRoute{}, cl.err
	}
	return cl.r, nil
}
