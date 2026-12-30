package domains

import (
	"context"
	"errors"
	"fmt"
	"net"
	"sort"
	"strings"
	"time"
)

// Resolver is one DNS vantage point. A name with no records is an empty answer
// and a nil error; an error means this resolver could not be asked or did not
// answer, which the checker treats as "unreachable", not as "no record".
type Resolver interface {
	// Name labels the resolver in messages.
	Name() string
	LookupTXT(ctx context.Context, name string) ([]string, error)
	// LookupCNAME returns the target the name is an alias of, or "" if it is
	// not an alias.
	LookupCNAME(ctx context.Context, name string) (string, error)
	// LookupAddrs returns the A and AAAA records of a name, as text.
	LookupAddrs(ctx context.Context, name string) ([]string, error)
}

// VerifyPrefix is the label customers publish the token under.
const VerifyPrefix = "_platform-verify."

// Checker asks every resolver and requires them to agree.
type Checker struct {
	Resolvers []Resolver
	// EdgeTarget is the CNAME target (edge.<BOTS_DOMAIN>).
	EdgeTarget string
	// EdgeIPs are the addresses a host without a CNAME (an apex) may use.
	EdgeIPs []string
	// Timeout bounds one check; zero means 10s.
	Timeout time.Duration
}

// answer is one resolver's view of a host.
type answer struct {
	name   string
	err    error
	txtOK  bool
	points bool
	why    string
	// proxied: not pointing here because Cloudflare's proxy hides the record.
	proxied bool
}

// Check looks a host up and reports what is right and what is not.
//
// Every resolver is asked. Resolvers that fail are set aside; if none is left
// the result is inconclusive, and if the rest disagree it is inconclusive too
// (a resolver with a stale cache would otherwise flip a working domain to
// dangling, or let one be verified that another cannot see). A claim is only
// true when every reachable resolver makes it.
func (c *Checker) Check(ctx context.Context, host, token string) Findings {
	if len(c.Resolvers) == 0 {
		return Findings{Inconclusive: true, Code: FailDNSDown, Detail: "no DNS resolver is configured"}
	}
	d := c.Timeout
	if d <= 0 {
		d = 10 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, d)
	defer cancel()

	answers := make([]answer, len(c.Resolvers))
	done := make(chan struct{}, len(c.Resolvers))
	for i, r := range c.Resolvers {
		go func(i int, r Resolver) {
			answers[i] = c.ask(ctx, r, host, token)
			done <- struct{}{}
		}(i, r)
	}
	for range c.Resolvers {
		<-done
	}

	var reachable []answer
	var down []string
	for _, a := range answers {
		if a.err != nil {
			down = append(down, a.name)
			continue
		}
		reachable = append(reachable, a)
	}
	if len(reachable) == 0 {
		return Findings{Inconclusive: true, Code: FailDNSDown,
			Detail: "no DNS resolver answered (" + strings.Join(down, ", ") + ")"}
	}

	f := Findings{TXTOK: true, Points: true}
	anyTXT, anyPoints := false, false
	for _, a := range reachable {
		f.TXTOK = f.TXTOK && a.txtOK
		f.Points = f.Points && a.points
		anyTXT = anyTXT || a.txtOK
		anyPoints = anyPoints || a.points
	}
	if (anyTXT && !f.TXTOK) || (anyPoints && !f.Points) {
		return Findings{Inconclusive: true, Code: FailDisagree,
			Detail: "the DNS resolvers gave different answers; this usually passes once the change has spread"}
	}
	// Name the first thing that is wrong, TXT before pointing: ownership first.
	if !f.Points {
		f.PointDetail, f.Proxied = reachable[0].why, reachable[0].proxied
	}
	switch {
	case !f.TXTOK:
		f.Code, f.Detail = FailTXTMissing, "no TXT record at "+VerifyPrefix+host+" carries the token"
		if !f.Points {
			f.Detail += "; the host does not point at the edge either"
		}
	case !f.Points:
		f.Code, f.Detail = f.pointingCode(), reachable[0].why
	}
	return f
}

func (c *Checker) ask(ctx context.Context, r Resolver, host, token string) answer {
	a := answer{name: r.Name()}

	txts, err := r.LookupTXT(ctx, VerifyPrefix+host)
	if err != nil {
		a.err = err
		return a
	}
	for _, t := range txts {
		if token != "" && strings.Contains(strings.TrimSpace(t), token) {
			a.txtOK = true
			break
		}
	}

	cname, err := r.LookupCNAME(ctx, host)
	if err != nil {
		a.err = err
		return a
	}
	cname = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(cname), "."))
	if cname != "" && cname != host && c.EdgeTarget != "" && cname == strings.ToLower(strings.TrimSuffix(c.EdgeTarget, ".")) {
		a.points = true
		return a
	}

	addrs, err := r.LookupAddrs(ctx, host)
	if err != nil {
		a.err = err
		return a
	}
	switch {
	case len(addrs) == 0 && cname == "":
		a.why = "the host has no CNAME or A record yet"
	case len(c.EdgeIPs) > 0 && len(addrs) > 0 && subset(addrs, c.EdgeIPs):
		a.points = true
	case cname != "" && cname != host:
		a.why = "the host is an alias of " + cname + ", not of " + c.EdgeTarget
	case behindCloudflare(addrs):
		a.proxied, a.why = true, "the host goes through Cloudflare's proxy, which hides where it points"
	default:
		a.why = "the host's addresses (" + strings.Join(sorted(addrs), ", ") + ") are not the edge's"
	}
	return a
}

func subset(got, allowed []string) bool {
	set := map[string]bool{}
	for _, a := range allowed {
		set[normIP(a)] = true
	}
	for _, g := range got {
		if !set[normIP(g)] {
			return false
		}
	}
	return len(got) > 0
}

func normIP(s string) string {
	if ip := net.ParseIP(strings.TrimSpace(s)); ip != nil {
		return ip.String()
	}
	return strings.TrimSpace(s)
}

func sorted(in []string) []string {
	out := append([]string(nil), in...)
	sort.Strings(out)
	return out
}

// ── the real resolver ──────────────────────────────────────────────────────

// NetResolver is a net.Resolver, optionally pinned to one DNS server.
type NetResolver struct {
	label string
	r     *net.Resolver
}

// NewNetResolvers builds one resolver per "host:port" in servers; an empty
// list means the system resolver.
func NewNetResolvers(servers []string) []Resolver {
	if len(servers) == 0 {
		return []Resolver{&NetResolver{label: "system", r: net.DefaultResolver}}
	}
	out := make([]Resolver, 0, len(servers))
	for _, s := range servers {
		s := s
		if _, _, err := net.SplitHostPort(s); err != nil {
			s = net.JoinHostPort(s, "53")
		}
		out = append(out, &NetResolver{
			label: s,
			r: &net.Resolver{
				PreferGo: true,
				Dial: func(ctx context.Context, _, _ string) (net.Conn, error) {
					d := net.Dialer{Timeout: 5 * time.Second}
					// UDP first; the Go resolver retries over TCP on truncation
					// by dialing again with network "tcp".
					return d.DialContext(ctx, "udp", s)
				},
			},
		})
	}
	return out
}

// Name implements Resolver.
func (n *NetResolver) Name() string { return n.label }

func notFound(err error) bool {
	var de *net.DNSError
	return errors.As(err, &de) && de.IsNotFound
}

// LookupTXT implements Resolver.
func (n *NetResolver) LookupTXT(ctx context.Context, name string) ([]string, error) {
	out, err := n.r.LookupTXT(ctx, name)
	if err != nil && notFound(err) {
		return nil, nil
	}
	return out, wrapDNS(n.label, err)
}

// LookupCNAME implements Resolver. The Go resolver returns the name itself when
// there is no alias; that is reported as "".
func (n *NetResolver) LookupCNAME(ctx context.Context, name string) (string, error) {
	out, err := n.r.LookupCNAME(ctx, name)
	if err != nil {
		if notFound(err) {
			return "", nil
		}
		return "", wrapDNS(n.label, err)
	}
	if strings.EqualFold(strings.TrimSuffix(out, "."), strings.TrimSuffix(name, ".")) {
		return "", nil
	}
	return out, nil
}

// LookupAddrs implements Resolver.
func (n *NetResolver) LookupAddrs(ctx context.Context, name string) ([]string, error) {
	out, err := n.r.LookupHost(ctx, name)
	if err != nil && notFound(err) {
		return nil, nil
	}
	return out, wrapDNS(n.label, err)
}

func wrapDNS(label string, err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("resolver %s: %w", label, err)
}
