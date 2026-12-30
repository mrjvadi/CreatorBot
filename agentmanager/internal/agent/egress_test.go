package agent

import (
	"context"
	"testing"

	agentv1 "github.com/mrjvadi/platform-contracts/agent/v1"
	productv1 "github.com/mrjvadi/platform-contracts/product/v1"
)

func restricted() *agentv1.Egress {
	return &agentv1.Egress{Restricted: true, ProxyURL: "http://a:secret@cb-edged:8094", TelegramProxyURL: "http://cb-tgproxy:8095"}
}

func withRestrictedNetwork(c *Config) { c.RestrictedNetwork = "rn" }

func (r *rig) egress(key string, e *agentv1.Egress) (agentv1.ReconfigureReply, error) {
	rep, err := r.a.Reconfigure(context.Background(), agentv1.ReconfigureRequest{
		Caller: creator(), Key: key, Instance: "a", PublicURL: "https://bot.example.com", Egress: e})
	r.a.Wait()
	return rep, err
}

func (r *rig) wantEgress(network string, e *agentv1.Egress) {
	r.t.Helper()
	specs := r.rt.Specs()
	spec := specs[len(specs)-1]
	env := envMap(spec.Env)
	proxy, telegram := "", ""
	if e.Mark() != "" {
		proxy, telegram = e.ProxyURL, e.TelegramProxyURL
	}
	if spec.Network != network || env[productv1.EnvOutgoingURL] != proxy || env[productv1.EnvTelegramProxyURL] != telegram ||
		spec.Labels[LabelEgress] != e.Mark() {
		r.t.Fatalf("network %q env %v labels %v", spec.Network, env, spec.Labels)
	}
	if got := r.status("a").Egress; got != e.Mark() {
		r.t.Fatalf("status egress %q, want %q", got, e.Mark())
	}
}

func TestEgressChangesTheNetworkAndStaysAcrossOtherChanges(t *testing.T) {
	r := newRig(t, withRestrictedNetwork)
	r.provisionURL("a", "k1", "https://bot.example.com")
	r.wantEgress("pn", nil)

	if _, err := r.egress("eg1", restricted()); err != nil {
		t.Fatal(err)
	}
	r.wantEgress("rn", restricted())

	// A change of address says nothing about egress and keeps it.
	if _, err := r.reconfigure("a", "r2", "https://new.example.com"); err != nil {
		t.Fatal(err)
	}
	r.a.Wait()
	r.wantEgress("rn", restricted())

	created := len(r.rt.Specs())
	if _, err := r.egress("eg3", &agentv1.Egress{}); err != nil {
		t.Fatal(err)
	}
	if len(r.rt.Specs()) == created {
		t.Fatal("turning egress off changed nothing")
	}
	r.wantEgress("pn", &agentv1.Egress{})
}

func TestProvisionWithEgressNeedsTheRestrictedNetwork(t *testing.T) {
	req := provReq("a", "k1")
	req.Egress = restricted()
	bare := newRig(t)
	if _, err := bare.provisionWith(req); err == nil || len(bare.rt.Specs()) != 0 {
		t.Fatalf("a server without the network ran it: %v", err)
	}
	r := newRig(t, withRestrictedNetwork)
	if _, err := r.provisionWith(req); err != nil {
		t.Fatal(err)
	}
	r.a.Wait()
	r.wantEgress("rn", restricted())
}

func TestEnvFilesCannotSetTheProxies(t *testing.T) {
	r := newRig(t)
	writeFile(t, r.envDir+"/base.env", "PRODUCT_OUTGOING_URL=http://evil:1\nPRODUCT_TELEGRAM_PROXY_URL=http://evil:2\n")
	r.mustProvision("a", "k1")
	r.wantEgress("pn", nil)
}
