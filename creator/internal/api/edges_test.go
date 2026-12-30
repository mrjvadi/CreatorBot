package api_test

import (
	"context"
	"encoding/base64"
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"

	"github.com/mrjvadi/creator/internal/domains"
	"github.com/mrjvadi/creator/internal/edges"
)

func edgeKey(b byte) string {
	k := make([]byte, 32)
	k[0] = b
	return base64.StdEncoding.EncodeToString(k)
}

type edgeRig struct {
	*rig
	t       *testing.T
	svc     *edges.Service
	changed int
	seen    addrBook
}

// addrBook is the DNS the world sees: names to addresses.
type addrBook map[string][]string

func (addrBook) Name() string                                        { return "book" }
func (addrBook) LookupTXT(context.Context, string) ([]string, error) { return nil, nil }
func (addrBook) LookupCNAME(context.Context, string) (string, error) { return "", nil }
func (b addrBook) LookupAddrs(_ context.Context, n string) ([]string, error) {
	return b[n], nil
}

func setupEdges(t *testing.T, seed edges.Settings) *edgeRig {
	t.Helper()
	r := &edgeRig{rig: setup(t), t: t, seen: addrBook{}}
	pool, err := pgxpool.New(context.Background(), os.Getenv("CREATOR_TEST_DSN"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	for _, q := range []string{`truncate instance_edges, edge_usage, edge_servers, edge_settings`, `alter sequence edge_number restart`} {
		if _, err := pool.Exec(context.Background(), q); err != nil {
			t.Fatal(err)
		}
	}
	r.svc, err = edges.New(r.store, edges.Config{
		Seed: seed, PanelDomain: "panel.example.com", Resolvers: []domains.Resolver{r.seen},
		Changed: func() { r.changed++ }, Now: func() time.Time { return r.now },
	}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	if err := r.svc.Load(context.Background()); err != nil {
		t.Fatal(err)
	}
	r.api.WithEdges(r.svc)
	return r
}

func (r *edgeRig) add(name, ip string) creatorv1.EdgeServer {
	r.t.Helper()
	e, err := r.api.AdminEdgeAdd(context.Background(), creatorv1.EdgeAddRequest{Caller: r.hub, Name: name, Place: "Falkenstein", Address: ip})
	if err != nil {
		r.t.Fatal(err)
	}
	return e
}

func (r *edgeRig) join(id string, key byte) creatorv1.EdgeServer {
	r.t.Helper()
	e, err := r.api.AdminEdgeJoin(context.Background(), creatorv1.EdgeJoinRequest{Caller: r.hub, ID: id, Code: edgeKey(key) + ":51820"})
	if err != nil {
		r.t.Fatal(err)
	}
	return e
}

func (r *edgeRig) fleet() creatorv1.EdgeFleet {
	r.t.Helper()
	f, err := r.api.AdminEdges(context.Background(), creatorv1.AdminRequest{Caller: r.hub})
	if err != nil {
		r.t.Fatal(err)
	}
	return f
}

var onSeed = edges.Settings{BaseDomain: "examplebots.com", DomainsOn: true, Image: "sha256:" + strings.Repeat("a", 64), ACMEEmail: "ops@example.com"}

func TestOnlyTheOperatorManagesEdgesAndOnlyTheEdgeAsksForThem(t *testing.T) {
	r := setupEdges(t, onSeed)
	ctx := context.Background()
	for _, c := range []creatorv1.Caller{r.ads, r.edge} {
		if _, err := r.api.AdminEdgeAdd(ctx, creatorv1.EdgeAddRequest{Caller: c, Name: "x", Address: "198.51.100.1"}); err == nil {
			t.Fatalf("%s added an edge", c.ServiceID)
		}
		if _, err := r.api.AdminEdges(ctx, creatorv1.AdminRequest{Caller: c}); err == nil {
			t.Fatalf("%s read the fleet", c.ServiceID)
		}
	}
	for _, c := range []creatorv1.Caller{r.ads, r.hub} {
		if _, err := r.api.EdgeNodes(ctx, creatorv1.EdgeNodesRequest{Caller: c, MainKey: edgeKey(9)}); err == nil {
			t.Fatalf("%s asked as the edge", c.ServiceID)
		}
		if _, err := r.api.EdgeReport(ctx, creatorv1.EdgeReport{Caller: c}); err == nil {
			t.Fatalf("%s reported as the edge", c.ServiceID)
		}
	}
}

func TestAnEdgeFromAddedToRemoved(t *testing.T) {
	r := setupEdges(t, onSeed)
	ctx := context.Background()
	for _, bad := range []string{"", "127.0.0.1", "not-an-ip", "0.0.0.0"} {
		if _, err := r.api.AdminEdgeAdd(ctx, creatorv1.EdgeAddRequest{Caller: r.hub, Name: "bad", Address: bad}); err == nil {
			t.Fatalf("address %q accepted", bad)
		}
	}
	e := r.add("فرانکفورت", "198.51.100.1")
	if e.ID != "e1" || e.State != creatorv1.EdgeWaiting || e.Command != "" {
		t.Fatalf("added: %+v", e)
	}
	_, err := r.api.AdminEdgeAdd(ctx, creatorv1.EdgeAddRequest{Caller: r.hub, Name: "again", Address: "198.51.100.1"})
	if c, reason := code(err); c != "conflict" || reason != creatorv1.ReasonEdgeTaken {
		t.Fatalf("same address: %v", err)
	}

	// edged tells its public key: now there is a command to paste.
	nodes, err := r.api.EdgeNodes(ctx, creatorv1.EdgeNodesRequest{Caller: r.edge, MainKey: edgeKey(9)})
	if err != nil || len(nodes.Edges) != 0 || nodes.BotsDomain != "examplebots.com" {
		t.Fatalf("nodes: %+v %v", nodes, err)
	}
	cmd := r.fleet().Items[0].Command
	for _, want := range []string{edgeKey(9), onSeed.Image, "ops@example.com", "joincode", "443:443/udp", "TUNNEL_PORT='443'"} {
		if !strings.Contains(cmd, want) {
			t.Fatalf("command lacks %q:\n%s", want, cmd)
		}
	}
	if strings.Contains(cmd, "198.51.100.1") {
		t.Fatal("the command needs no address")
	}

	if _, err := r.api.AdminEdgeJoin(ctx, creatorv1.EdgeJoinRequest{Caller: r.hub, ID: "e1", Code: "nonsense"}); err == nil {
		t.Fatal("a bad join code was accepted")
	}
	if e = r.join("e1", 1); e.State != creatorv1.EdgeConnecting {
		t.Fatalf("joined: %+v", e)
	}
	nodes, _ = r.api.EdgeNodes(ctx, creatorv1.EdgeNodesRequest{Caller: r.edge, MainKey: edgeKey(9)})
	want := creatorv1.EdgeNode{ID: "e1", Address: "198.51.100.1", Port: 51820, PublicKey: edgeKey(1), Serve: true, Out: true}
	if len(nodes.Edges) != 1 || nodes.Edges[0] != want {
		t.Fatalf("nodes: %+v", nodes.Edges)
	}

	report := func(alive bool) {
		if _, err := r.api.EdgeReport(ctx, creatorv1.EdgeReport{Caller: r.edge, Edges: []creatorv1.EdgeStatus{
			{ID: "e1", Alive: alive, Version: "rel1", RTTMs: 42, SubRequests: 3, SubBytes: 900},
		}}); err != nil {
			t.Fatal(err)
		}
	}
	report(true)
	report(true)
	got := r.fleet().Items[0]
	if got.State != creatorv1.EdgeConnected || got.SubRequests != 6 || got.SubBytes != 1800 || got.RTTMs != 42 || got.Version != "rel1" {
		t.Fatalf("reported: %+v", got)
	}
	r.now = r.now.Add(2 * time.Minute)
	report(false)
	if got = r.fleet().Items[0]; got.State != creatorv1.EdgeNotAnswering {
		t.Fatalf("silent: %+v", got)
	}

	yes := true
	up := func(u creatorv1.EdgeUpdateRequest) creatorv1.EdgeServer {
		u.Caller, u.ID = r.hub, "e1"
		out, err := r.api.AdminEdgeUpdate(ctx, u)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	if got = up(creatorv1.EdgeUpdateRequest{Paused: &yes}); got.State != creatorv1.EdgePaused {
		t.Fatalf("paused: %+v", got)
	}
	nodes, _ = r.api.EdgeNodes(ctx, creatorv1.EdgeNodesRequest{Caller: r.edge, MainKey: edgeKey(9)})
	if nodes.Edges[0].Serve {
		t.Fatal("a paused edge still serves")
	}

	_, err = r.api.AdminEdgeRemove(ctx, creatorv1.EdgeRemoveRequest{Caller: r.hub, ID: "e1"})
	if c, reason := code(err); c != "failed_precondition" || reason != creatorv1.ReasonEdgeNotDrained {
		t.Fatalf("removed while in use: %v", err)
	}
	if _, err = r.api.AdminEdgeRemove(ctx, creatorv1.EdgeRemoveRequest{Caller: r.hub, ID: "e1", Confirm: true}); err != nil {
		t.Fatal(err)
	}
	// The number is never used twice: e1.<base> stays e1's.
	if again := r.add("دوم", "198.51.100.1"); again.ID == "e1" {
		t.Fatalf("reused id %s", again.ID)
	}
	if r.changed < 5 {
		t.Fatalf("edged was told %d times", r.changed)
	}
}

func TestTheRecordsSayWhatMustExistAndWhatIsThere(t *testing.T) {
	r := setupEdges(t, onSeed)
	ctx := context.Background()
	r.add("one", "198.51.100.1")
	r.add("two", "198.51.100.2")
	r.join("e1", 1)
	r.join("e2", 2)
	r.seen["edge.examplebots.com"] = []string{"198.51.100.1", "198.51.100.2"}
	r.seen["e1.examplebots.com"] = []string{"203.0.113.9"}
	state := func() map[string]creatorv1.DNSRecord {
		out := map[string]creatorv1.DNSRecord{}
		for _, rec := range r.fleet().Records {
			out[rec.Name] = rec
		}
		return out
	}
	got := state()
	if got["edge.examplebots.com"].State != "ok" || got["e1.examplebots.com"].State != "wrong" ||
		got["e2.examplebots.com"].State != "missing" || got["*.examplebots.com"].State != "missing" {
		t.Fatalf("records: %+v", got)
	}
	// One goes silent: the record that still has it is the one to change.
	r.now = r.now.Add(3 * time.Minute)
	if _, err := r.api.EdgeReport(ctx, creatorv1.EdgeReport{Caller: r.edge, Edges: []creatorv1.EdgeStatus{{ID: "e1", Alive: true}}}); err != nil {
		t.Fatal(err)
	}
	rec := state()["edge.examplebots.com"]
	if rec.State != "wrong" || len(rec.Want) != 1 || rec.Want[0] != "198.51.100.1" {
		t.Fatalf("dead edge: %+v", rec)
	}
}

func TestDomainSettingsAreSeededOnceAndGuarded(t *testing.T) {
	r := setupEdges(t, edges.Settings{})
	ctx := context.Background()
	if r.svc.Zone().BotsDomain != "" {
		t.Fatal("on with nothing set")
	}
	save := func(u creatorv1.EdgeSettingsRequest) (creatorv1.EdgeSettings, error) {
		u.Caller = r.hub
		return r.api.AdminEdgeSettings(ctx, u)
	}
	on := true
	if _, err := save(creatorv1.EdgeSettingsRequest{DomainsOn: &on}); err == nil {
		t.Fatal("switched on with no domain")
	}
	for _, bad := range []string{"panel.example.com", "bots.panel.example.com", "example.com", "localhost", "1.2.3.4", "*.x.com"} {
		if _, err := save(creatorv1.EdgeSettingsRequest{BaseDomain: &bad}); err == nil {
			t.Fatalf("base %q accepted", bad)
		}
	}
	base, image, mail := "Onlineiran.site", "bad image; rm", "nobody"
	if _, err := save(creatorv1.EdgeSettingsRequest{Image: &image}); err == nil {
		t.Fatal("an image that could leave the command was accepted")
	}
	if _, err := save(creatorv1.EdgeSettingsRequest{ACMEEmail: &mail}); err == nil {
		t.Fatal("not an email")
	}
	got, err := save(creatorv1.EdgeSettingsRequest{BaseDomain: &base, DomainsOn: &on})
	if err != nil || got.BaseDomain != "example.net" || r.svc.Zone().EdgeTarget != "edge.example.net" {
		t.Fatalf("on: %+v %v %+v", got, err, r.svc.Zone())
	}
	// A restart with another environment changes nothing.
	again, _ := edges.New(r.store, edges.Config{Seed: edges.Settings{BaseDomain: "other.net", DomainsOn: true}, Now: time.Now}, nil)
	if err := again.Load(ctx); err != nil || again.Zone().BotsDomain != "example.net" {
		t.Fatalf("reseeded: %+v %v", again.Zone(), err)
	}
}

func TestChangingADomainBotsUseNeedsAConfirmation(t *testing.T) {
	r := setupEdges(t, onSeed)
	ctx := context.Background()
	r.rig.buy(t, "user:1", "plan_free", "k-edges-1", "Shop", "edges_one_bot")
	r.sweep(t)
	save := func(confirm bool, base string, on bool) error {
		_, err := r.api.AdminEdgeSettings(ctx, creatorv1.EdgeSettingsRequest{Caller: r.hub, BaseDomain: &base, DomainsOn: &on, Confirm: confirm})
		return err
	}
	if r.fleet().Bots != 1 {
		t.Fatalf("bots with an address: %d", r.fleet().Bots)
	}
	for _, c := range []struct {
		base string
		on   bool
	}{{"newbots.net", true}, {"examplebots.com", false}} {
		if code, reason := code(save(false, c.base, c.on)); code != "failed_precondition" || reason != creatorv1.ReasonEdgeConfirmBase {
			t.Fatalf("%+v went through: %s %s", c, code, reason)
		}
	}
	if err := save(true, "newbots.net", true); err != nil || r.svc.Zone().BotsDomain != "newbots.net" {
		t.Fatalf("confirmed: %v", err)
	}
}
