// Package e2e drives the ads service against a REAL walletd over a REAL
// nats-server and Postgres, with the default ads settings: fund a campaign,
// settle a day, pay the owner and the fee, refund what is left.
//
// It builds and starts the processes itself, so it needs:
//
//	ADS_E2E_PG_ADMIN_DSN  a Postgres DSN that may CREATE DATABASE (it creates
//	                      two throwaway databases and drops them afterwards)
//	NATS_SERVER_BIN       path to a nats-server binary (or one on PATH)
//
// Without ADS_E2E_PG_ADMIN_DSN the test is skipped. Run:
//
//	ADS_E2E_PG_ADMIN_DSN='postgres://u:p@127.0.0.1:5432/postgres?sslmode=disable' \
//	NATS_SERVER_BIN=/path/to/nats-server go test -count=1 -race ./internal/e2e/
package e2e_test

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	adsv1 "github.com/mrjvadi/platform-contracts/ads/v1"
	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
	memberv1 "github.com/mrjvadi/platform-contracts/member/v1"
	moneyv1 "github.com/mrjvadi/platform-contracts/money/v1"
	sponsorv1 "github.com/mrjvadi/platform-contracts/sponsor/v1"
	"github.com/mrjvadi/platform-sdk-go/identity"
	"github.com/mrjvadi/platform-sdk-go/natsx"

	"github.com/mrjvadi/ads/internal/auth"
	"github.com/mrjvadi/ads/internal/clients"
	"github.com/mrjvadi/ads/internal/service"
	"github.com/mrjvadi/ads/internal/store"
)

// Fake per-service identities for the e2e (LAW-SECCLOSE-01).
var e2eKeys, e2eSeeds = func() (map[string]*identity.Signer, map[string][]byte) {
	out := map[string]*identity.Signer{}
	seeds := map[string][]byte{}
	for _, id := range []string{"wallet", "creator", "ads", "panel"} {
		sg, seed, _, err := identity.Generate(id)
		if err != nil {
			panic(err)
		}
		out[id], seeds[id] = sg, seed
	}
	return out, seeds
}()

func e2eRegistry() string {
	raw := ""
	for id, sg := range e2eKeys {
		if raw != "" {
			raw += ","
		}
		raw += id + "=" + base64.StdEncoding.EncodeToString(sg.Public())
	}
	return raw
}

func e2eIdentityEnv(id string) []string {
	return []string{
		"SERVICE_IDENTITY_ID=" + id,
		"SERVICE_SIGNING_KEY=" + base64.StdEncoding.EncodeToString(e2eSeeds[id]),
		"SERVICE_PUBLIC_KEYS=" + e2eRegistry(),
	}
}

func quiet() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func freePort(t *testing.T) int {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}

func waitTCP(t *testing.T, port int) {
	for i := 0; i < 100; i++ {
		if c, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), 100*time.Millisecond); err == nil {
			c.Close()
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("nothing listening on %d", port)
}

type creatorFake struct{}

func (creatorFake) Instance(_ context.Context, id string) (creatorv1.Instance, error) {
	return creatorv1.Instance{ID: id, User: "user:7", Free: false}, nil
}

// db creates a database, applies the migrations in dir, and returns its DSN.
func db(t *testing.T, admin, name string, dirs ...string) string {
	t.Helper()
	ctx := context.Background()
	ac, err := pgx.Connect(ctx, admin)
	if err != nil {
		t.Fatalf("admin connect: %v", err)
	}
	defer ac.Close(ctx)
	if _, err := ac.Exec(ctx, "create database "+name); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		c, err := pgx.Connect(ctx, admin)
		if err == nil {
			defer c.Close(ctx)
			_, _ = c.Exec(ctx, "drop database if exists "+name+" with (force)")
		}
	})
	u, _ := url.Parse(admin)
	u.Path = "/" + name
	dsn := u.String()
	c, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close(ctx)
	for _, dir := range dirs {
		files, _ := filepath.Glob(filepath.Join(dir, "0*.sql"))
		for _, f := range files {
			b, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := c.Exec(ctx, string(b)); err != nil {
				t.Fatalf("%s: %v", f, err)
			}
		}
	}
	return dsn
}

// runtimeDSN creates the service's runtime login (LAW-SECCLOSE-04) and
// returns a DSN for it; the owner DSN is refused by the store.
func runtimeDSN(t *testing.T, ownerDSN, role, login string) string {
	t.Helper()
	ctx := context.Background()
	c, err := pgx.Connect(ctx, ownerDSN)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close(ctx)
	for _, stmt := range []string{
		"drop role if exists " + login,
		"create role " + login + " login password 'fake-e2e' nosuperuser nobypassrls",
		"grant " + role + " to " + login,
	} {
		if _, err := c.Exec(ctx, stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
	u, _ := url.Parse(ownerDSN)
	u.User = url.UserPassword(login, "fake-e2e")
	return u.String()
}

func start(t *testing.T, name string, env []string, bin string, args ...string) {
	t.Helper()
	cmd := exec.Command(bin, args...)
	cmd.Env = append(os.Environ(), env...)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Start(); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Signal(os.Interrupt)
		done := make(chan struct{})
		go func() { _ = cmd.Wait(); close(done) }()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			_ = cmd.Process.Kill()
			<-done
		}
		if t.Failed() {
			// Process output never carries key material (walletd does not log it).
			t.Logf("%s output:\n%s", name, strings.TrimSpace(out.String()))
		}
	})
}

func TestAdsCycleAgainstARealWalletd(t *testing.T) {
	admin := os.Getenv("ADS_E2E_PG_ADMIN_DSN")
	if admin == "" {
		t.Skip("ADS_E2E_PG_ADMIN_DSN is not set")
	}
	natsBin := os.Getenv("NATS_SERVER_BIN")
	if natsBin == "" {
		p, err := exec.LookPath("nats-server")
		if err != nil {
			t.Skip("NATS_SERVER_BIN is not set and nats-server is not on PATH")
		}
		natsBin = p
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	tmp := t.TempDir()

	suffix := fmt.Sprintf("%d", time.Now().UnixNano()%1_000_000_000)
	walletDSN := runtimeDSN(t, db(t, admin, "wallet_e2e_"+suffix, "../../../wallet/migrations"), "wallet_app", "wallet_e2e_login_"+suffix)
	adsDSN := runtimeDSN(t, db(t, admin, "ads_e2e_"+suffix, "../../migrations"), "ads_app", "ads_e2e_login_"+suffix)

	natsPort := freePort(t)
	start(t, "nats-server", nil, natsBin, "-a", "127.0.0.1", "-p", fmt.Sprint(natsPort))
	waitTCP(t, natsPort)
	natsURL := fmt.Sprintf("nats://127.0.0.1:%d", natsPort)

	walletd := filepath.Join(tmp, "walletd")
	build := exec.Command("go", "build", "-o", walletd, "./cmd/walletd")
	build.Dir = "../../../wallet"
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("building walletd: %v\n%s", err, out)
	}
	healthPort := freePort(t)
	start(t, "walletd", append([]string{
		"POSTGRES_DSN=" + walletDSN, "NATS_URL=" + natsURL,
		fmt.Sprintf("HEALTH_ADDR=127.0.0.1:%d", healthPort),
	}, e2eIdentityEnv("wallet")...), walletd)
	waitTCP(t, healthPort)

	log := quiet()
	reg, err := identity.ParseRegistry(e2eRegistry())
	if err != nil {
		t.Fatal(err)
	}
	connect := func(name string) *natsx.Conn {
		c, err := natsx.Connect(natsURL, name, log, natsx.WithIdentity(e2eKeys[name], reg))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(c.Close)
		return c
	}
	// Two roles, as in production: creator tops users up out of the treasury;
	// ads does everything else.
	creatorW, err := clients.New(connect("creator"), "creator")
	if err != nil {
		t.Fatal(err)
	}
	adsW, err := clients.New(connect("ads"), "ads")
	if err != nil {
		t.Fatal(err)
	}

	bal := func(party string) int64 {
		t.Helper()
		var last error
		for i := 0; i < 20; i++ {
			r, err := adsW.Balance(ctx, party)
			if err == nil {
				return r.Spendable.Minor()
			}
			last = err
			time.Sleep(250 * time.Millisecond)
		}
		t.Fatalf("balance %s: %v", party, last)
		return 0
	}

	const adv = "user:900"
	topup, _ := moneyv1.NewPositive(moneyv1.AssetTON, 10_000_000_000)
	var terr error
	for i := 0; i < 20; i++ { // walletd may still be subscribing
		if terr = creatorW.Transfer(ctx, "e2e-topup", "system:treasury", adv, topup, "topup"); terr == nil {
			break
		}
		time.Sleep(250 * time.Millisecond)
	}
	if terr != nil {
		t.Fatalf("topping up the advertiser: %v", terr)
	}

	// ── the ads service, default settings ──
	st, err := store.Open(ctx, adsDSN)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	settings, err := st.Settings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("default ads asset: %s", settings.Asset)
	asset := settings.Asset

	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	_ = pub
	now := time.Date(2026, 9, 22, 8, 0, 0, 0, time.UTC)
	svc, err := service.New(st, creatorFake{}, adsW, nil, auth.New("panel"), func() time.Time { return now },
		service.Config{Key: priv, AdsAccount: "system:ads", Revenue: "system:revenue"}, log)
	if err != nil {
		t.Fatal(err)
	}
	svc.SetStanding(coveredEverywhere{})
	hub := adsv1.Caller{ServiceID: "panel"}

	c, err := svc.CreateCampaign(ctx, adsv1.CreateCampaign{Caller: hub, User: adv, ChatID: -300, Title: "Ad", JoinURL: "https://t.me/+ad",
		PricePer100: adsv1.Money{Asset: asset, Minor: 100000}, Key: "form"})
	if err != nil {
		t.Fatal(err)
	}
	const budget = 2500
	if _, err := svc.FundCampaign(ctx, adsv1.FundCampaign{Caller: hub, User: adv, ID: c.ID,
		Amount: adsv1.Money{Asset: asset, Minor: budget}, Key: "fund"}); err != nil {
		t.Fatalf("funding a campaign in the default asset %s against the real wallet: %v", asset, err)
	}
	if got := bal("system:ads"); got != budget {
		t.Fatalf("escrow = %d, want %d", got, budget)
	}
	if _, err := svc.DecideCampaign(ctx, adsv1.DecideCampaign{Caller: hub, ID: c.ID, Approve: true, By: "user:1"}); err != nil {
		t.Fatal(err)
	}
	// The advertiser's link is inactive until a real join request proves
	// it; that request pays nobody. Then each member clicks in the bot
	// and asks through the one shared link.
	ask := sponsorv1.SlotsRequest{Instance: "inst_paid", Product: "uploader", OfferedSlots: 1}
	if reply, err := svc.Slots(ctx, ask); err != nil || len(reply.Slots.Slots) != 0 {
		t.Fatalf("unproved link shown: %+v %v", reply.Slots, err)
	}
	decide := func(user int64) memberv1.JoinDecision {
		t.Helper()
		d, err := svc.JoinDecide(ctx, memberv1.JoinDecideRequest{Bot: "42", ChatID: -300, UserID: user,
			LinkURL: "https://t.me/+ad", CreatesJoinRequest: true, RequestedAt: now})
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	if d := decide(99); d.Action != memberv1.JoinPending || d.Reason != "link_verified" {
		t.Fatalf("proving request: %+v", d)
	}
	reply, err := svc.Slots(ctx, ask)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sponsorv1.Verify(pub, reply, "inst_paid", now); err != nil {
		t.Fatal(err)
	}
	for u := int64(1); u <= 2; u++ {
		if err := svc.JoinIntent(ctx, sponsorv1.JoinIntent{Instance: "inst_paid", CampaignID: c.ID, ChatID: -300,
			UserID: u, Nonce: fmt.Sprintf("e2e-nonce-0123456789abcdef-%d", u), ClickedAt: now}); err != nil {
			t.Fatal(err)
		}
		if d := decide(u); d.Action != memberv1.JoinApprove {
			t.Fatalf("member %d: %+v", u, d)
		}
	}
	now = now.Add(8 * 24 * time.Hour) // both stay past the week: 2000 earned
	rep, err := svc.Settle(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Settlements != 1 || rep.PaidMinor+rep.FeeMinor != 2000 {
		t.Fatalf("settle: %+v, want one settlement worth 2000", rep)
	}
	if got := bal("user:7"); got != rep.PaidMinor || rep.PaidMinor <= 0 {
		t.Fatalf("owner holds %d, settle paid %d", got, rep.PaidMinor)
	}
	if got := bal("system:revenue"); got != rep.FeeMinor || rep.FeeMinor <= 0 {
		t.Fatalf("revenue holds %d, settle charged %d", got, rep.FeeMinor)
	}
	if got := bal("system:ads"); got != budget-2000 {
		t.Fatalf("escrow after payout = %d, want %d", got, budget-2000)
	}
	// Delete: the 500 left goes back to the advertiser; nothing else is in the escrow.
	before := bal(adv)
	if _, err := svc.DeleteCampaign(ctx, adsv1.CampaignAction{Caller: hub, User: adv, ID: c.ID}); err != nil {
		t.Fatalf("refund: %v", err)
	}
	if got := bal(adv) - before; got != budget-2000 {
		t.Fatalf("refund = %d, want %d", got, budget-2000)
	}
	if got := bal("system:ads"); got != 0 {
		t.Fatalf("escrow = %d after the refund, want 0", got)
	}
	// The wallet's debit policy: ads may not draw on the treasury or on
	// another service's accounts, however well it authenticates.
	mint, _ := moneyv1.NewPositive(moneyv1.AssetTON, 1)
	for _, from := range []string{"system:treasury", "system:revenue"} {
		err := adsW.Transfer(ctx, "e2e-mint-"+from, from, adv, mint, "mint")
		if err == nil || !strings.Contains(err.Error(), "permission_denied") {
			t.Fatalf("ads debiting %s: %v, want permission_denied", from, err)
		}
	}
	// The advertiser is out exactly what the members earned.
	if got := bal(adv); got != 10_000_000_000-2000 {
		t.Fatalf("advertiser = %d, want %d", got, int64(10_000_000_000-2000))
	}
}

// coveredEverywhere is a member service whose pool is admin in every chat; the
// readiness rules themselves are tested in the service package.
type coveredEverywhere struct{}

func (coveredEverywhere) Standing(context.Context, int64) (clients.StandingInfo, error) {
	return clients.StandingInfo{Covered: true}, nil
}
func (coveredEverywhere) Suggest(context.Context, int) ([]clients.SuggestedBot, error) {
	return nil, nil
}
func (coveredEverywhere) Pool(context.Context) ([]clients.PoolBot, error) { return nil, nil }
