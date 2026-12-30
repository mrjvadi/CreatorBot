//go:build edgee2e

package api_test

// The end-to-end proof of requests out (edge/SPEC-FLEET.md), run with
// edge/e2e-out.sh: a real VPN product container made by the real agentd, moved
// onto the restricted network by the real creatord, reaching its panel through
// edged and a real edge node, and its Telegram through tgproxy.

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
	"github.com/mrjvadi/platform-sdk-go/natsx"
)

const (
	outEdgeIP  = "192.0.2.12"
	outEdge2IP = "192.0.2.12"
	outCaller  = "111"
	outRunner  = "caddy:2-alpine" // only for its shell and wget
)

type outProof struct {
	t                       *testing.T
	ctx                     context.Context
	work, project, instance string
	tg, panel, dsn, vpnDSN  string
	restricted              bool
}

func (p *outProof) within(limit time.Duration, what string, f func() bool) {
	p.t.Helper()
	for end := time.Now().Add(limit); time.Now().Before(end); time.Sleep(time.Second) {
		if f() {
			return
		}
	}
	p.t.Fatalf("timed out: %s", what)
}

// sql runs one statement on a fresh connection: postgres is recreated when the
// overlay goes on and off. It returns the first column of the first row.
func (p *outProof) sql(dsn, q string, args ...any) (string, error) {
	c, err := pgx.Connect(p.ctx, dsn)
	if err != nil {
		return "", err
	}
	defer func() { _ = c.Close(p.ctx) }()
	var out string
	err = c.QueryRow(p.ctx, q, args...).Scan(&out)
	if err == pgx.ErrNoRows {
		return "", nil
	}
	return out, err
}

func (p *outProof) must(dsn, q string, args ...any) string {
	p.t.Helper()
	out, err := p.sql(dsn, q, args...)
	if err != nil {
		p.t.Fatalf("%v\n%s", err, q)
	}
	return out
}

func (p *outProof) get(url string) string {
	res, err := http.Get(url)
	if err != nil {
		return ""
	}
	defer func() { _ = res.Body.Close() }()
	b, _ := io.ReadAll(res.Body)
	return string(b)
}

// seen is what the stub panel recorded: connections by address, and accounts.
func (p *outProof) seen() (from map[string]int, created int) {
	var s struct {
		From    map[string]int `json:"from"`
		Created int            `json:"created"`
	}
	if err := json.Unmarshal([]byte(p.get(p.panel)), &s); err != nil {
		p.t.Fatalf("panel counters: %v", err)
	}
	return s.From, s.Created
}

// direct counts the connections that did not come from the edge server.
func direct(from map[string]int) (n int) {
	for ip, c := range from {
		if ip != outEdgeIP && ip != outEdge2IP {
			n += c
		}
	}
	return n
}

func (p *outProof) botMessages() int {
	return strings.Count(p.get(p.tg+"/_ctl/zz_e2e_bot/chat/"+outCaller), `"from":"bot"`)
}

// talk sends /start and waits for the bot's answer.
func (p *outProof) talk(what string) {
	p.t.Helper()
	before := p.botMessages()
	p.within(2*time.Minute, "the bot answers "+what, func() bool {
		res, err := http.Post(p.tg+"/_ctl/zz_e2e_bot/say", "application/json", strings.NewReader(`{"user_id":`+outCaller+`,"text":"/start"}`))
		if err != nil {
			return false
		}
		_ = res.Body.Close()
		time.Sleep(3 * time.Second)
		return p.botMessages() > before
	})
}

func (p *outProof) compose(restricted bool, args ...string) string {
	p.t.Helper()
	a := []string{"compose", "-p", p.project, "--project-directory", p.work, "--env-file", filepath.Join(p.work, ".env")}
	files := []string{"compose.base.yml", "compose.edge.yml", "compose.proof.yml"}
	if restricted {
		files = append(files, "compose.restricted.yml", "compose.proof-restricted.yml")
	}
	for _, f := range files {
		a = append(a, "-f", filepath.Join(p.work, f))
	}
	return zz(p.t, append(a, args...)...)
}

// bot is the running product container and the networks it is on.
func (p *outProof) bot() (id, networks string) {
	ids, _ := zzTry("docker", "ps", "-q", "--filter", "label=zz.edge.e2e=1", "--filter", "status=running",
		"--filter", "ancestor="+os.Getenv("ZZ_IMAGE_ID"))
	f := strings.Fields(ids)
	if len(f) != 1 {
		return "", ""
	}
	out, err := zzTry("docker", "inspect", f[0], "-f", `{{range $k, $v := .NetworkSettings.Networks}}{{$k}} {{end}}`)
	if err != nil {
		return "", ""
	}
	return f[0], strings.TrimSpace(out)
}

// stub runs e2estub once, as the shop.
func (p *outProof) stub(args ...string) string {
	p.t.Helper()
	a := []string{"run", "--rm", "--network", "cb-products",
		"-e", "VPN_POSTGRES_DSN=postgres://postgres:zz@postgres:5432/vpn_e2e?sslmode=disable",
		"-e", "VPN_ENCRYPTION_KEY=" + os.Getenv("ZZ_BOX"), "-e", "PRODUCT_INSTANCE_ID=" + p.instance,
		"creatorbot/e2estub:zz-e2e"}
	return zz(p.t, append(a, args...)...)
}

// buy pays for an order and returns its id; old enough for the bot's recovery
// loop to take it at once.
func (p *outProof) buy(key string) int64 {
	p.t.Helper()
	out := strings.Fields(p.stub("order", key))
	id, err := strconv.ParseInt(out[len(out)-1], 10, 64)
	if err != nil {
		p.t.Fatalf("order: %v %v", out, err)
	}
	p.age(id)
	return id
}

func (p *outProof) age(order int64) {
	p.must(p.vpnDSN, `update orders set updated_at = now() - interval '1 hour' where id = $1 and status = 'paid' returning id::text`, order)
}

func (p *outProof) status(order int64) string {
	return p.must(p.vpnDSN, `select status || ' ' || coalesce(detail->>'fail_reason', '') from orders where id = $1`, order)
}

func (p *outProof) delivered(order int64) {
	p.t.Helper()
	p.within(5*time.Minute, "order "+strconv.FormatInt(order, 10)+" is delivered", func() bool {
		return strings.TrimSpace(p.status(order)) == "fulfilled"
	})
}

func TestZZOutProof(t *testing.T) {
	work, bin := os.Getenv("ZZ_WORK"), os.Getenv("ZZ_BIN")
	if work == "" {
		t.Fatal("ZZ_WORK is not set: run edge/e2e-out.sh")
	}
	ctx := context.Background()
	r := setup(t)
	p := &outProof{t: t, ctx: ctx, work: work, project: os.Getenv("ZZ_PROJECT"), dsn: os.Getenv("CREATOR_TEST_DSN")}
	p.vpnDSN = strings.Replace(p.dsn, "/creator_test?", "/vpn_e2e?", 1)
	p.must(p.dsn, `update products set slug = 'vpn' where id = 'prod_1' returning id`)
	p.must(p.dsn, `update product_versions set version = '0.5.0', artifact_ref = $1 where id = 'ver_1' returning id`,
		"creatorbot-e2e/vpn@"+os.Getenv("ZZ_IMAGE_ID"))
	p.must(p.dsn, `delete from servers where id = 'srv_1' returning id`)
	c, err := pgx.Connect(ctx, p.dsn)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Exec(ctx, `create database vpn_e2e`); err != nil {
		t.Fatal(err)
	}
	_ = c.Close(ctx)

	// The main server with both overlays, everything off: today's platform.
	p.compose(true, "up", "-d", "--wait", "postgres")
	// A release is migrated before anything runs it, as preparing it does.
	const dsn = "postgres://postgres:zz@postgres:5432/vpn_e2e?sslmode=disable"
	zz(t, "run", "--rm", "--network", "cb-products", "-e", "PRODUCT_JOB=migrate", "-e", "PRODUCT_ID=vpn",
		"-e", "PRODUCT_VERSION=0.5.0", "-e", "PRODUCT_INSTANCE_ID=job", "-e", "PRODUCT_OWNER=user:"+outCaller,
		"-e", "PRODUCT_SUBSCRIPTION=job", "-e", "PRODUCT_MIGRATE_DSN="+dsn, "-e", "VPN_POSTGRES_DSN="+dsn,
		"-e", `PRODUCT_SETTINGS={"bot_token":"`+os.Getenv("ZZ_BOT_TOKEN")+`"}`, "creatorbot/vpn:zz-e2e", "migrate")
	p.compose(true, "up", "-d")
	t.Cleanup(func() {
		logs, _ := zzTry("docker", "compose", "-p", p.project, "--project-directory", work, "--env-file", filepath.Join(work, ".env"),
			"-f", filepath.Join(work, "compose.base.yml"), "logs", "--no-color")
		_ = os.WriteFile(filepath.Join(os.Getenv("ZZ_DIR"), "stack.log"), []byte(logs), 0o644)
		if id, _ := p.bot(); id != "" {
			bot, _ := zzTry("docker", "logs", id)
			_ = os.WriteFile(filepath.Join(os.Getenv("ZZ_DIR"), "bot.log"), []byte(bot), 0o644)
		}
	})
	port := func(service, inside string) string {
		return "http://" + strings.TrimSpace(p.compose(true, "port", service, inside))
	}
	p.tg, p.panel = port("faketg", "8081"), port("panel", "8001")
	natsAddr := strings.TrimSpace(p.compose(true, "port", "nats", "4222"))
	connect := func() *natsx.Conn {
		var conn *natsx.Conn
		p.within(time.Minute, "nats", func() bool {
			conn, err = natsx.Connect("nats://"+natsAddr, "zz", slog.Default())
			return err == nil
		})
		return conn
	}
	conn := connect()
	defer func() { conn.Close() }()

	p.within(time.Minute, "the agent registered", func() bool {
		return p.must(p.dsn, `select id from servers where id = 'srv_e2e'`) != ""
	})
	var bought creatorv1.Purchase
	p.within(time.Minute, "the purchase", func() bool {
		bought, err = natsx.Request[creatorv1.PurchaseRequest, creatorv1.Purchase](ctx, conn, creatorv1.SubjPurchase, creatorv1.PurchaseRequest{
			Caller: r.hub, User: "user:" + outCaller, Plan: "plan_free", Key: "e2e", Username: "zz_e2e_bot",
			Settings: json.RawMessage(`{"bot_token":"` + os.Getenv("ZZ_BOT_TOKEN") + `"}`)})
		return err == nil
	})
	t.Logf("bought: %s %s %s", bought.ID, bought.State, bought.Failure)
	p.within(3*time.Minute, "the bot runs", func() bool { _, n := p.bot(); return n == "cb-products" })
	p.within(2*time.Minute, "the purchase is finished", func() bool {
		p.instance = p.must(p.dsn, `select id from instances limit 1`)
		return p.instance != ""
	})
	p.talk("directly")
	p.stub("seed")

	// An edge server, added the way the operator does.
	zz(t, "network", "inspect", "zz-edge-wan")
	fleet := func() creatorv1.EdgeFleet {
		f, err := natsx.Request[creatorv1.AdminRequest, creatorv1.EdgeFleet](ctx, conn, creatorv1.SubjAdminEdges, creatorv1.AdminRequest{Caller: r.hub})
		if err != nil {
			return creatorv1.EdgeFleet{}
		}
		return f
	}
	connected := func(id string) bool {
		for _, e := range fleet().Items {
			if e.ID == id {
				return e.State == creatorv1.EdgeConnected
			}
		}
		return false
	}
	// addEdge does what the operator does with a new server.
	addEdge := func(name, node, ip string) string {
		t.Helper()
		added, err := natsx.Request[creatorv1.EdgeAddRequest, creatorv1.EdgeServer](ctx, conn, creatorv1.SubjAdminEdgeAdd,
			creatorv1.EdgeAddRequest{Caller: r.hub, Name: name, Address: ip})
		if err != nil {
			t.Fatal(err)
		}
		var mainKey string
		p.within(time.Minute, "edged's key", func() bool { mainKey = fleet().Settings.MainKey; return mainKey != "" })
		dir := filepath.Join(work, name)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		state := dir + ":/state"
		join := zz(t, "run", "--rm", "--user", zzUID(), "-v", bin+":/bin-zz:ro", "-v", state, "-e", "MAIN_PUBLIC_KEY="+mainKey,
			"--entrypoint", "/bin-zz/edgenode", outRunner, "joincode")
		zzAt[node] = ip
		zzRun(t, node, "zz-edge-wan", []string{"MAIN_PUBLIC_KEY=" + mainKey, "ACME_MODE=local"}, []string{state}, "edgenode")
		if _, err := natsx.Request[creatorv1.EdgeJoinRequest, creatorv1.EdgeServer](ctx, conn, creatorv1.SubjAdminEdgeJoin,
			creatorv1.EdgeJoinRequest{Caller: r.hub, ID: added.ID, Code: join}); err != nil {
			t.Fatal(err)
		}
		p.within(2*time.Minute, name+" is connected", func() bool { return connected(added.ID) })
		yes := true
		if _, err := natsx.Request[creatorv1.EdgeUpdateRequest, creatorv1.EdgeServer](ctx, conn, creatorv1.SubjAdminEdgeUpdate,
			creatorv1.EdgeUpdateRequest{Caller: r.hub, ID: added.ID, RequestsOut: &yes, SubIn: &yes}); err != nil {
			t.Fatal(err)
		}
		return added.ID
	}
	const node, node2 = "zz-edge-out-node", "zz-edge-out-node2"
	e1 := addEdge("edge", node, outEdgeIP)
	if _, n := p.bot(); n != "cb-products" {
		t.Fatalf("the bot moved before the switch: %s", n)
	}

	// Switch on: the bot is recreated on the restricted network only.
	set := func(on bool) {
		t.Helper()
		if _, err := natsx.Request[creatorv1.EdgeSettingsRequest, creatorv1.EdgeSettings](ctx, conn, creatorv1.SubjAdminEdgeSettings,
			creatorv1.EdgeSettingsRequest{Caller: r.hub, RequestsOutOn: &on}); err != nil {
			t.Fatal(err)
		}
	}
	set(true)
	p.within(3*time.Minute, "the bot is restricted", func() bool { _, n := p.bot(); return n == "cb-restricted" })
	p.talk("through tgproxy")
	before, _ := p.seen()
	first := p.buy("order-1")
	p.delivered(first)
	after, created := p.seen()
	if created != 1 || after[outEdgeIP] <= before[outEdgeIP] || direct(after) != direct(before) {
		t.Fatalf("order 1: %d accounts, panel saw %v then %v", created, before, after)
	}
	t.Logf("order %d delivered through the edge; panel connections %v", first, after)
	panelIP := zz(t, "inspect", strings.TrimSpace(p.compose(true, "ps", "-q", "panel")), "-f",
		`{{(index .NetworkSettings.Networks "cb-products").IPAddress}}`)
	if out, err := zzTry("docker", "run", "--rm", "--network", "cb-restricted", "--entrypoint", "wget", outRunner,
		"-qO-", "-T", "3", "http://"+panelIP+":8000/"); err == nil || !strings.Contains(out, "unreachable") && !strings.Contains(out, "timed out") {
		t.Fatalf("the restricted network reached the panel directly: %v %s", err, out)
	}

	// The edge dies: nothing leaves by another way and the order waits.
	stopped, _ := p.seen()
	zz(t, "stop", node)
	messages := p.botMessages()
	second := p.buy("order-2")
	p.within(4*time.Minute, "order 2 waits", func() bool { return p.status(second) == "paid no_exit" })
	p.age(second)
	time.Sleep(80 * time.Second) // one more attempt of the recovery loop
	now, created := p.seen()
	if created != 1 || direct(now) != direct(stopped) || now[outEdgeIP] != stopped[outEdgeIP] || p.status(second) != "paid no_exit" {
		t.Fatalf("with the edge down: %d accounts, panel %v then %v, order %q", created, stopped, now, p.status(second))
	}
	if _, n := p.bot(); n != "cb-restricted" {
		t.Fatalf("the bot left the restricted network: %s", n)
	}
	if p.botMessages() <= messages {
		t.Fatal("the customer was not told the order waits")
	}
	t.Logf("edge stopped: order %d waits, nothing reached the panel; the customer was told", second)

	zz(t, "start", node)
	p.within(3*time.Minute, "the edge is back", func() bool { return connected(e1) })
	p.age(second)
	p.delivered(second)
	time.Sleep(80 * time.Second)
	if now, created = p.seen(); created != 2 || direct(now) != direct(stopped) {
		t.Fatalf("order 2: %d accounts, panel %v", created, now)
	}
	t.Logf("edge back: order %d delivered once", second)

	// A second server takes over: subscriptions come in through either, and
	// the bot moves when its own has been silent long enough.
	e2 := addEdge("edge2", node2, outEdge2IP)
	host := p.must(p.dsn, `select host from instance_domains where kind = 'default' limit 1`)
	// The page's address for one of the delivered services.
	const token = "zzE2eSubTokenzzE2eSubTokenzzE2eS"
	p.must(p.vpnDSN, `update services set sub_token = $1 where id = (select min(id) from services) returning id::text`, token)
	sub := func(ip string) bool {
		out, err := zzTry("curl", "-sk", "-i", "--max-time", "20", "-A", "Mozilla/5.0",
			"--resolve", host+":8443:"+ip, "https://"+host+":8443/s/"+token)
		return err == nil && strings.Contains(out, " 200 ") && strings.Contains(out, "e2e-monthly")
	}
	p.within(2*time.Minute, "the subscription page through the first edge", func() bool { return sub(outEdgeIP) })
	p.within(2*time.Minute, "the subscription page through the second edge", func() bool { return sub(outEdge2IP) })
	t.Logf("%s serves the restricted bot's page through both edges", host)
	zz(t, "stop", node)
	if !sub(outEdge2IP) {
		t.Fatal("the second edge does not serve with the first one stopped")
	}
	// As if the ten minutes of grace had passed: a stopped edge reports nothing.
	p.within(2*time.Minute, "the first edge is shown silent", func() bool { return !connected(e1) })
	p.must(p.dsn, `update edge_servers set last_seen = now() - interval '11 minutes' where id = $1 returning id`, e1)
	p.within(time.Minute, "the bot is tied to the second edge", func() bool {
		return p.must(p.dsn, `select edge_id from instance_edges limit 1`) == e2
	})
	moved, _ := p.seen()
	fifth := p.buy("order-5")
	p.delivered(fifth)
	if now, _ = p.seen(); now[outEdge2IP] <= moved[outEdge2IP] || direct(now) != direct(moved) || now[outEdgeIP] != moved[outEdgeIP] {
		t.Fatalf("after the move the panel saw %v then %v", moved, now)
	}
	t.Logf("first edge stopped: the page is served by the second, the bot moved and order %d left from it", fifth)
	zz(t, "start", node)
	p.within(3*time.Minute, "the first edge is back", func() bool { return connected(e1) })

	// Switch off: the bot goes back and reaches the panel itself.
	set(false)
	p.within(3*time.Minute, "the bot is direct again", func() bool { _, n := p.bot(); return n == "cb-products" })
	p.within(time.Minute, "the ties are gone", func() bool {
		return p.must(p.dsn, `select count(*)::text from instance_edges`) == "0"
	})
	off, _ := p.seen()
	third := p.buy("order-3")
	p.delivered(third)
	now, created = p.seen()
	if created != 4 || direct(now) <= direct(off) || now[outEdgeIP] != off[outEdgeIP] || now[outEdge2IP] != off[outEdge2IP] {
		t.Fatalf("order 3: %d accounts, panel %v then %v", created, off, now)
	}
	t.Logf("switched off: order %d delivered directly; panel connections %v", third, now)

	// The overlay comes off again.
	conn.Close()
	p.compose(false, "up", "-d", "--remove-orphans")
	zz(t, "network", "rm", "cb-restricted")
	natsAddr = strings.TrimSpace(p.compose(false, "port", "nats", "4222"))
	conn = connect()
	if _, n := p.bot(); n != "cb-products" {
		t.Fatalf("after removing the overlay the bot is on %q", n)
	}
	p.talk("after the overlay is removed")
	fourth := p.buy("order-4")
	p.delivered(fourth)
	if _, created = p.seen(); created != 5 {
		t.Fatalf("order 4: %d accounts", created)
	}
	p.within(time.Minute, "creator answers after the recreation", func() bool { return len(fleet().Items) == 2 })
	t.Log("overlay removed: cb-restricted is gone and the bot still sells")
}
