//go:build edgee2e

package api_test

// The end-to-end proof of the edge server (edge/SPEC-FLEET.md), to be run
// before each release with edge/e2e.sh: the real creatord, edged, edgenode and
// vpnd in containers on two docker networks, a fake DNS and a fake Telegram.

import (
	"context"
	"encoding/base64"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
	"github.com/mrjvadi/platform-sdk-go/identity"
	"github.com/mrjvadi/platform-sdk-go/natsx"

	"github.com/mrjvadi/creator/internal/instance"
)

// Fake per-service identities for the containers (LAW-SECCLOSE-01).
var zzKeys, zzSeeds = func() (map[string]*identity.Signer, map[string][]byte) {
	out := map[string]*identity.Signer{}
	seeds := map[string][]byte{}
	for _, id := range []string{"creator", "edge", "panel"} {
		sg, seed, _, err := identity.Generate(id)
		if err != nil {
			panic(err)
		}
		out[id], seeds[id] = sg, seed
	}
	return out, seeds
}()

func mustRegistry() identity.Registry {
	raw := ""
	for k, sg := range zzKeys {
		if raw != "" {
			raw += ","
		}
		raw += k + "=" + base64.StdEncoding.EncodeToString(sg.Public())
	}
	reg, err := identity.ParseRegistry(raw)
	if err != nil {
		panic(err)
	}
	return reg
}

func zzIdentityEnv(id string) []string {
	raw := ""
	for k, sg := range zzKeys {
		if raw != "" {
			raw += ","
		}
		raw += k + "=" + base64.StdEncoding.EncodeToString(sg.Public())
	}
	return []string{
		"SERVICE_IDENTITY_ID=" + id,
		"SERVICE_SIGNING_KEY=" + base64.StdEncoding.EncodeToString(zzSeeds[id]),
		"SERVICE_PUBLIC_KEYS=" + raw,
	}
}

const (
	zzHost  = "shop.customer-e2e.com"
	zzImage = "caddy:2-alpine" // only for its shell; caddy itself is not run
	zzToken = "zzE2eSubTokenzzE2eSubTokenzzE2eS"
)

func zz(t *testing.T, args ...string) string {
	t.Helper()
	out, err := exec.Command("docker", args...).CombinedOutput()
	if err != nil {
		t.Fatalf("docker %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func zzTry(name string, args ...string) (string, error) {
	out, err := exec.Command(name, args...).CombinedOutput()
	return string(out), err
}

func zzUID() string { return fmt.Sprintf("%d:%d", os.Getuid(), os.Getgid()) }

var zzAlso = map[string]string{}

// zzAt is a container that needs a chosen address.
var zzAt = map[string]string{}

// zzRun starts a container the way the compose files run these programs:
// not root, read-only, no capability.
func zzRun(t *testing.T, name, network string, env []string, mounts []string, bin string, args ...string) {
	t.Helper()
	a := []string{"create", "--name", name, "--network", network, "--user", zzUID(), "--read-only", "--cap-drop", "ALL",
		"--security-opt", "no-new-privileges", "-v", os.Getenv("ZZ_BIN") + ":/bin-zz:ro"}
	for _, m := range mounts {
		a = append(a, "-v", m)
	}
	for _, e := range env {
		a = append(a, "-e", e)
	}
	if ip := zzAt[name]; ip != "" {
		a = append(a, "--ip", ip)
	}
	a = append(a, "--entrypoint", "/bin-zz/"+bin, zzImage)
	zz(t, append(a, args...)...)
	// Every network is there before the program starts, as compose does it.
	if also := zzAlso[name]; also != "" {
		zz(t, "network", "connect", also, name)
	}
	zz(t, "start", name)
	t.Cleanup(func() {
		logs, _ := zzTry("docker", "logs", name)
		_ = os.WriteFile(filepath.Join(os.Getenv("ZZ_DIR"), name+".log"), []byte(logs), 0o644)
		_, _ = zzTry("docker", "rm", "-f", name)
	})
}

func zzIP(t *testing.T, name, network string) string {
	t.Helper()
	return zz(t, "inspect", name, "-f", `{{(index .NetworkSettings.Networks "`+network+`").IPAddress}}`)
}

func zzWait(t *testing.T, what string, f func() bool) {
	t.Helper()
	for range 90 {
		if f() {
			return
		}
		time.Sleep(time.Second)
	}
	t.Fatalf("timed out: %s", what)
}

func TestZZEdgeProof(t *testing.T) {
	bin, dir := os.Getenv("ZZ_BIN"), os.Getenv("ZZ_DIR")
	if bin == "" {
		t.Fatal("ZZ_BIN is not set: run edge/e2e.sh")
	}
	const mainNet, wanNet = "zz-edge-main", "zz-edge-wan"
	ctx := context.Background()
	r := setup(t)
	inst := r.bot(t, "user:111", "k")
	db, err := pgx.Connect(ctx, os.Getenv("CREATOR_TEST_DSN"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close(ctx)
	exec1 := func(q string, a ...any) {
		t.Helper()
		if _, err := db.Exec(ctx, q, a...); err != nil {
			t.Fatalf("%v\n%s", err, q)
		}
	}
	// The product is the VPN one; a second bot of another product stands beside it.
	exec1(`update products set slug = 'vpn' where id = 'prod_1'`)
	exec1(`update subscriptions set expires_at = now() + interval '30 days', grace_until = now() + interval '33 days'`)
	exec1(`delete from instance_domains`)
	exec1(`insert into products (id, slug, title, created_at) values ('prod_g', 'guardian', 'Guardian', now())`)
	exec1(`insert into product_versions (id, product_id, version, artifact_ref, released, created_at) values ('ver_g', 'prod_g', '1.0.0', 'r/g@sha256:1', true, now())`)
	exec1(`insert into subscriptions select (jsonb_populate_record(s, jsonb_build_object('id', 'sub_g', 'user_id', 'user:222'))).* from subscriptions s limit 1`)
	exec1(`insert into instances select (jsonb_populate_record(i, jsonb_build_object('id', 'inst_g', 'subscription_id', 'sub_g', 'product_id', 'prod_g', 'version_id', 'ver_g', 'public_id', gen_random_uuid()))).* from instances i limit 1`)

	zz(t, "network", "create", mainNet)
	zz(t, "network", "create", "--subnet", "10.231.77.0/24", wanNet)
	for _, n := range []string{mainNet, wanNet} {
		t.Cleanup(func() { _, _ = zzTry("docker", "network", "rm", n) })
	}
	zz(t, "network", "connect", mainNet, "zz-edge-pg")
	t.Cleanup(func() { _, _ = zzTry("docker", "network", "disconnect", "-f", mainNet, "zz-edge-pg") })
	creatorDSN := "postgres://postgres:zz@zz-edge-pg:5432/creator_test?sslmode=disable"
	for _, d := range []string{"edged", "edge", "dns", "vpn"} {
		if err := os.MkdirAll(filepath.Join(dir, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	// The keys: each side makes its own; only public halves are exchanged,
	// through the operator's page.
	edged := filepath.Join(dir, "edged") + ":/data"
	edgeState := filepath.Join(dir, "edge") + ":/state"

	// The edge server is on a network of its own, at an address known before
	// it runs, as a rented server's is.
	const wanIP = "10.231.77.10"

	// The main server.
	zzRun(t, "zz-edge-nats", mainNet, nil, nil, "nats-server", "-p", "4222")
	natsIP := zzIP(t, "zz-edge-nats", mainNet)
	zone := filepath.Join(dir, "dns", "zone.json")
	writeZone := func(name, txt string) {
		z := fmt.Sprintf(`{"txt":{%q:[%q]},"cname":{%q:"edge.example.net"},"a":{"edge.example.net":[%q]}}`, name, txt, zzHost, wanIP)
		if err := os.WriteFile(zone, []byte(z), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	writeZone("none.invalid", "x")
	zzRun(t, "zz-edge-dns", mainNet, []string{"ZONE_FILE=/dns/zone.json", "DNS_ADDR=:5353"}, []string{filepath.Join(dir, "dns") + ":/dns:ro"}, "fakedns")
	zzRun(t, "zz-edge-creatord", mainNet, append([]string{
		"POSTGRES_DSN=" + creatorDSN, "NATS_URL=nats://zz-edge-nats:4222", "OPERATOR_SERVICES=panel",
		"BOTS_DOMAIN=example.net", "EDGE_IPS=" + wanIP, "EDGE_ACME_EMAIL=ops@example.com",
		"EDGE_IMAGE=example/edgenode@sha256:" + strings.Repeat("a", 64), "DNS_RESOLVERS=" + zzIP(t, "zz-edge-dns", mainNet) + ":5353",
		"PANEL_DOMAIN=c.panel.example.org", "SETTINGS_KEY=" + base64.StdEncoding.EncodeToString(make([]byte, 32)),
	}, zzIdentityEnv("creator")...), nil, "creatord")
	var def string
	zzWait(t, "backfill", func() bool {
		_ = db.QueryRow(ctx, `select host from instance_domains where instance_id = $1 and kind = 'default'`, inst.ID).Scan(&def)
		return def != ""
	})
	var others int
	if err := db.QueryRow(ctx, `select count(*) from instance_domains where instance_id = 'inst_g'`).Scan(&others); err != nil || others != 0 {
		t.Fatalf("the bot without a page got an address: %d %v", others, err)
	}
	t.Logf("backfilled %s; the guardian bot got none", def)

	reg, _ := identity.ParseRegistry(strings.Join(zzIdentityEnv("panel")[2:], ""))
	_ = reg
	conn, err := natsx.Connect("nats://"+natsIP+":4222", "zz", slog.Default(), natsx.WithIdentity(zzKeys["panel"], mustRegistry()))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	call := func(subj, user, instanceID, host string) (creatorv1.Domain, error) {
		return natsx.Request[creatorv1.DomainRequest, creatorv1.Domain](ctx, conn, subj,
			creatorv1.DomainRequest{Caller: r.hub, User: user, Instance: instanceID, Host: host})
	}
	for _, name := range []string{"9router.example.net", "edge.example.net", "e1.example.net", "www.example.net", "example.net"} {
		if _, err := call(creatorv1.SubjDomainAdd, "user:111", inst.ID, name); err == nil {
			t.Fatalf("claimed %s", name)
		}
	}
	t.Log("9router, edge, e1, www and the apex cannot be claimed")
	if _, err := call(creatorv1.SubjDomainAdd, "user:222", "inst_g", "shop.guardian-e2e.com"); err == nil {
		t.Fatal("a bot without a page added a domain")
	}
	d, err := call(creatorv1.SubjDomainAdd, "user:111", inst.ID, zzHost)
	if err != nil {
		t.Fatal(err)
	}
	writeZone(d.TXTName, d.TXTValue)
	if d, err = call(creatorv1.SubjDomainVerify, "user:111", inst.ID, zzHost); err != nil || d.State != creatorv1.DomainActive {
		t.Fatalf("verify: %+v %v", d, err)
	}
	if _, err = call(creatorv1.SubjDomainMain, "user:111", inst.ID, zzHost); err != nil {
		t.Fatal(err)
	}
	// Even a row that should not exist is neither certified nor routed.
	exec1(`insert into instance_domains (host, instance_id, kind, state, canonical, confirmed_at, verified_at, activated_at, checked_at, created_at, updated_at)
		values ('guard00000.example.net', 'inst_g', 'default', 'active', true, now(), now(), now(), now(), now(), now())`)

	if err := r.store.SetPublicUpstream(ctx, instance.ID(inst.ID), "http://zz-edge-vpnd:8082"); err != nil {
		t.Fatal(err)
	}
	exec1(`update instances set public_upstream = 'http://zz-edge-vpnd:8082' where id = 'inst_g'`)

	pgPort := zz(t, "port", "zz-edge-pg", "5432/tcp")
	pgPort = pgPort[strings.LastIndex(strings.Split(pgPort, "\n")[0], ":")+1:]
	admin, err := pgx.Connect(ctx, "postgres://postgres:zz@127.0.0.1:"+pgPort+"/postgres?sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close(ctx)
	_, _ = admin.Exec(ctx, `drop database if exists vpn_e2e with (force)`)
	if _, err := admin.Exec(ctx, `create database vpn_e2e`); err != nil {
		t.Fatal(err)
	}
	vpnDSN := "postgres://postgres:zz@zz-edge-pg:5432/vpn_e2e?sslmode=disable"
	bot := "123456:zzE2Etokenzzzzzzzzzzzzzzzzzzzzzzzzz"
	env := []string{
		"PRODUCT_INSTANCE_ID=" + inst.ID, "PRODUCT_ID=vpn", "PRODUCT_VERSION=0.5.0", "PRODUCT_OWNER=user:111",
		"PRODUCT_SUBSCRIPTION=sub_e2e", "PRODUCT_DATA_DIR=/data", "PRODUCT_HEALTH_ADDR=:8088",
		`PRODUCT_SETTINGS={"bot_token":"` + bot + `"}`, "PRODUCT_PUBLIC_ADDR=:8082", "PRODUCT_PUBLIC_URL=https://" + zzHost,
		"VPN_SUBPAGE=1", "VPN_POSTGRES_DSN=" + vpnDSN, "PRODUCT_MIGRATE_DSN=" + vpnDSN, "TELEGRAM_API_BASE=http://zz-edge-tg:8081",
	}
	mig := []string{"run", "--rm", "--network", mainNet, "-v", bin + ":/bin-zz:ro", "-e", "PRODUCT_JOB=migrate"}
	for _, e := range env {
		mig = append(mig, "-e", e)
	}
	zz(t, append(mig, "--entrypoint", "/bin-zz/vpnd", zzImage, "migrate")...)
	zzRun(t, "zz-edge-tg", mainNet, []string{"LISTEN_ADDR=:8081", "FAKETG_BOTS=zz_e2e_bot=" + bot}, nil, "faketg")
	time.Sleep(time.Second)
	zzRun(t, "zz-edge-vpnd", mainNet, env, []string{filepath.Join(dir, "vpn") + ":/data"}, "vpnd")
	sdb, err := pgx.Connect(ctx, "postgres://postgres:zz@127.0.0.1:"+pgPort+"/vpn_e2e?sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	defer sdb.Close(ctx)
	for _, q := range []string{
		`insert into users (instance_id, telegram_id) values ($1, 111) on conflict do nothing`,
		`insert into panels (instance_id, name, kind) values ($1, 'manual-e2e', 'manual')`,
		`insert into services (instance_id, user_id, product_title, price_minor, currency, panel_id, remote_username, sub_token, volume_bytes, expires_at)
		 select $1, 111, 'e2e-monthly-plan', 0, 'IRT', id, 'e2e_user', '` + zzToken + `', 10737418240, now() + interval '20 days' from panels where instance_id = $1`,
	} {
		if _, err := sdb.Exec(ctx, q, inst.ID); err != nil {
			t.Fatalf("seed: %v\n%s", err, q)
		}
	}

	// The main server's edged dials out to the edge: it joins the outside
	// network only to be able to do that.
	zzAlso["zz-edge-edged"] = wanNet
	zzRun(t, "zz-edge-edged", mainNet, []string{
		"TLS_MODE=tunnel", "CERT_DIR=/data",
		"NATS_URL=nats://zz-edge-nats:4222", "SERVICE_ID=edge", "LOG_LEVEL=debug",
	}, []string{edged}, "edged")

	// The operator adds the server, runs what the page says and brings back
	// the join code.
	fleet := func() creatorv1.EdgeFleet {
		f, err := natsx.Request[creatorv1.AdminRequest, creatorv1.EdgeFleet](ctx, conn, creatorv1.SubjAdminEdges, creatorv1.AdminRequest{Caller: r.hub})
		if err != nil {
			t.Fatal(err)
		}
		return f
	}
	added, err := natsx.Request[creatorv1.EdgeAddRequest, creatorv1.EdgeServer](ctx, conn, creatorv1.SubjAdminEdgeAdd,
		creatorv1.EdgeAddRequest{Caller: r.hub, Name: "e2e", Address: wanIP})
	if err != nil {
		t.Fatal(err)
	}
	var mainKey string
	zzWait(t, "edged's key and the command", func() bool {
		f := fleet()
		mainKey = f.Settings.MainKey
		return mainKey != "" && f.Items[0].Command != ""
	})
	if !strings.Contains(fleet().Items[0].Command, mainKey) {
		t.Fatal("the command does not carry the main server's public key")
	}
	join := zz(t, "run", "--rm", "--user", zzUID(), "-v", bin+":/bin-zz:ro", "-v", edgeState, "-e", "MAIN_PUBLIC_KEY="+mainKey, "--entrypoint", "/bin-zz/edgenode", zzImage, "joincode")
	zzAt["zz-edge-node"] = wanIP
	zzRun(t, "zz-edge-node", wanNet, []string{"MAIN_PUBLIC_KEY=" + mainKey, "ACME_MODE=local"}, []string{edgeState}, "edgenode")
	if _, err := natsx.Request[creatorv1.EdgeJoinRequest, creatorv1.EdgeServer](ctx, conn, creatorv1.SubjAdminEdgeJoin,
		creatorv1.EdgeJoinRequest{Caller: r.hub, ID: added.ID, Code: join}); err != nil {
		t.Fatal(err)
	}
	zzWait(t, "the edge is connected", func() bool { return fleet().Items[0].State == creatorv1.EdgeConnected })
	t.Logf("edge %s connected through the page's steps", added.ID)

	caPath := filepath.Join(dir, "edge", "local-ca", "ca.crt")
	curl := func(host, path string) (string, error) {
		return zzTry("curl", "-s", "-i", "--max-time", "20", "--cacert", caPath, "-A", "Mozilla/5.0",
			"--resolve", host+":8443:"+wanIP, "https://"+host+":8443"+path)
	}
	var page string
	zzWait(t, "the page through the edge", func() bool {
		var err error
		page, err = curl(zzHost, "/s/"+zzToken)
		return err == nil && strings.Contains(page, " 200 ")
	})
	_ = os.WriteFile(filepath.Join(dir, "page.html"), []byte(page), 0o644)
	if !strings.Contains(page, "e2e-monthly-plan") || !strings.Contains(page, "https://"+zzHost+"/s/"+zzToken) {
		t.Fatal("the page does not show the service with its link on the custom domain")
	}
	t.Logf("custom host %s serves the subscription", zzHost)
	p, err := curl(def, "/s/"+zzToken)
	if err != nil || !strings.Contains(p, " 200 ") {
		t.Fatalf("default host: %v %.200s", err, p)
	}
	t.Logf("default host %s serves it too", def)
	// Nothing of the main server is in what a customer receives.
	inside := []string{zzIP(t, "zz-edge-edged", mainNet), zzIP(t, "zz-edge-vpnd", mainNet), zzIP(t, "zz-edge-edged", wanNet), "zz-edge-", "10.77.0."}
	for _, s := range inside {
		if strings.Contains(page+p, s) {
			t.Errorf("a customer can read %q", s)
		}
	}
	for _, path := range []string{"/", "/api/v1/services", "/healthz", "/ask?domain=x.com", "/storage/list?key=acme"} {
		if out, _ := curl(zzHost, path); !strings.Contains(out, " 404 ") {
			t.Errorf("%s: %.100s", path, out)
		}
	}
	t.Log("other paths answer 404")
	for _, host := range []string{"nobody0000.example.net", "9router.example.net", "guard00000.example.net", "example.net"} {
		if out, err := curl(host, "/s/"+zzToken); err == nil {
			t.Errorf("%s got a certificate: %.100s", host, out)
		}
	}
	t.Log("unknown, 9router, apex and a non-VPN bot's host get no certificate")

	// The separation the two networks stand for.
	for _, target := range []string{natsIP + ":4222", zzIP(t, "zz-edge-vpnd", mainNet) + ":8082"} {
		if out, err := zzTry("docker", "exec", "zz-edge-node", "wget", "-qO-", "-T", "3", "http://"+target); err == nil {
			t.Errorf("the edge reached %s: %.80s", target, out)
		}
	}
	for _, port := range []string{"8080", "8091", "8092", "443"} {
		if out, err := zzTry("curl", "-s", "--max-time", "3", "http://"+zzIP(t, "zz-edge-edged", wanNet)+":"+port+"/"); err == nil && port != "8092" {
			t.Errorf("edged answers on the outside at %s: %.80s", port, out)
		}
	}
	nodeLogs, _ := zzTry("docker", "logs", "zz-edge-node")
	nodeFiles, _ := zzTry("sh", "-c", "grep -rl "+zzIP(t, "zz-edge-edged", wanNet)+" "+filepath.Join(dir, "edge")+" || true")
	for _, s := range []string{zzIP(t, "zz-edge-edged", wanNet), zzIP(t, "zz-edge-edged", mainNet), zzToken} {
		if strings.Contains(nodeLogs, s) {
			t.Errorf("the edge's log has %q", s)
		}
	}
	if strings.TrimSpace(nodeFiles) != "" {
		t.Errorf("the edge stored the main server's address in %s", nodeFiles)
	}
	zzWait(t, "today's subscriptions are counted", func() bool { return fleet().Items[0].SubRequests >= 2 })
	ready := zz(t, "exec", "zz-edge-edged", "wget", "-qO-", "http://127.0.0.1:8092/readyz")
	t.Logf("edged readiness: %.400s", ready)
}
