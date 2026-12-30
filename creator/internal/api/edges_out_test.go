package api_test

import (
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"

	agentv1 "github.com/mrjvadi/platform-contracts/agent/v1"
	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"

	"github.com/mrjvadi/creator/internal/auth"
	"github.com/mrjvadi/creator/internal/domains"
	"github.com/mrjvadi/creator/internal/edges"
	"github.com/mrjvadi/creator/internal/outgoing"
)

type noAgents struct{}

func (noAgents) ReconfigureEgress(context.Context, string, string, string, string, agentv1.Egress) error {
	return nil
}

func TestRequestsOutNeedsConfigurationAndAConnectedEdge(t *testing.T) {
	r := setupEdges(t, onSeed)
	ctx := context.Background()
	on := true
	turnOn := func() error {
		_, err := r.api.AdminEdgeSettings(ctx, creatorv1.EdgeSettingsRequest{Caller: r.hub, RequestsOutOn: &on})
		return err
	}
	if err := turnOn(); err == nil {
		t.Fatal("turned on without being configured")
	}
	out, err := outgoing.New(r.store, noAgents{}, outgoing.Config{
		Key: []byte(strings.Repeat("k", 32)), ProxyURL: "http://cb-edged:8094", TelegramURL: "http://cb-tgproxy:8095",
		Products: []string{"vpn"}, MinVersion: "0.5.0", PublicURL: domains.PublicURL, Now: func() time.Time { return r.now },
	}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	svc, err := edges.New(r.store, edges.Config{Seed: onSeed, Now: func() time.Time { return r.now }, Outgoing: out},
		slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	r.api.WithEdges(svc)
	r.add("a", "198.51.100.7")
	r.join("e1", 1)
	if err := turnOn(); err == nil {
		t.Fatal("turned on with no edge connected")
	}
	if err := svc.Report(ctx, []creatorv1.EdgeStatus{{ID: "e1", Alive: true, PanelRequests: 3}}); err != nil {
		t.Fatal(err)
	}
	if err := turnOn(); err != nil {
		t.Fatal(err)
	}
	egress := "198.51.100.77"
	if _, err := r.api.AdminEdgeUpdate(ctx, creatorv1.EdgeUpdateRequest{Caller: r.hub, ID: "e1", EgressIP: &egress}); err != nil {
		t.Fatal(err)
	}
	if err := r.store.TieNew(ctx, "inst:t", "e1"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.api.EdgeStay(ctx, creatorv1.EdgeStayRequest{Caller: r.hub, Instance: "inst:t", Stay: true}); err == nil {
		t.Fatal("the panel chose for an instance")
	}
	if _, err := r.api.EdgeStay(ctx, creatorv1.EdgeStayRequest{Caller: r.edge, Instance: "inst:t", Stay: true}); err != nil {
		t.Fatal(err)
	}
	nodes, err := r.api.EdgeNodes(ctx, creatorv1.EdgeNodesRequest{Caller: r.edge})
	want := creatorv1.EdgeExit{Instance: "inst:t", Edge: "e1", Address: egress, Stay: true}
	if err != nil || len(nodes.Exits) != 1 || nodes.Exits[0] != want || !nodes.Edges[0].Out {
		t.Fatalf("%+v %v", nodes, err)
	}
	f := r.fleet()
	if !f.Settings.RequestsOutOn || f.Items[0].PanelRequests != 3 || f.Items[0].EgressIP != egress {
		t.Fatalf("%+v", f)
	}
}

func TestTheMonitorReadsWhatIsWrongWithTheEdges(t *testing.T) {
	r := setupEdges(t, onSeed)
	ctx := context.Background()
	svc, err := edges.New(r.store, edges.Config{Seed: onSeed, Now: func() time.Time { return r.now }}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	r.api.WithEdges(svc)
	monitor := creatorv1.Caller{ServiceID: "monitor", ServiceKey: auth.ComputeServiceKey("secret", "monitor")}
	health := func() creatorv1.EdgeHealth {
		t.Helper()
		h, err := r.api.EdgeHealth(ctx, creatorv1.AdminRequest{Caller: monitor})
		if err != nil {
			t.Fatal(err)
		}
		return h
	}
	for _, c := range []creatorv1.Caller{r.edge, r.ads, {ServiceID: "monitor", ServiceKey: "nope"}} {
		if _, err := r.api.EdgeHealth(ctx, creatorv1.AdminRequest{Caller: c}); err == nil {
			t.Fatalf("%s read the edges' health", c.ServiceID)
		}
	}
	r.add("a", "198.51.100.7")
	r.join("e1", 1)
	if h := health(); len(h.Edges) != 1 || !h.Edges[0].KeyChanged.IsZero() || h.NoExit != 0 {
		t.Fatalf("a new edge: %+v", h)
	}
	// Another join code is another key.
	r.join("e1", 2)
	cert := creatorv1.EdgeCertificate{Host: "shop.example.com", Expires: r.now.Add(24 * time.Hour)}
	if _, err := r.api.EdgeReport(ctx, creatorv1.EdgeReport{Caller: r.edge, Certificate: cert}); err != nil {
		t.Fatal(err)
	}
	if h := health(); h.Edges[0].KeyChanged.IsZero() || h.Certificate.Host != cert.Host {
		t.Fatalf("after a new key: %+v", h)
	}
	for _, key := range []string{edgeKey(3), edgeKey(4)} {
		if _, err := r.api.EdgeNodes(ctx, creatorv1.EdgeNodesRequest{Caller: r.edge, MainKey: key}); err != nil {
			t.Fatal(err)
		}
	}
	if health().MainKeyChanged.IsZero() {
		t.Fatal("a replaced main key is not told")
	}
}
