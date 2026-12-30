package domains_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/mrjvadi/creator/internal/domains"
)

// ── host normalisation and refusals ────────────────────────────────────────

func TestHostsAreNormalisedAndRefusedBeforeAnythingIsStored(t *testing.T) {
	p := domains.Policy{Zones: []string{"examplebots.com", "panel.example.com", "edge.examplebots.com"}}
	ok := map[string]string{
		"vpn.customer.com":        "vpn.customer.com",
		"  VPN.Customer.COM. ":    "vpn.customer.com",
		"xn--mnchen-3ya.de":       "xn--mnchen-3ya.de",
		"a.b.c.d.customer.com":    "a.b.c.d.customer.com",
		"customer.com":            "customer.com", // an apex is allowed, though not advised
		"my-bot.customer.co.uk":   "my-bot.customer.co.uk",
		"examplebots.com.evil.io": "examplebots.com.evil.io", // only a real suffix counts
		"notexamplebots.com":      "notexamplebots.com",
	}
	for in, want := range ok {
		got, err := domains.Normalize(in)
		if err == nil {
			err = p.Check(got)
		}
		if err != nil || got != want {
			t.Errorf("%q: got %q, %v; want %q", in, got, err, want)
		}
	}

	refused := map[string]string{
		"":                               domains.ReasonInvalidHost,
		"   ":                            domains.ReasonInvalidHost,
		"münchen.de":                     domains.ReasonInvalidHost, // non-ASCII: punycode only
		"bücher.example.org":             domains.ReasonInvalidHost,
		"*.customer.com":                 domains.ReasonNotAllowed,
		"foo.*.customer.com":             domains.ReasonNotAllowed,
		"192.0.2.7":                      domains.ReasonNotAllowed,
		"2001:db8::1":                    domains.ReasonNotAllowed,
		"localhost":                      domains.ReasonInvalidHost, // one label
		"customer":                       domains.ReasonInvalidHost,
		"foo.localhost":                  domains.ReasonNotAllowed,
		"printer.local":                  domains.ReasonNotAllowed,
		"a..customer.com":                domains.ReasonInvalidHost,
		"-a.customer.com":                domains.ReasonInvalidHost,
		"a-.customer.com":                domains.ReasonInvalidHost,
		"a_b.customer.com":               domains.ReasonInvalidHost,
		"a b.customer.com":               domains.ReasonInvalidHost,
		"customer.123":                   domains.ReasonInvalidHost,
		"ab--cd.customer.com":            domains.ReasonInvalidHost,
		strings.Repeat("a", 64) + ".com": domains.ReasonInvalidHost,
		"examplebots.com":                domains.ReasonNotAllowed,
		"foo.examplebots.com":            domains.ReasonNotAllowed,
		"a.b.examplebots.com":            domains.ReasonNotAllowed,
		"EDGE.examplebots.com.":          domains.ReasonNotAllowed,
		"panel.example.com":              domains.ReasonNotAllowed,
		"x.panel.example.com":            domains.ReasonNotAllowed,
	}
	for in, reason := range refused {
		h, err := domains.Normalize(in)
		if err == nil {
			err = p.Check(h)
		}
		var r *domains.Refusal
		if !errors.As(err, &r) || r.Reason != reason {
			t.Errorf("%q: want a %s refusal, got %v", in, reason, err)
		}
	}

	long := strings.Repeat("a.", 130) + "com"
	if err := p.Check(long); err == nil {
		t.Error("a host over 253 characters was accepted")
	}
}

func TestNoCustomerMayClaimAnythingUnderTheBotsDomain(t *testing.T) {
	p := domains.Policy{Zones: []string{"example.net", "c.panel.example.org", "edge.example.net"}}
	for _, host := range []string{
		"example.net", "www.example.net", "9router.example.net", "edge.example.net",
		"c.panel.example.org", "x.9router.example.net", "anything.example.net",
	} {
		h, err := domains.Normalize(strings.ToUpper(host) + ".")
		if err == nil {
			err = p.Check(h)
		}
		var rf *domains.Refusal
		if !errors.As(err, &rf) || rf.Reason != domains.ReasonNotAllowed {
			t.Errorf("%q was not refused: %v", host, err)
		}
	}
	// A generated slug is ten characters, so it can never be one of the platform's names.
	slug := domains.Slug([]byte("salt"), "pur_1")
	if len(slug) != domains.SlugLen || domains.SlugLen <= len("9router") {
		t.Fatalf("slug %q", slug)
	}
}

func TestTheSlugIsDeterministicSecretAndDNSSafe(t *testing.T) {
	salt := []byte("a-secret-salt")
	a := domains.Slug(salt, "pur_123")
	if a != domains.Slug(salt, "pur_123") {
		t.Fatal("the same purchase gave two slugs")
	}
	if a == domains.Slug(salt, "pur_124") {
		t.Fatal("two purchases share a slug")
	}
	if a == domains.Slug([]byte("another-salt"), "pur_123") {
		t.Fatal("the salt does not matter: slugs are guessable from purchase ids")
	}
	seen := map[string]bool{}
	for i := 0; i < 2000; i++ {
		s := domains.Slug(salt, "pur_"+strings.Repeat("x", i%7)+string(rune('a'+i%26))+string(rune('0'+i%10))+time.Duration(i).String())
		if len(s) != domains.SlugLen {
			t.Fatalf("slug %q has %d characters", s, len(s))
		}
		if s[0] < 'a' || s[0] > 'z' {
			t.Fatalf("slug %q does not start with a letter", s)
		}
		for _, c := range s {
			if !(c >= 'a' && c <= 'z' || c >= '2' && c <= '7') {
				t.Fatalf("slug %q has %q outside a-z2-7", s, c)
			}
		}
		seen[s] = true
	}
	if len(seen) < 1990 {
		t.Fatalf("2000 inputs gave only %d distinct slugs", len(seen))
	}
	if h := domains.DefaultHost(salt, "pur_123", "examplebots.com"); h != a+".examplebots.com" {
		t.Fatalf("default host %q", h)
	}
	if err := (domains.Policy{}).Check(domains.DefaultHost(salt, "pur_123", "examplebots.com")); err != nil {
		t.Fatalf("a default host is not a valid host: %v", err)
	}
}

func TestATokenLooksLikeThePromisedShape(t *testing.T) {
	a, err := domains.NewToken()
	if err != nil {
		t.Fatal(err)
	}
	b, _ := domains.NewToken()
	if a == b {
		t.Fatal("two tokens are equal")
	}
	if !strings.HasPrefix(a, "pv1-") || len(a) != 4+26 {
		t.Fatalf("token %q", a)
	}
}

// ── the lifecycle, as a pure function ──────────────────────────────────────

func TestDecideWalksTheLifecycle(t *testing.T) {
	now := time.Date(2026, 10, 31, 12, 0, 0, 0, time.UTC)
	lim := domains.Limits{DanglingGrace: 72 * time.Hour, PendingTTL: 7 * 24 * time.Hour}
	fresh := now.Add(-time.Hour)
	right := domains.Findings{TXTOK: true, Points: true}
	txtOnly := domains.Findings{TXTOK: true, Code: domains.FailNotPointing, Detail: "x"}
	pointOnly := domains.Findings{Points: true, Code: domains.FailTXTMissing, Detail: "x"}
	nothing := domains.Findings{Code: domains.FailTXTMissing, Detail: "x"}
	notHere := domains.Findings{TXTOK: true, Code: domains.FailNotPointing, Detail: "x"}
	unsure := domains.Findings{Inconclusive: true, Code: domains.FailDisagree, Detail: "x"}

	cases := []struct {
		name  string
		d     domains.Domain
		f     domains.Findings
		state string
	}{
		{"pending with both goes straight to active", domains.Domain{State: domains.StatePending, CreatedAt: fresh}, right, domains.StateActive},
		{"pending with the TXT only is verified", domains.Domain{State: domains.StatePending, CreatedAt: fresh}, txtOnly, domains.StateVerified},
		{"pointing without the TXT proves nothing", domains.Domain{State: domains.StatePending, CreatedAt: fresh}, pointOnly, domains.StatePending},
		{"pending with nothing stays", domains.Domain{State: domains.StatePending, CreatedAt: fresh}, nothing, domains.StatePending},
		{"verified and pointing becomes active", domains.Domain{State: domains.StateVerified, CreatedAt: fresh}, right, domains.StateActive},
		{"verified but not pointing waits", domains.Domain{State: domains.StateVerified, CreatedAt: fresh}, notHere, domains.StateVerified},
		{"verified whose TXT vanished starts over", domains.Domain{State: domains.StateVerified, CreatedAt: fresh}, nothing, domains.StatePending},
		{"active and pointing stays", domains.Domain{State: domains.StateActive, CreatedAt: fresh}, right, domains.StateActive},
		{"active ignores a deleted TXT", domains.Domain{State: domains.StateActive, CreatedAt: fresh}, domains.Findings{Points: true, Code: domains.FailTXTMissing}, domains.StateActive},
		{"active no longer pointing dangles", domains.Domain{State: domains.StateActive, CreatedAt: fresh}, notHere, domains.StateDangling},
		{"dangling fixed is active again", domains.Domain{State: domains.StateDangling, CreatedAt: fresh, DanglingSince: now.Add(-time.Hour)}, right, domains.StateActive},
		{"dangling within grace stays", domains.Domain{State: domains.StateDangling, CreatedAt: fresh, DanglingSince: now.Add(-71 * time.Hour)}, notHere, domains.StateDangling},
		{"dangling past grace is removed", domains.Domain{State: domains.StateDangling, CreatedAt: fresh, DanglingSince: now.Add(-73 * time.Hour)}, notHere, domains.StateRemoved},
		{"pending past its time is removed", domains.Domain{State: domains.StatePending, CreatedAt: now.Add(-8 * 24 * time.Hour)}, nothing, domains.StateRemoved},
		{"verified past its time is removed", domains.Domain{State: domains.StateVerified, CreatedAt: now.Add(-8 * 24 * time.Hour)}, notHere, domains.StateRemoved},
		{"an old active domain is not aged out", domains.Domain{State: domains.StateActive, CreatedAt: now.Add(-400 * 24 * time.Hour)}, right, domains.StateActive},
		{"an inconclusive check never moves a pending one", domains.Domain{State: domains.StatePending, CreatedAt: fresh}, unsure, domains.StatePending},
		{"an inconclusive check never dangles an active one", domains.Domain{State: domains.StateActive, CreatedAt: fresh}, unsure, domains.StateActive},
		{"an inconclusive check never removes a dangling one", domains.Domain{State: domains.StateDangling, CreatedAt: fresh, DanglingSince: now.Add(-100 * time.Hour)}, unsure, domains.StateDangling},
	}
	for _, c := range cases {
		if got := domains.Decide(c.d, c.f, now, lim); got.State != c.state {
			t.Errorf("%s: got %s, want %s", c.name, got.State, c.state)
		}
	}

	u := domains.Decide(domains.Domain{State: domains.StateActive, CreatedAt: fresh}, notHere, now, lim)
	if !u.SetDangling || u.Failure == "" || !strings.HasPrefix(u.Failure, domains.FailNotPointing) {
		t.Errorf("going dangling must stamp dangling_since and say why: %+v", u)
	}
	u = domains.Decide(domains.Domain{State: domains.StatePending, CreatedAt: fresh}, right, now, lim)
	if !u.SetVerified || !u.SetActivated || !u.Confirmed || u.Failure != "" {
		t.Errorf("activation must stamp verified/activated/confirmed and clear the failure: %+v", u)
	}
}

// ── DNS: the checker ───────────────────────────────────────────────────────

type fakeResolver struct {
	name  string
	txt   map[string][]string
	cname map[string]string
	addrs map[string][]string
	err   error
}

func newResolver(name string) *fakeResolver {
	return &fakeResolver{name: name, txt: map[string][]string{}, cname: map[string]string{}, addrs: map[string][]string{}}
}
func (f *fakeResolver) Name() string { return f.name }
func (f *fakeResolver) LookupTXT(_ context.Context, n string) ([]string, error) {
	return f.txt[n], f.err
}
func (f *fakeResolver) LookupCNAME(_ context.Context, n string) (string, error) {
	return f.cname[n], f.err
}
func (f *fakeResolver) LookupAddrs(_ context.Context, n string) ([]string, error) {
	return f.addrs[n], f.err
}

const tok = "pv1-abcdefghijklmnopqrstuvwxyz"

func checkerOf(rs ...*fakeResolver) *domains.Checker {
	c := &domains.Checker{EdgeTarget: "edge.examplebots.com", EdgeIPs: []string{"203.0.113.10", "2001:db8::10"}}
	for _, r := range rs {
		c.Resolvers = append(c.Resolvers, r)
	}
	return c
}

func TestTheCheckerReadsTXTCNAMEAndAddresses(t *testing.T) {
	ctx := context.Background()
	const host = "vpn.customer.com"

	r := newResolver("a")
	f := checkerOf(r).Check(ctx, host, tok)
	if f.TXTOK || f.Points || f.Inconclusive || f.Code != domains.FailTXTMissing {
		t.Fatalf("empty DNS: %+v", f)
	}

	r.txt["_platform-verify."+host] = []string{"v=spf1 -all", "  " + tok + " "}
	f = checkerOf(r).Check(ctx, host, tok)
	if !f.TXTOK || f.Points || f.Code != domains.FailNotPointing {
		t.Fatalf("TXT only: %+v", f)
	}

	// A CNAME to the edge, trailing dot and case tolerated.
	r.cname[host] = "Edge.ExampleBots.com."
	if f = checkerOf(r).Check(ctx, host, tok); !f.TXTOK || !f.Points || f.Code != "" {
		t.Fatalf("CNAME to the edge: %+v", f)
	}

	// A CNAME elsewhere is not the edge.
	r.cname[host] = "other.example.net."
	if f = checkerOf(r).Check(ctx, host, tok); f.Points || !strings.Contains(f.Detail, "other.example.net") {
		t.Fatalf("CNAME elsewhere: %+v", f)
	}

	// An apex: no CNAME, addresses a subset of the edge's.
	delete(r.cname, host)
	r.addrs[host] = []string{"203.0.113.10"}
	if f = checkerOf(r).Check(ctx, host, tok); !f.Points {
		t.Fatalf("A at the edge: %+v", f)
	}
	r.addrs[host] = []string{"203.0.113.10", "2001:0db8:0:0:0:0:0:10"}
	if f = checkerOf(r).Check(ctx, host, tok); !f.Points {
		t.Fatalf("A and AAAA at the edge (written differently): %+v", f)
	}
	r.addrs[host] = []string{"203.0.113.10", "198.51.100.9"}
	if f = checkerOf(r).Check(ctx, host, tok); f.Points {
		t.Fatalf("one stray address must not count: %+v", f)
	}

	// With no EDGE_IPS configured an address match is impossible.
	c := checkerOf(r)
	c.EdgeIPs = nil
	r.addrs[host] = []string{"203.0.113.10"}
	if f = c.Check(ctx, host, tok); f.Points {
		t.Fatalf("addresses matched with no EDGE_IPS: %+v", f)
	}
}

func TestTheCheckerNeedsEveryReachableResolverToAgree(t *testing.T) {
	ctx := context.Background()
	const host = "vpn.customer.com"
	a, b := newResolver("a"), newResolver("b")
	for _, r := range []*fakeResolver{a, b} {
		r.cname[host] = "edge.examplebots.com"
	}
	a.txt["_platform-verify."+host] = []string{tok}

	// One sees the TXT, the other does not: no verdict.
	f := checkerOf(a, b).Check(ctx, host, tok)
	if !f.Inconclusive || f.Code != domains.FailDisagree || f.TXTOK {
		t.Fatalf("disagreement on the TXT: %+v", f)
	}
	b.txt["_platform-verify."+host] = []string{tok}
	if f = checkerOf(a, b).Check(ctx, host, tok); f.Inconclusive || !f.TXTOK || !f.Points {
		t.Fatalf("agreement: %+v", f)
	}

	// Disagreement on the pointing.
	b.cname[host] = "elsewhere.net"
	if f = checkerOf(a, b).Check(ctx, host, tok); !f.Inconclusive || f.Code != domains.FailDisagree {
		t.Fatalf("disagreement on the CNAME: %+v", f)
	}
	b.cname[host] = "edge.examplebots.com"

	// An unreachable resolver is set aside; the rest decide.
	b.err = errors.New("i/o timeout")
	if f = checkerOf(a, b).Check(ctx, host, tok); f.Inconclusive || !f.TXTOK || !f.Points {
		t.Fatalf("one resolver down: %+v", f)
	}
	// All unreachable: nothing can be concluded.
	a.err = errors.New("i/o timeout")
	if f = checkerOf(a, b).Check(ctx, host, tok); !f.Inconclusive || f.Code != domains.FailDNSDown {
		t.Fatalf("all resolvers down: %+v", f)
	}
	if f = (&domains.Checker{}).Check(ctx, host, tok); !f.Inconclusive || f.Code != domains.FailDNSDown {
		t.Fatalf("no resolvers: %+v", f)
	}
}

func TestPinnedResolversAreBuiltPerServer(t *testing.T) {
	if rs := domains.NewNetResolvers(nil); len(rs) != 1 || rs[0].Name() != "system" {
		t.Fatalf("default: %v", rs)
	}
	rs := domains.NewNetResolvers([]string{"1.1.1.1:53", "8.8.8.8"})
	if len(rs) != 2 || rs[0].Name() != "1.1.1.1:53" || rs[1].Name() != "8.8.8.8:53" {
		t.Fatalf("pinned: %v", rs)
	}
}

func TestACloudflareProxiedRecordIsNamedNotJustRefused(t *testing.T) {
	const host = "vpn.customer.com"
	r := newResolver("a")
	r.txt["_platform-verify."+host] = []string{tok}
	r.addrs[host] = []string{"104.21.5.9", "172.67.1.2", "2606:4700:3030::6815:509"}
	f := checkerOf(r).Check(context.Background(), host, tok)
	if f.Points || f.Code != domains.FailProxied || !f.Proxied {
		t.Fatalf("orange cloud: %+v", f)
	}
	u := domains.Decide(domains.Domain{Host: host, State: domains.StateActive}, f, time.Now(), domains.Limits{})
	if !strings.HasPrefix(u.Failure, domains.FailProxied) {
		t.Fatalf("active domain turned proxied: %q", u.Failure)
	}
	// One address that is not Cloudflare's is just a wrong address.
	r.addrs[host] = []string{"104.21.5.9", "198.51.100.7"}
	if f = checkerOf(r).Check(context.Background(), host, tok); f.Code != domains.FailNotPointing || f.Proxied {
		t.Fatalf("mixed: %+v", f)
	}
}
