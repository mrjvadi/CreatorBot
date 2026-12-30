package api_test

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"

	"github.com/mrjvadi/creator/internal/api"
	"github.com/mrjvadi/creator/internal/auth"
	"github.com/mrjvadi/creator/internal/domains"
	"github.com/mrjvadi/creator/internal/instance"
)

type fakeDNS struct {
	txt   map[string][]string
	cname map[string]string
}

func newFakeDNS() *fakeDNS { return &fakeDNS{txt: map[string][]string{}, cname: map[string]string{}} }

func (f *fakeDNS) Name() string { return "fake" }
func (f *fakeDNS) LookupTXT(_ context.Context, n string) ([]string, error) {
	return f.txt[n], nil
}
func (f *fakeDNS) LookupCNAME(_ context.Context, n string) (string, error) {
	return f.cname[n], nil
}
func (f *fakeDNS) LookupAddrs(context.Context, string) ([]string, error) { return nil, nil }

type fakeReconf struct {
	mu    sync.Mutex
	calls []string
}

func (f *fakeReconf) Reconfigure(_ context.Context, key, _, _, url string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, key+"="+url)
	return nil
}

// bot buys a free bot for user:7 and returns it as the console sees it.
func (r *rig) bot(t *testing.T, user, key string) creatorv1.Instance {
	t.Helper()
	ctx := context.Background()
	if _, err := r.api.Purchase(ctx, creatorv1.PurchaseRequest{
		Caller: r.hub, User: user, Plan: "plan_free", Key: key, Settings: json.RawMessage(`{}`)}); err != nil {
		t.Fatal(err)
	}
	r.sweep(t)
	r.sweep(t)
	list, err := r.api.Instances(ctx, creatorv1.ForUser{Caller: r.hub, User: user})
	if err != nil || len(list.Items) != 1 {
		t.Fatalf("instances of %s: %+v %v", user, list, err)
	}
	if err := r.store.SetPublicUpstream(ctx, instance.ID(list.Items[0].ID), "http://inst-x:8082"); err != nil {
		t.Fatal(err)
	}
	return list.Items[0]
}

func TestTheConsoleSeesTheDefaultHostAsThePublicURL(t *testing.T) {
	r := setup(t)
	inst := r.bot(t, "user:7", "k")
	if !strings.HasPrefix(inst.PublicURL, "https://") || !strings.HasSuffix(inst.PublicURL, ".examplebots.com") {
		t.Fatalf("public url: %q", inst.PublicURL)
	}
	if got := r.prov.seen[inst.ID].PublicURL; got != inst.PublicURL {
		t.Fatalf("the agent was told %q, the console shows %q", got, inst.PublicURL)
	}

	list, err := r.api.Domains(context.Background(), creatorv1.InstanceRequest{Caller: r.hub, Instance: inst.ID, User: "user:7"})
	if err != nil || len(list.Items) != 1 {
		t.Fatalf("domains: %+v %v", list, err)
	}
	d := list.Items[0]
	if d.Kind != creatorv1.DomainDefault || d.State != creatorv1.DomainActive || !d.Canonical ||
		"https://"+d.Host != inst.PublicURL || d.TXTValue != "" || d.TXTName != "" || d.Target != "" {
		t.Fatalf("default domain on the wire: %+v", d)
	}
}

func TestAddingADomainTellsTheCustomerWhatToPublish(t *testing.T) {
	r := setup(t)
	ctx := context.Background()
	inst := r.bot(t, "user:7", "k")

	d, err := r.api.DomainAdd(ctx, creatorv1.DomainRequest{Caller: r.hub, User: "user:7", Instance: inst.ID, Host: "VPN.Customer.com."})
	if err != nil {
		t.Fatal(err)
	}
	if d.Host != "vpn.customer.com" || d.State != creatorv1.DomainPending || d.Kind != creatorv1.DomainCustom || d.Canonical ||
		d.TXTName != "_platform-verify.vpn.customer.com" || !strings.HasPrefix(d.TXTValue, "pv1-") || len(d.TXTValue) != 30 ||
		d.Target != "edge.examplebots.com" || d.Instance != inst.ID {
		t.Fatalf("added: %+v", d)
	}

	// Verify now: nothing is published, so it stays pending and says why.
	v, err := r.api.DomainVerify(ctx, creatorv1.DomainRequest{Caller: r.hub, User: "user:7", Instance: inst.ID, Host: "vpn.customer.com"})
	if err != nil || v.State != creatorv1.DomainPending || !strings.HasPrefix(v.Failure, "txt_missing") {
		t.Fatalf("verify: %+v %v", v, err)
	}
	// The customer publishes both records and verifies again.
	r.dns.txt[d.TXTName] = []string{d.TXTValue}
	r.dns.cname["vpn.customer.com"] = "edge.examplebots.com."
	v, err = r.api.DomainVerify(ctx, creatorv1.DomainRequest{Caller: r.hub, User: "user:7", Instance: inst.ID, Host: "vpn.customer.com"})
	if err != nil || v.State != creatorv1.DomainActive || v.Canonical || v.Preferred || v.VerifiedAt.IsZero() {
		t.Fatalf("verify after publishing: %+v %v", v, err)
	}
	if got, _ := r.api.Instance(ctx, creatorv1.InstanceRequest{Caller: r.hub, Instance: inst.ID, User: "user:7"}); got.PublicURL == "https://vpn.customer.com" {
		t.Fatalf("a newly active domain changed the console's public url: %q", got.PublicURL)
	}
	// The owner picks it as the main address.
	m, err := r.api.DomainMain(ctx, creatorv1.DomainRequest{Caller: r.hub, User: "user:7", Instance: inst.ID, Host: "vpn.customer.com"})
	if err != nil || !m.Canonical || !m.Preferred {
		t.Fatalf("main: %+v %v", m, err)
	}
	if got, _ := r.api.Instance(ctx, creatorv1.InstanceRequest{Caller: r.hub, Instance: inst.ID, User: "user:7"}); got.PublicURL != "https://vpn.customer.com" {
		t.Fatalf("the console's public url: %q", got.PublicURL)
	}

	list, _ := r.api.Domains(ctx, creatorv1.InstanceRequest{Caller: r.hub, Instance: inst.ID, User: "user:7"})
	if len(list.Items) != 2 || list.Items[0].Kind != creatorv1.DomainDefault || list.Items[0].Canonical || list.Items[0].Preferred ||
		!list.Items[1].Canonical || !list.Items[1].Preferred || list.Limit != 3 || list.Used != 1 {
		t.Fatalf("list: %+v", list)
	}

	// Remove it: the default takes over; removed hosts leave the list.
	rm, err := r.api.DomainRemove(ctx, creatorv1.DomainRequest{Caller: r.hub, User: "user:7", Instance: inst.ID, Host: "vpn.customer.com"})
	if err != nil || rm.State != creatorv1.DomainRemoved {
		t.Fatalf("remove: %+v %v", rm, err)
	}
	list, _ = r.api.Domains(ctx, creatorv1.InstanceRequest{Caller: r.hub, Instance: inst.ID, User: "user:7"})
	if len(list.Items) != 1 || !list.Items[0].Canonical || !list.Items[0].Preferred || list.Used != 0 {
		t.Fatalf("list after removal: %+v", list)
	}
}

func TestOnlyTheOwnerTouchesAnInstancesDomains(t *testing.T) {
	r := setup(t)
	ctx := context.Background()
	inst := r.bot(t, "user:7", "k")
	d, err := r.api.DomainAdd(ctx, creatorv1.DomainRequest{Caller: r.hub, User: "user:7", Instance: inst.ID, Host: "vpn.customer.com"})
	if err != nil {
		t.Fatal(err)
	}
	stranger := func(host string) creatorv1.DomainRequest {
		return creatorv1.DomainRequest{Caller: r.hub, User: "user:8", Instance: inst.ID, Host: host}
	}
	for name, fn := range map[string]func() error{
		"add":    func() error { _, err := r.api.DomainAdd(ctx, stranger("other.customer.com")); return err },
		"verify": func() error { _, err := r.api.DomainVerify(ctx, stranger(d.Host)); return err },
		"remove": func() error { _, err := r.api.DomainRemove(ctx, stranger(d.Host)); return err },
		"list": func() error {
			_, err := r.api.Domains(ctx, creatorv1.InstanceRequest{Caller: r.hub, Instance: inst.ID, User: "user:8"})
			return err
		},
	} {
		err := fn()
		if c, _ := code(err); c != api.CodeNotFound {
			t.Errorf("%s by a stranger: want not_found, got %v", name, err)
		}
	}
	if list, _ := r.api.Domains(ctx, creatorv1.InstanceRequest{Caller: r.hub, Instance: inst.ID, User: "user:7"}); len(list.Items) != 2 {
		t.Fatalf("a stranger changed something: %+v", list)
	}
	// A caller that is not a trusted service gets nowhere, owner or not.
	bad := creatorv1.DomainRequest{Caller: creatorv1.Caller{ServiceID: "panel", ServiceKey: "wrong"}, User: "user:7", Instance: inst.ID, Host: "x.customer.com"}
	if _, err := r.api.DomainAdd(ctx, bad); err == nil {
		t.Fatal("a wrong key added a domain")
	} else if c, _ := code(err); c != api.CodeUnauthenticated {
		t.Fatalf("want unauthenticated, got %v", err)
	}
	// A malformed request is invalid_argument.
	if _, err := r.api.DomainAdd(ctx, creatorv1.DomainRequest{Caller: r.hub, User: "7", Instance: inst.ID, Host: "a.customer.com"}); err == nil {
		t.Fatal("a user without the user: prefix was accepted")
	} else if c, _ := code(err); c != api.CodeInvalidArgument {
		t.Fatalf("want invalid_argument, got %v", err)
	}
}

func TestRefusalsReachTheConsoleWithAReasonItCanShow(t *testing.T) {
	r := setup(t)
	ctx := context.Background()
	a := r.bot(t, "user:7", "k")
	b := r.bot(t, "user:8", "k")
	add := func(inst creatorv1.Instance, user, host string) error {
		_, err := r.api.DomainAdd(ctx, creatorv1.DomainRequest{Caller: r.hub, User: user, Instance: inst.ID, Host: host})
		return err
	}
	cases := []struct {
		host, code, reason string
	}{
		{"*.customer.com", api.CodeInvalidArgument, ""}, // refused by the contract's own validation, before the policy
		{"1.2.3.4", api.CodeInvalidArgument, domains.ReasonNotAllowed},
		{"localhost", api.CodeInvalidArgument, domains.ReasonInvalidHost},
		{"münchen.de", api.CodeInvalidArgument, domains.ReasonInvalidHost},
		{"bot.examplebots.com", api.CodeInvalidArgument, domains.ReasonNotAllowed},
		{"x.panel.example.com", api.CodeInvalidArgument, domains.ReasonNotAllowed},
	}
	for _, c := range cases {
		err := add(a, "user:7", c.host)
		if gc, reason := code(err); gc != c.code || reason != c.reason {
			t.Errorf("%q: want %s/%s, got %v", c.host, c.code, c.reason, err)
		}
	}
	if err := add(a, "user:7", "vpn.customer.com"); err != nil {
		t.Fatal(err)
	}
	if gc, reason := code(add(b, "user:8", "vpn.customer.com")); gc != api.CodeConflict || reason != domains.ReasonTaken {
		t.Fatalf("a taken host: %s/%s", gc, reason)
	}
	if gc, reason := code(add(a, "user:7", "vpn.customer.com")); gc != api.CodeConflict || reason != domains.ReasonAlreadyAdded {
		t.Fatalf("a repeated host: %s/%s", gc, reason)
	}
	_ = add(a, "user:7", "b.customer.com")
	_ = add(a, "user:7", "c.customer.com")
	if gc, reason := code(add(a, "user:7", "d.customer.com")); gc != api.CodeFailedPrecondition || reason != domains.ReasonLimit {
		t.Fatalf("over the cap: %s/%s", gc, reason)
	}

	// The default host cannot be removed.
	list, _ := r.api.Domains(ctx, creatorv1.InstanceRequest{Caller: r.hub, Instance: a.ID, User: "user:7"})
	def := list.Items[0].Host
	_, err := r.api.DomainRemove(ctx, creatorv1.DomainRequest{Caller: r.hub, User: "user:7", Instance: a.ID, Host: def})
	if gc, reason := code(err); gc != api.CodeFailedPrecondition || reason != domains.ReasonDefaultKept {
		t.Fatalf("removing the default: %s/%s", gc, reason)
	}
	// Removing something that is not there.
	_, err = r.api.DomainRemove(ctx, creatorv1.DomainRequest{Caller: r.hub, User: "user:7", Instance: a.ID, Host: "nothing.customer.com"})
	if gc, reason := code(err); gc != api.CodeNotFound || reason != domains.ReasonUnknownHost {
		t.Fatalf("removing nothing: %s/%s", gc, reason)
	}
}

func TestWithoutABotsDomainTheDomainSubjectsAreRefused(t *testing.T) {
	r := setup(t)
	ctx := context.Background()
	inst := r.bot(t, "user:7", "k")

	// An API with no domain service at all, and one whose service is off.
	off, err := domains.New(r.store, &domains.Checker{}, r.reconf, func() time.Time { return r.now }, domains.Config{}, quiet())
	if err != nil {
		t.Fatal(err)
	}
	for name, withSvc := range map[string]bool{"unwired": false, "empty BOTS_DOMAIN": true} {
		az := auth.New("secret", "panel").WithEdge("edge")
		bare, err := api.New(r.store, r.runner, r.wallet, az, func() time.Time { return r.now }, api.Config{Treasury: "system:treasury"}, quiet())
		if err != nil {
			t.Fatal(err)
		}
		if withSvc {
			bare.WithDomains(off)
		}
		req := creatorv1.DomainRequest{Caller: r.hub, User: "user:7", Instance: inst.ID, Host: "vpn.customer.com"}
		for op, fn := range map[string]func() error{
			"add":    func() error { _, err := bare.DomainAdd(ctx, req); return err },
			"verify": func() error { _, err := bare.DomainVerify(ctx, req); return err },
			"remove": func() error { _, err := bare.DomainRemove(ctx, req); return err },
		} {
			gc, reason := code(fn())
			if gc != api.CodeFailedPrecondition || reason != domains.ReasonDisabled {
				t.Errorf("%s/%s: want failed_precondition/domains_disabled, got %s/%s", name, op, gc, reason)
			}
		}
		if list, err := bare.Domains(ctx, creatorv1.InstanceRequest{Caller: r.hub, Instance: inst.ID, User: "user:7"}); err != nil || len(list.Items) != 0 {
			t.Errorf("%s: list: %+v %v", name, list, err)
		}
		if a, err := bare.EdgeAllow(ctx, creatorv1.EdgeHostRequest{Caller: r.edge, Host: "x.examplebots.com"}); err != nil || a.Allowed {
			t.Errorf("%s: allow: %+v %v", name, a, err)
		}
		if rt, err := bare.EdgeRoute(ctx, creatorv1.EdgeHostRequest{Caller: r.edge, Host: "x.examplebots.com"}); err != nil || rt.Found {
			t.Errorf("%s: route: %+v %v", name, rt, err)
		}
	}
}

// ── the edge ───────────────────────────────────────────────────────────────

func TestOnlyTheEdgeMayAskAboutRoutesAndCertificates(t *testing.T) {
	r := setup(t)
	ctx := context.Background()
	inst := r.bot(t, "user:7", "k")
	list, _ := r.api.Domains(ctx, creatorv1.InstanceRequest{Caller: r.hub, Instance: inst.ID, User: "user:7"})
	def := list.Items[0].Host

	req := func(c creatorv1.Caller) creatorv1.EdgeHostRequest {
		return creatorv1.EdgeHostRequest{Caller: c, Host: def}
	}
	callers := map[string]creatorv1.Caller{
		"the console":       r.hub,
		"an operator":       r.hub,
		"a plain service":   r.ads,
		"a wrong key":       {ServiceID: "edge", ServiceKey: "nope"},
		"a product":         {ServiceID: "bot_12", ServiceKey: auth.ComputeServiceKey("secret", "bot_12")},
		"an unnamed caller": {},
	}
	for who, c := range callers {
		if _, err := r.api.EdgeAllow(ctx, req(c)); err == nil {
			t.Errorf("%s asked edge.allow", who)
		}
		if _, err := r.api.EdgeRoute(ctx, req(c)); err == nil {
			t.Errorf("%s asked edge.route", who)
		}
	}
	if _, err := r.api.EdgeAllow(ctx, req(r.hub)); err == nil {
		t.Fatal("setup")
	} else if gc, _ := code(err); gc != api.CodePermissionDenied {
		t.Fatalf("a trusted non-edge service: want permission_denied, got %v", err)
	}
	if _, err := r.api.EdgeRoute(ctx, req(creatorv1.Caller{ServiceID: "edge", ServiceKey: "nope"})); err == nil {
		t.Fatal("setup")
	} else if gc, _ := code(err); gc != api.CodeUnauthenticated {
		t.Fatalf("a wrong key: want unauthenticated, got %v", err)
	}

	// The edge itself is answered.
	allow, err := r.api.EdgeAllow(ctx, req(r.edge))
	if err != nil || !allow.Allowed {
		t.Fatalf("allow: %+v %v", allow, err)
	}
	rt, err := r.api.EdgeRoute(ctx, req(r.edge))
	if err != nil || !rt.Found || rt.Instance != inst.ID || rt.Upstream != "http://inst-x:8082" ||
		rt.Server != "srv_1" || rt.Canonical != inst.PublicURL || rt.Host != def {
		t.Fatalf("route: %+v %v", rt, err)
	}
	// A request without a host is malformed, not "not found".
	if _, err := r.api.EdgeRoute(ctx, creatorv1.EdgeHostRequest{Caller: r.edge}); err == nil {
		t.Fatal("an empty host was answered")
	}
}

func TestTheEdgeTruthTableOverTheWire(t *testing.T) {
	r := setup(t)
	ctx := context.Background()
	inst := r.bot(t, "user:7", "k")
	add := func(host string) creatorv1.Domain {
		d, err := r.api.DomainAdd(ctx, creatorv1.DomainRequest{Caller: r.hub, User: "user:7", Instance: inst.ID, Host: host})
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	verify := func(host string) creatorv1.Domain {
		d, err := r.api.DomainVerify(ctx, creatorv1.DomainRequest{Caller: r.hub, User: "user:7", Instance: inst.ID, Host: host})
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	pending := add("pending.customer.com")
	verified := add("verified.customer.com")
	r.dns.txt[verified.TXTName] = []string{verified.TXTValue}
	verify(verified.Host)
	active := add("active.customer.com")
	r.dns.txt[active.TXTName] = []string{active.TXTValue}
	r.dns.cname[active.Host] = "edge.examplebots.com"
	if verify(active.Host).State != creatorv1.DomainActive {
		t.Fatal("setup: not active")
	}
	if _, err := r.api.DomainMain(ctx, creatorv1.DomainRequest{Caller: r.hub, User: "user:7", Instance: inst.ID, Host: active.Host}); err != nil {
		t.Fatal(err)
	}

	table := []struct {
		host         string
		allow, found bool
	}{
		{pending.Host, false, false},
		{verified.Host, false, false},
		{active.Host, true, true},
		{"unknown.customer.com", false, false},
	}
	for _, c := range table {
		a, err := r.api.EdgeAllow(ctx, creatorv1.EdgeHostRequest{Caller: r.edge, Host: c.host})
		if err != nil || a.Allowed != c.allow {
			t.Errorf("allow %s: %+v %v, want %v", c.host, a, err, c.allow)
		}
		rt, err := r.api.EdgeRoute(ctx, creatorv1.EdgeHostRequest{Caller: r.edge, Host: c.host})
		if err != nil || rt.Found != c.found {
			t.Errorf("route %s: %+v %v, want found=%v", c.host, rt, err, c.found)
		}
		if !rt.Found && (rt.Instance != "" || rt.Upstream != "") {
			t.Errorf("route %s leaks details for a host it does not serve: %+v", c.host, rt)
		}
	}
	rt, _ := r.api.EdgeRoute(ctx, creatorv1.EdgeHostRequest{Caller: r.edge, Host: active.Host})
	if rt.Canonical != "https://active.customer.com" {
		t.Fatalf("canonical in the route: %+v", rt)
	}
}

func TestDomainMainIsTheOwnersAndRefusesWhatIsNotActive(t *testing.T) {
	r := setup(t)
	ctx := context.Background()
	inst := r.bot(t, "user:7", "k")
	req := func(user, host string) creatorv1.DomainRequest {
		return creatorv1.DomainRequest{Caller: r.hub, User: user, Instance: inst.ID, Host: host}
	}
	d, err := r.api.DomainAdd(ctx, req("user:7", "vpn.customer.com"))
	if err != nil {
		t.Fatal(err)
	}
	_, err = r.api.DomainMain(ctx, req("user:7", "vpn.customer.com"))
	if c, reason := code(err); c != api.CodeFailedPrecondition || reason != "not_active" {
		t.Fatalf("a pending host as main: %v", err)
	}
	r.dns.txt[d.TXTName] = []string{d.TXTValue}
	r.dns.cname["vpn.customer.com"] = "edge.examplebots.com"
	if _, err := r.api.DomainVerify(ctx, req("user:7", "vpn.customer.com")); err != nil {
		t.Fatal(err)
	}
	// Someone else is told "not found".
	if _, err := r.api.DomainMain(ctx, req("user:8", "vpn.customer.com")); err == nil {
		t.Fatal("a stranger chose the main address")
	}
	// A caller that is not a service is refused too.
	bad := req("user:7", "vpn.customer.com")
	bad.Caller = creatorv1.Caller{ServiceID: "panel", ServiceKey: "wrong"}
	if _, err := r.api.DomainMain(ctx, bad); err == nil {
		t.Fatal("an unauthenticated caller chose the main address")
	}
	if _, err := r.api.DomainMain(ctx, req("user:7", "vpn.customer.com")); err != nil {
		t.Fatal(err)
	}
	// Back to the default address.
	list, _ := r.api.Domains(ctx, creatorv1.InstanceRequest{Caller: r.hub, Instance: inst.ID, User: "user:7"})
	back, err := r.api.DomainMain(ctx, req("user:7", list.Items[0].Host))
	if err != nil || !back.Canonical || !back.Preferred {
		t.Fatalf("back to the default: %+v %v", back, err)
	}
}

func TestThePlanDecidesHowManyDomainsAreAllowed(t *testing.T) {
	r := setup(t)
	ctx := context.Background()
	inst := r.bot(t, "user:7", "k")
	setLimit := func(n *int) {
		t.Helper()
		p, err := r.store.Plan(ctx, "plan_free")
		if err != nil {
			t.Fatal(err)
		}
		p.MaxDomains = n
		if err := r.store.SavePlan(ctx, p); err != nil {
			t.Fatal(err)
		}
	}
	add := func(host string) error {
		_, err := r.api.DomainAdd(ctx, creatorv1.DomainRequest{Caller: r.hub, User: "user:7", Instance: inst.ID, Host: host})
		return err
	}
	list := func() creatorv1.DomainList {
		l, err := r.api.Domains(ctx, creatorv1.InstanceRequest{Caller: r.hub, Instance: inst.ID, User: "user:7"})
		if err != nil {
			t.Fatal(err)
		}
		return l
	}
	catalogLimit := func() int {
		c, err := r.api.Catalog(ctx, creatorv1.CatalogRequest{Caller: r.hub})
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range c.Products {
			for _, pl := range p.Plans {
				if pl.ID == "plan_free" {
					return pl.MaxDomains
				}
			}
		}
		t.Fatal("plan_free not in the catalog")
		return -1
	}

	// No limit on the plan: the platform default shows in the catalog and in the list.
	if got := catalogLimit(); got != 3 {
		t.Fatalf("catalog default: %d", got)
	}
	if l := list(); l.Limit != 3 || l.Used != 0 {
		t.Fatalf("list default: %d/%d", l.Used, l.Limit)
	}

	one := 1
	setLimit(&one)
	if got := catalogLimit(); got != 1 {
		t.Fatalf("catalog: %d", got)
	}
	if err := add("one.customer.com"); err != nil {
		t.Fatal(err)
	}
	if c, reason := code(add("two.customer.com")); c != api.CodeFailedPrecondition || reason != "domain_limit" {
		t.Fatalf("second domain on a limit of 1: %s %s", c, reason)
	}
	if l := list(); l.Limit != 1 || l.Used != 1 {
		t.Fatalf("list: %d/%d", l.Used, l.Limit)
	}

	// Lowering the limit below what is there grandfathers what exists.
	zero := 0
	setLimit(&zero)
	if l := list(); l.Limit != 0 || l.Used != 1 || len(l.Items) != 2 {
		t.Fatalf("grandfathered: %+v", l)
	}
	if c, reason := code(add("three.customer.com")); c != api.CodeFailedPrecondition || reason != "plan_no_domains" {
		t.Fatalf("a plan with no domains: %s %s", c, reason)
	}
	if got := catalogLimit(); got != 0 {
		t.Fatalf("catalog: %d", got)
	}

	// Back to NULL: the default again.
	setLimit(nil)
	if err := add("three.customer.com"); err != nil {
		t.Fatal(err)
	}
	if l := list(); l.Limit != 3 || l.Used != 2 {
		t.Fatalf("list: %d/%d", l.Used, l.Limit)
	}
}
