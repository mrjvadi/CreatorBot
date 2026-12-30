package main

// Step 10: custom domains, end to end (edge DESIGN §۵, §۸). A test product
// (webprobe) is bought by a second user, reached through the real edged (local
// CA) and moved from its default name to a customer's own domain and back,
// with DNS answered by fakedns from a file this driver rewrites.

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
	moneyv1 "github.com/mrjvadi/platform-contracts/money/v1"
	walletv1 "github.com/mrjvadi/platform-contracts/wallet/v1"
	"github.com/mrjvadi/platform-sdk-go/natsx"
)

const (
	wpProduct = "prod-webprobe"
	wpSlug    = "webprobe"
	wpVersion = "ver-webprobe-1"
	wpPlan    = "plan-webprobe-dev"
	wpPlanNo  = "plan-webprobe-nodomain" // a plan that does not include custom domains
	wpUser    = "900000002"
	wpUserNo  = "900000003"

	// Not .test: creator refuses reserved TLDs (internal/domains.reservedTLDs). No
	// query for it ever leaves the stack: creator asks only fakedns.
	customHost = "shop.customer-e2e.com"
	pendHost   = "pending.customer-e2e.com" // added, never given DNS
	thirdHost  = "third.customer-e2e.com"   // refused: over the plan's limit
	edgeTarget = "edge.bots.test"
	edgeIP     = "10.99.53.3"
	edgeAddr   = "127.0.0.1:58443"
	edgeCtr    = "devstack-edged"
	adminMark  = "ADMIN-PAGE-SECRET"
)

// seedWebprobe adds the test product to the catalog (idempotent).
func seedWebprobe(ctx context.Context, tx pgx.Tx, ref string) error {
	for _, s := range []struct {
		sql  string
		args []any
	}{
		{`insert into products (id, slug, title, description) values ($1,$2,'Webprobe (test)','Dev stack test product, not real')
		  on conflict (id) do nothing`, []any{wpProduct, wpSlug}},
		{`insert into product_versions (id, product_id, version, artifact_ref, released, memory_mb)
		  values ($1,$2,'1.0.0',$3,true,64)
		  on conflict (id) do update set artifact_ref = excluded.artifact_ref, released = true, memory_mb = 64`,
			[]any{wpVersion, wpProduct, ref}},
		{`insert into plans (id, product_id, version_id, title, price_minor, price_asset, term_days, renewable, grace_period_days, free)
		  values ($1,$2,$3,'Webprobe dev',$4,'TON',30,true,3,false)
		  on conflict (id) do nothing`, []any{wpPlan, wpProduct, wpVersion, oneTON}},
		{`update plans set max_domains = 2 where id = $1`, []any{wpPlan}},
		{`insert into plans (id, product_id, version_id, title, price_minor, price_asset, term_days, renewable, grace_period_days, free, max_domains)
		  values ($1,$2,$3,'Webprobe no domains',$4,'TON',30,true,3,false,0)
		  on conflict (id) do update set max_domains = 0`, []any{wpPlanNo, wpProduct, wpVersion, oneTON}},
	} {
		if _, err := tx.Exec(ctx, s.sql, s.args...); err != nil {
			return fmt.Errorf("seed webprobe: %w", err)
		}
	}
	return nil
}

// probe is the JSON webprobe's public page returns.
type probe struct {
	Page      string `json:"page"`
	PublicURL string `json:"public_url"`
	Host      string `json:"host"`
	Instance  string `json:"instance"`
	XPlat     string `json:"x_platform_instance"`
	XFF       string `json:"xff"`
	XFH       string `json:"x_forwarded_host"`
	Fwd       string `json:"forwarded"`
}

// edgeClient talks to edged at 127.0.0.1:58443 whatever the URL host is, and
// verifies the server certificate against the edge's local CA for that host.
type edgeClient struct {
	roots *x509.CertPool
}

func (c *edgeClient) do(host, path string, hdr map[string]string) (int, string, error) {
	return c.doSNI(host, host, path, hdr)
}

// doSNI sends Host: host over a TLS connection whose SNI is sni.
func (c *edgeClient) doSNI(sni, host, path string, hdr map[string]string) (int, string, error) {
	tr := &http.Transport{
		DisableKeepAlives: true,
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, network, edgeAddr)
		},
		TLSClientConfig:     &tls.Config{RootCAs: c.roots, ServerName: sni},
		TLSHandshakeTimeout: 8 * time.Second,
	}
	defer tr.CloseIdleConnections()
	req, err := http.NewRequest(http.MethodGet, "https://"+sni+path, nil)
	if err != nil {
		return 0, "", err
	}
	req.Host = host
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	cl := &http.Client{Transport: tr, Timeout: 15 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := cl.Do(req)
	if err != nil {
		return 0, "", err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
	return resp.StatusCode, string(b), nil
}

func (c *edgeClient) probe(host string, hdr map[string]string) (probe, error) {
	code, body, err := c.do(host, "/", hdr)
	if err != nil {
		return probe{}, err
	}
	if code != 200 {
		return probe{}, fmt.Errorf("GET https://%s/: status %d", host, code)
	}
	var p probe
	if err := json.Unmarshal([]byte(body), &p); err != nil {
		return probe{}, fmt.Errorf("GET https://%s/: not the probe page: %.80q", host, body)
	}
	// The edge gives the product the upstream as Host and the name the client
	// used in Forwarded: host=... (RFC 7239); that is the "host" to assert on.
	for _, part := range strings.Split(p.Fwd, ";") {
		if v, ok := strings.CutPrefix(strings.TrimSpace(part), "host="); ok {
			p.XFH = strings.Trim(v, `"`)
		}
	}
	return p, nil
}

// until polls f every 2s until it returns nil or the time is up.
func until(d time.Duration, f func() error) error {
	end := time.Now().Add(d)
	for {
		err := f()
		if err == nil {
			return nil
		}
		if time.Now().After(end) {
			return err
		}
		time.Sleep(2 * time.Second)
	}
}

func check(n string, ok bool, format string, a ...any) error {
	msg := fmt.Sprintf(format, a...)
	if !ok {
		return fmt.Errorf("[10%s] FAIL: %s", n, msg)
	}
	step(10, "%s. %s: OK", n, msg)
	return nil
}

// writeZone atomically replaces the fakedns zone file (world-readable).
func (r *runner) writeZone(txt map[string][]string, cname map[string]string) error {
	z := map[string]any{"txt": txt, "cname": cname, "a": map[string][]string{edgeTarget: {edgeIP}}}
	b, _ := json.Marshal(z)
	dir := filepath.Dir(r.zoneFile)
	tmp, err := os.CreateTemp(dir, ".zone-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(b); err != nil {
		return err
	}
	if err := tmp.Chmod(0o644); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), r.zoneFile)
}

func (r *runner) domReq(subj, instance, host string) (creatorv1.Domain, error) {
	return r.domReqAs(wpUser, subj, instance, host)
}

func (r *runner) domReqAs(user, subj, instance, host string) (creatorv1.Domain, error) {
	return natsx.Request[creatorv1.DomainRequest, creatorv1.Domain](context.Background(), r.nc, subj,
		creatorv1.DomainRequest{Caller: r.caller, User: "user:" + user, Instance: instance, Host: host})
}

func (r *runner) domainList(user, instance string) (creatorv1.DomainList, error) {
	return natsx.Request[creatorv1.InstanceRequest, creatorv1.DomainList](context.Background(), r.nc, creatorv1.SubjDomains,
		creatorv1.InstanceRequest{Caller: r.caller, User: "user:" + user, Instance: instance})
}

func (r *runner) domains(instance string) (map[string]creatorv1.Domain, error) {
	l, err := r.domainList(wpUser, instance)
	if err != nil {
		return nil, err
	}
	m := map[string]creatorv1.Domain{}
	for _, d := range l.Items {
		m[d.Host] = d
	}
	return m, nil
}

// buy tops the user up and buys one plan of webprobe (idempotent keys), then
// waits for the purchase to complete and returns its instance.
func (r *runner) buy(ctx context.Context, uid, plan, title, username string) (creatorv1.Instance, error) {
	user := "user:" + uid
	var inst creatorv1.Instance
	if _, err := natsx.Request[walletv1.TransferRequest, walletv1.PayReply](ctx, r.nc, walletv1.SubjTransfer, walletv1.TransferRequest{
		Caller: r.treasuryCaller, IdempotencyKey: "devstack-topup-" + uid,
		From: walletv1.Party{Kind: walletv1.PartySystem, ID: "treasury"}, To: walletv1.Party{Kind: walletv1.PartyUser, ID: uid},
		Amount: moneyv1.MustPositive(moneyv1.AssetTON, 5*oneTON), Reason: "topup",
	}); err != nil {
		return inst, fmt.Errorf("topup: %w", err)
	}
	key := "devstack-purchase-wp-" + uid
	if plan != wpPlan {
		key = "devstack-purchase-" + plan + "-" + uid
	}
	pur, err := natsx.Request[creatorv1.PurchaseRequest, creatorv1.Purchase](ctx, r.nc, creatorv1.SubjPurchase, creatorv1.PurchaseRequest{
		Caller: r.caller, User: user, Plan: plan, Title: title, Username: username,
		Settings: []byte(`{}`), Key: key,
	})
	if err != nil {
		return inst, fmt.Errorf("purchase: %w", err)
	}
	err = until(3*time.Minute, func() error {
		pl, err := natsx.Request[creatorv1.ForUser, creatorv1.PurchaseList](ctx, r.nc, creatorv1.SubjPurchases, creatorv1.ForUser{Caller: r.caller, User: user})
		if err != nil {
			return err
		}
		var cur *creatorv1.Purchase
		for i := range pl.Items {
			if pl.Items[i].ID == pur.ID {
				cur = &pl.Items[i]
			}
		}
		if cur == nil {
			return fmt.Errorf("purchase not listed")
		}
		if cur.State == "failed" || cur.State == "refused" {
			return fmt.Errorf("purchase %s: %s", cur.State, cur.Failure)
		}
		if cur.State != "completed" {
			return fmt.Errorf("purchase state %s", cur.State)
		}
		il, err := natsx.Request[creatorv1.ForUser, creatorv1.InstanceList](ctx, r.nc, creatorv1.SubjInstances, creatorv1.ForUser{Caller: r.caller, User: user})
		if err != nil {
			return err
		}
		for _, i := range il.Items {
			if i.ID == cur.Instance {
				inst = i
			}
		}
		if inst.Observed != "running" {
			return fmt.Errorf("instance observed=%q failure=%q", inst.Observed, inst.Failure)
		}
		return nil
	})
	return inst, err
}

// reason is the machine-readable reason of a refusal ("" if err is not one).
func reason(err error) string { return errorsv1.Reason(err) }

// publicURLIs waits until the product's own page reports want as public_url
// (its instance was restarted with the new PRODUCT_PUBLIC_URL).
func publicURLIs(ec *edgeClient, host, want string) error {
	return until(90*time.Second, func() error {
		pp, e := ec.probe(host, nil)
		if e != nil {
			return e
		}
		if pp.PublicURL != want {
			return fmt.Errorf("public_url still %s", pp.PublicURL)
		}
		return nil
	})
}

func (r *runner) publicURL(instance string) (string, error) {
	l, err := natsx.Request[creatorv1.ForUser, creatorv1.InstanceList](context.Background(), r.nc, creatorv1.SubjInstances,
		creatorv1.ForUser{Caller: r.caller, User: "user:" + wpUser})
	if err != nil {
		return "", err
	}
	for _, i := range l.Items {
		if i.ID == instance {
			return i.PublicURL, nil
		}
	}
	return "", fmt.Errorf("instance %s not listed", instance)
}

// dockerOut runs the host's docker CLI (devstack tooling only).
func dockerOut(args ...string) (string, error) {
	out, err := exec.Command("docker", args...).CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

func (r *runner) customDomains(ctx context.Context) (err error) {
	step(10, "custom domains through edged (local CA), fakedns and a test product")
	// a. buy the webprobe plan for the second user.
	inst, err := r.buy(ctx, wpUser, wpPlan, "devstack webprobe", "webprobe_bot")
	if err != nil {
		return fmt.Errorf("[10a] %w", err)
	}
	defHost := strings.TrimSuffix(strings.TrimPrefix(inst.PublicURL, "https://"), "")
	defURL := inst.PublicURL
	if err := check("a", strings.HasPrefix(defURL, "https://") && strings.HasSuffix(defURL, ".bots.test") && !strings.Contains(defHost, "/"),
		"instance %s running, PublicURL=%s", inst.ID, defURL); err != nil {
		return err
	}

	// The local CA the edge issues from.
	tmp, err := os.MkdirTemp("", "e2e-edge-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	caFile := filepath.Join(tmp, "ca.crt")
	if out, err := dockerOut("cp", edgeCtr+":/certs/local-ca/ca.crt", caFile); err != nil {
		return fmt.Errorf("[10b] copy the edge CA: %v: %s", err, out)
	}
	pem, err := os.ReadFile(caFile)
	if err != nil {
		return err
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(pem) {
		return fmt.Errorf("[10b] edge CA is not a PEM certificate")
	}
	ec := &edgeClient{roots: roots}

	// Start clean, whatever an earlier run left in DNS.
	if err := r.writeZone(map[string][]string{}, map[string]string{}); err != nil {
		return err
	}
	// ... and in the instance's domain list (a failed earlier run).
	if m, e := r.domains(inst.ID); e == nil {
		for h, d := range m {
			if d.Kind == creatorv1.DomainCustom && d.State != creatorv1.DomainRemoved {
				if _, e := r.domReq(creatorv1.SubjDomainRemove, inst.ID, h); e != nil {
					return fmt.Errorf("[10b] clean up leftover %s: %w", h, e)
				}
			}
		}
	}
	if err := publicURLIs(&edgeClient{roots: roots}, defHost, defURL); err != nil {
		return fmt.Errorf("[10b] public_url not back to the default: %w", err)
	}

	// b. the default host through the edge.
	var p probe
	if err = until(60*time.Second, func() (e error) {
		p, e = ec.probe(defHost, map[string]string{"X-Forwarded-For": "6.6.6.6", "Forwarded": "for=6.6.6.6", "X-Real-IP": "6.6.6.6"})
		return e
	}); err != nil {
		return fmt.Errorf("[10b] default host via edge: %w", err)
	}
	if err := check("b", p.PublicURL == defURL && p.XFH == defHost && p.XPlat == inst.ID && p.Instance != "",
		"https://%s/ -> public_url=%s x_forwarded_host=%s x_platform_instance=%s (own Host is the upstream, %s; cert verified by local CA)", defHost, p.PublicURL, p.XFH, p.XPlat, p.Host); err != nil {
		return fmt.Errorf("%w (probe=%+v, want instance %s)", err, p, inst.ID)
	}
	if err := check("b", p.XFF != "" && !strings.Contains(p.XFF, "6.6.6.6") && !strings.Contains(p.Fwd, "6.6.6.6"),
		"spoofed X-Forwarded-For/Forwarded not passed on (xff=%q forwarded=%q)", p.XFF, p.Fwd); err != nil {
		return err
	}
	if _, body, err := ec.do(defHost, "/link", nil); err != nil || body != defURL+"/sub/abc" {
		return fmt.Errorf("[10b] /link = %q (err %v), want %s/sub/abc", body, err, defURL)
	}
	step(10, "b. /link -> %s/sub/abc: OK", defURL)

	// c. add a custom domain; before DNS it stays pending.
	d, err := r.domReq(creatorv1.SubjDomainAdd, inst.ID, customHost)
	if err != nil {
		return fmt.Errorf("[10c] domain.add: %w", err)
	}
	if err := check("c", d.State == creatorv1.DomainPending && d.TXTName == "_platform-verify."+customHost && strings.HasPrefix(d.TXTValue, "pv1-") && d.Target == edgeTarget,
		"domain.add %s -> state=%s txt=%s target=%s", customHost, d.State, d.TXTName, d.Target); err != nil {
		return err
	}
	d, err = r.domReq(creatorv1.SubjDomainVerify, inst.ID, customHost)
	if err != nil {
		return fmt.Errorf("[10c] domain.verify (no DNS): %w", err)
	}
	if err := check("c", d.State == creatorv1.DomainPending && strings.HasPrefix(d.Failure, "txt_missing"),
		"domain.verify before DNS -> state=%s failure=%q", d.State, d.Failure); err != nil {
		return err
	}

	// c2. what the plan allows: the catalog shows it, the list counts it, the
	// cap and a plan without domains refuse with their own reasons.
	cat, err := natsx.Request[creatorv1.CatalogRequest, creatorv1.Catalog](ctx, r.nc, creatorv1.SubjCatalog, creatorv1.CatalogRequest{Caller: r.caller})
	if err != nil {
		return fmt.Errorf("[10c] catalog: %w", err)
	}
	planCap := map[string]int{}
	for _, pr := range cat.Products {
		for _, pl := range pr.Plans {
			planCap[pl.ID] = pl.MaxDomains
		}
	}
	if _, ok := planCap[wpPlanNo]; !ok {
		return fmt.Errorf("[10c] catalog does not list %s (%v)", wpPlanNo, planCap)
	}
	if err := check("c", planCap[wpPlan] == 2 && planCap[wpPlanNo] == 0, "catalog shows max_domains=%d for %s and %d for %s", planCap[wpPlan], wpPlan, planCap[wpPlanNo], wpPlanNo); err != nil {
		return err
	}
	if _, err = r.domReq(creatorv1.SubjDomainAdd, inst.ID, pendHost); err != nil {
		return fmt.Errorf("[10c] domain.add (second): %w", err)
	}
	dl, err := r.domainList(wpUser, inst.ID)
	if err != nil {
		return fmt.Errorf("[10c] domains: %w", err)
	}
	if err := check("c", dl.Limit == 2 && dl.Used == 2, "domains -> limit=%d used=%d", dl.Limit, dl.Used); err != nil {
		return err
	}
	_, err = r.domReq(creatorv1.SubjDomainAdd, inst.ID, thirdHost)
	if err := check("c", err != nil && reason(err) == "domain_limit", "third domain on a limit of 2 -> refused (%s)", reason(err)); err != nil {
		return err
	}
	_, err = r.domReq(creatorv1.SubjDomainMain, inst.ID, pendHost)
	if err := check("c", err != nil && reason(err) == "not_active", "domain.main on a pending host -> refused (%s)", reason(err)); err != nil {
		return err
	}
	inst3, err := r.buy(ctx, wpUserNo, wpPlanNo, "devstack webprobe no domains", "webprobe_nodom_bot")
	if err != nil {
		return fmt.Errorf("[10c] third user's purchase: %w", err)
	}
	_, err = r.domReqAs(wpUserNo, creatorv1.SubjDomainAdd, inst3.ID, thirdHost)
	if err := check("c", err != nil && reason(err) == "plan_no_domains", "domain.add on a plan with max_domains=0 -> refused (%s)", reason(err)); err != nil {
		return err
	}
	dl3, err := r.domainList(wpUserNo, inst3.ID)
	if err := check("c", err == nil && dl3.Limit == 0 && dl3.Used == 0, "that instance's domains -> limit=%d used=%d (err %v)", dl3.Limit, dl3.Used, err); err != nil {
		return err
	}

	// d. publish DNS, verify. A newly active domain does NOT become the main
	// address by itself; the owner picks it (domain.main).
	txt := map[string][]string{d.TXTName: {d.TXTValue}}
	if err := r.writeZone(txt, map[string]string{customHost: edgeTarget}); err != nil {
		return err
	}
	customURL := "https://" + customHost
	d, err = r.domReq(creatorv1.SubjDomainVerify, inst.ID, customHost)
	if err != nil {
		return fmt.Errorf("[10d] domain.verify: %w", err)
	}
	if err := check("d", d.State == creatorv1.DomainActive && !d.Canonical && !d.Preferred, "domain.verify with DNS -> state=%s canonical=%v preferred=%v failure=%q", d.State, d.Canonical, d.Preferred, d.Failure); err != nil {
		return err
	}
	// Give creator time to (wrongly) reconfigure; the container must not restart.
	ctrName, haveCtr := r.containerOf(inst.ID)
	startedAt := ""
	if haveCtr {
		startedAt, _ = dockerOut("inspect", "-f", "{{.State.StartedAt}}", ctrName)
	}
	time.Sleep(12 * time.Second)
	m, err := r.domains(inst.ID)
	if err != nil {
		return err
	}
	if err := check("d", m[customHost].State == creatorv1.DomainActive && !m[customHost].Canonical && m[defHost].Canonical && m[defHost].Preferred,
		"custom domain is active but canonical is still the default (%s)", defHost); err != nil {
		return err
	}
	pp, err := ec.probe(defHost, nil)
	if err != nil {
		return fmt.Errorf("[10d] default host: %w", err)
	}
	u, uerr := r.publicURL(inst.ID)
	nowStarted := ""
	if haveCtr {
		nowStarted, _ = dockerOut("inspect", "-f", "{{.State.StartedAt}}", ctrName)
	}
	if err := check("d", pp.PublicURL == defURL && uerr == nil && u == defURL && nowStarted == startedAt,
		"public_url still %s (Instance.PublicURL=%s), no restart", pp.PublicURL, u); err != nil {
		return err
	}

	// d2. the owner picks the custom domain as the main address.
	d, err = r.domReq(creatorv1.SubjDomainMain, inst.ID, customHost)
	if err != nil {
		return fmt.Errorf("[10d] domain.main: %w", err)
	}
	if err := check("d", d.State == creatorv1.DomainActive && d.Canonical && d.Preferred, "domain.main %s -> canonical=%v preferred=%v", customHost, d.Canonical, d.Preferred); err != nil {
		return err
	}
	if err = publicURLIs(ec, defHost, customURL); err != nil {
		return fmt.Errorf("[10d] instance never reconfigured to %s: %w", customURL, err)
	}
	step(10, "d. instance restarted: product's public_url = %s: OK", customURL)
	if u, err := r.publicURL(inst.ID); err != nil || u != customURL {
		return fmt.Errorf("[10d] Instance.PublicURL = %q (err %v), want %s", u, err, customURL)
	}
	if err = until(30*time.Second, func() (e error) { p, e = ec.probe(customHost, nil); return e }); err != nil {
		return fmt.Errorf("[10d] custom host via edge (certificate issued on demand?): %w", err)
	}
	if err := check("d", p.XFH == customHost && p.XPlat == inst.ID && p.PublicURL == customURL,
		"https://%s/ via edge (on-demand cert, chain verified) -> same instance %s, x_forwarded_host=%s", customHost, p.XPlat, p.XFH); err != nil {
		return err
	}
	if _, body, err := ec.do(customHost, "/link", nil); err != nil || body != customURL+"/sub/abc" {
		return fmt.Errorf("[10d] /link = %q (err %v), want %s/sub/abc", body, err, customURL)
	}
	step(10, "d. /link -> %s/sub/abc: OK", customURL)

	// e. the old default link still reaches the instance.
	p, err = ec.probe(defHost, nil)
	if err != nil {
		return fmt.Errorf("[10e] default host after switching: %w", err)
	}
	code, body, err := ec.do(defHost, "/sub/abc", nil)
	if err := check("e", p.XPlat == inst.ID && p.XFH == defHost && err == nil && code == 200 && strings.Contains(body, "/sub/abc"),
		"old default host still routes to %s (GET /sub/abc -> %d)", p.XPlat, code); err != nil {
		return err
	}

	// f. the admin port is not reachable through the edge.
	var leaked []string
	for _, path := range []string{"/", "/admin", "/admin/", "/..%2f", "//", "/panel", "/%2e%2e/"} {
		for _, h := range []string{defHost, customHost} {
			_, b, _ := ec.do(h, path, nil)
			if strings.Contains(b, adminMark) {
				leaked = append(leaked, h+path)
			}
		}
	}
	// Positive control: the admin page does exist on :8081 of the container.
	ctrl := "not checked"
	if name, ok := r.containerOf(inst.ID); ok {
		a, _ := dockerOut("run", "--rm", "--network", "platform-products", "--memory", "32m", "--cpus", "0.2", "--entrypoint", "wget", "postgres:16-alpine", "-q", "-T", "3", "-O", "-", "http://"+name+":8081/")
		if !strings.Contains(a, adminMark) {
			return fmt.Errorf("[10f] control failed: admin page not served on %s:8081 (%q)", name, a)
		}
		ctrl = "admin page does exist on " + name + ":8081"
	}
	if err := check("f", len(leaked) == 0, "admin page never served via edge on 7 paths x 2 hosts (%s); leaked=%v", ctrl, leaked); err != nil {
		return err
	}

	// g. unknown host: 404, and no certificate for it.
	code, _, err = ec.doSNI(defHost, "evil.example", "/", nil)
	if err := check("g", err == nil && code == 404, "unknown Host evil.example -> %d (err %v)", code, err); err != nil {
		return err
	}
	conn, derr := tls.DialWithDialer(&net.Dialer{Timeout: 5 * time.Second}, "tcp", edgeAddr, &tls.Config{ServerName: "evil.example", InsecureSkipVerify: true}) //nolint:gosec // probing for a certificate
	hsDesc := "handshake refused"
	if derr == nil {
		cs := conn.ConnectionState()
		conn.Close()
		for _, c := range cs.PeerCertificates {
			if c.VerifyHostname("evil.example") == nil {
				return fmt.Errorf("[10g] edge presented a certificate valid for evil.example")
			}
		}
		hsDesc = "handshake gave no certificate for the name"
	}
	cdir := filepath.Join(tmp, "certs")
	if out, err := dockerOut("cp", edgeCtr+":/certs", cdir); err != nil {
		return fmt.Errorf("[10g] copy cert dir: %v: %s", err, out)
	}
	var withEvil, withCustom int
	_ = filepath.Walk(cdir, func(path string, _ os.FileInfo, _ error) error {
		if strings.Contains(path, "evil.example") {
			withEvil++
		}
		if strings.Contains(path, customHost) {
			withCustom++
		}
		return nil
	})
	if err := check("g", withEvil == 0 && withCustom > 0, "%s; cert dir has %d files for evil.example and %d for %s", hsDesc, withEvil, withCustom, customHost); err != nil {
		return err
	}

	// h. DNS no longer points here: the preferred custom host dangles, the
	// default is canonical again (still routed), the choice is remembered.
	if err := r.writeZone(txt, map[string]string{}); err != nil {
		return err
	}
	err = until(90*time.Second, func() error {
		m, e := r.domains(inst.ID)
		if e != nil {
			return e
		}
		if m[customHost].State != creatorv1.DomainDangling {
			return fmt.Errorf("state %s", m[customHost].State)
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("[10h] domain never went dangling: %w", err)
	}
	m, _ = r.domains(inst.ID)
	if err := check("h", !m[customHost].Canonical && m[customHost].Preferred && m[defHost].Canonical,
		"CNAME removed -> %s dangling (failure %q), canonical = default, still preferred", customHost, m[customHost].Failure); err != nil {
		return err
	}
	if err = publicURLIs(ec, defHost, defURL); err != nil {
		return fmt.Errorf("[10h] instance never reconfigured back to %s: %w", defURL, err)
	}
	step(10, "h. instance restarted: product's public_url = %s again: OK", defURL)
	if u, err := r.publicURL(inst.ID); err != nil || u != defURL {
		return fmt.Errorf("[10h] Instance.PublicURL = %q (err %v), want %s", u, err, defURL)
	}
	p, err = ec.probe(customHost, nil)
	if err := check("h", err == nil && p.XPlat == inst.ID, "dangling host %s still routes to %s (err %v)", customHost, p.XPlat, err); err != nil {
		return err
	}

	// h2. DNS recovers: the preferred host is canonical again by itself.
	if err := r.writeZone(txt, map[string]string{customHost: edgeTarget}); err != nil {
		return err
	}
	err = until(90*time.Second, func() error {
		m, e := r.domains(inst.ID)
		if e != nil {
			return e
		}
		if c := m[customHost]; c.State != creatorv1.DomainActive || !c.Canonical {
			return fmt.Errorf("state %s canonical=%v", c.State, c.Canonical)
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("[10h] domain never recovered: %w", err)
	}
	if err = publicURLIs(ec, defHost, customURL); err != nil {
		return fmt.Errorf("[10h] instance never went back to %s: %w", customURL, err)
	}
	step(10, "h. CNAME restored -> %s active and canonical again by itself, public_url = %s: OK", customHost, customURL)

	// h3. the owner goes back to the default address.
	d, err = r.domReq(creatorv1.SubjDomainMain, inst.ID, defHost)
	if err != nil {
		return fmt.Errorf("[10h] domain.main (default): %w", err)
	}
	if err := check("h", d.Canonical && d.Preferred, "domain.main %s -> canonical=%v preferred=%v", defHost, d.Canonical, d.Preferred); err != nil {
		return err
	}
	if err = publicURLIs(ec, defHost, defURL); err != nil {
		return fmt.Errorf("[10h] instance never went back to %s: %w", defURL, err)
	}
	m, _ = r.domains(inst.ID)
	if err := check("h", m[customHost].State == creatorv1.DomainActive && !m[customHost].Canonical && !m[customHost].Preferred,
		"public_url = %s; %s still active but no longer preferred", defURL, customHost); err != nil {
		return err
	}

	// i. remove: the host is gone. Remove it while it is the preferred one
	// (the default must take over).
	if _, err = r.domReq(creatorv1.SubjDomainMain, inst.ID, customHost); err != nil {
		return fmt.Errorf("[10i] domain.main (custom again): %w", err)
	}
	if err = publicURLIs(ec, defHost, customURL); err != nil {
		return fmt.Errorf("[10i] instance never went to %s: %w", customURL, err)
	}
	if d, err = r.domReq(creatorv1.SubjDomainRemove, inst.ID, customHost); err != nil {
		return fmt.Errorf("[10i] domain.remove: %w", err)
	}
	err = until(60*time.Second, func() error {
		code, _, e := ec.do(customHost, "/", nil)
		if e == nil && code == 404 {
			return nil
		}
		return fmt.Errorf("status %d err %v", code, e)
	})
	if err := check("i", err == nil, "domain.remove of the preferred host (state %s) -> %s now 404 via edge (%v)", d.State, customHost, err); err != nil {
		return err
	}
	if err = publicURLIs(ec, defHost, defURL); err != nil {
		return fmt.Errorf("[10i] default did not become canonical after removal: %w", err)
	}
	m, _ = r.domains(inst.ID)
	if err := check("i", m[defHost].Canonical && m[defHost].Preferred, "default is canonical again, public_url = %s", defURL); err != nil {
		return err
	}
	if p, err = ec.probe(defHost, nil); err != nil || p.XPlat != inst.ID {
		return fmt.Errorf("[10i] default host broke after removal: %v", err)
	}
	// Leave no pending host behind: the plan's two places are free again.
	if _, err = r.domReq(creatorv1.SubjDomainRemove, inst.ID, pendHost); err != nil {
		return fmt.Errorf("[10i] remove %s: %w", pendHost, err)
	}
	step(10, "i. default host still serves the instance after removal: OK")
	return nil
}

// containerOf finds the running inst-* container whose PRODUCT_INSTANCE_ID is id.
func (r *runner) containerOf(id string) (string, bool) {
	names, err := dockerOut("ps", "--filter", "name=inst-", "--format", "{{.Names}}")
	if err != nil {
		return "", false
	}
	for _, n := range strings.Fields(names) {
		env, _ := dockerOut("inspect", "-f", "{{range .Config.Env}}{{println .}}{{end}}", n)
		if strings.Contains(env, "PRODUCT_INSTANCE_ID="+id+"\n") || strings.HasSuffix(env, "PRODUCT_INSTANCE_ID="+id) {
			return n, true
		}
	}
	return "", false
}
