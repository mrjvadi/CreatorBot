// e2ebots drives the three Telegram bots (walletbot, creatorbot, adsbot) as
// real users would, through faketg, against the real devstack: closed NATS
// with per-role NKeys, Postgres, Redis, walletd, creatord, agentd, adsd and
// paneld. Only Telegram and TON are fake. Each scenario asserts on what the
// bot said AND on the ledger or database state behind it.
package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/nats-io/nats.go"

	adsv1 "github.com/mrjvadi/platform-contracts/ads/v1"
	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
	moneyv1 "github.com/mrjvadi/platform-contracts/money/v1"
	walletv1 "github.com/mrjvadi/platform-contracts/wallet/v1"
	"github.com/mrjvadi/platform-sdk-go/natsx"
	"github.com/mrjvadi/platform-sdk-go/servicekey"
)

const (
	oneTON = int64(1_000_000_000)

	walletBot  = "devstack_wallet_bot"
	creatorBot = "devstack_creator_bot"
	adsBot     = "devstack_ads_bot"
)

func env(k, d string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return d
}

func ton(m int64) string {
	s := fmt.Sprintf("%.9f", float64(m)/1e9)
	s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
	if s == "" || s == "-" {
		s = "0"
	}
	return s + " TON"
}

type runner struct {
	nc      *natsx.Conn
	pg      *pgx.Conn
	tg      tgc
	panel   *panelc
	natsURL string
	secret  string
	faketon string
	deposit string
	base    int64 // first user id of this run

	caller   creatorv1.Caller
	wcaller  walletv1.Caller
	adscall  adsv1.Caller
	results  []result
	failures int
}

type result struct {
	scenario, name string
	err            error
}

func (r *runner) uid(n int64) int64 { return r.base + n }

func main() {
	only := flag.String("only", "", "comma separated scenarios to run (wallet,creator,ads,nats); default all")
	flag.Parse()
	r := &runner{
		natsURL: env("NATS_URL", "nats://127.0.0.1:54222"),
		secret:  os.Getenv("SERVICE_HMAC_SECRET"),
		faketon: env("FAKETON_URL", "http://127.0.0.1:58091"),
		deposit: os.Getenv("TON_DEPOSIT_ADDRESS"),
		tg:      tgc{base: env("FAKETG_URL", "http://127.0.0.1:58092")},
	}
	if r.secret == "" || r.deposit == "" || os.Getenv("CREATOR_DSN") == "" {
		fatal("SERVICE_HMAC_SECRET, TON_DEPOSIT_ADDRESS and CREATOR_DSN are required (run scripts/e2e-bots.sh)")
	}
	// Unique users per run, so a re-run on the same stack starts clean.
	r.base = 930_000_000 + (time.Now().Unix()%1_000_000)*100
	r.caller = creatorv1.Caller{ServiceID: "panel", ServiceKey: servicekey.Derive(r.secret, "panel")}
	r.wcaller = walletv1.Caller{ServiceID: "panel", ServiceKey: servicekey.Derive(r.secret, "panel")}
	r.adscall = adsv1.Caller{ServiceID: "panel", ServiceKey: servicekey.Derive(r.secret, "panel")}

	ctx := context.Background()
	pg, err := pgx.Connect(ctx, os.Getenv("CREATOR_DSN"))
	if err != nil {
		fatal("creator database: " + strings.ReplaceAll(err.Error(), os.Getenv("CREATOR_DSN"), "***"))
	}
	defer pg.Close(ctx)
	r.pg = pg
	nc, err := natsx.Connect(r.natsURL, "devstack-e2ebots", slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn})), natsx.WithEnvAuth())
	if err != nil {
		fatal("nats: " + err.Error())
	}
	defer nc.Close()
	r.nc = nc
	if r.panel, err = loginPanel(env("PANEL_URL", "http://127.0.0.1:58090"), os.Getenv("HUB_BOT_TOKEN"), 900000001); err != nil {
		fatal("panel login: " + err.Error())
	}

	all := []struct {
		name string
		fn   func(context.Context) error
	}{
		{"wallet", r.walletScenarios},
		{"creator", r.creatorScenarios},
		{"ads", r.adsScenarios},
		{"nats", r.natsNegatives},
	}
	want := map[string]bool{}
	for _, s := range strings.Split(*only, ",") {
		if s = strings.TrimSpace(s); s != "" {
			want[s] = true
		}
	}
	for _, s := range all {
		if len(want) > 0 && !want[s.name] {
			continue
		}
		fmt.Printf("\n== %s\n", s.name)
		if err := s.fn(ctx); err != nil {
			fmt.Printf("SCENARIO %s STOPPED: %v\n", s.name, err)
			r.failures++
		}
	}
	fmt.Println("\n== summary")
	for _, x := range r.results {
		st := "PASS"
		if x.err != nil {
			st = "FAIL"
		}
		fmt.Printf("%-4s  %-8s %s\n", st, x.scenario, x.name)
	}
	if r.failures > 0 {
		fmt.Printf("\nE2E-BOTS FAIL (%d)\n", r.failures)
		os.Exit(1)
	}
	fmt.Println("\nE2E-BOTS PASS")
}

func fatal(m string) {
	fmt.Println("E2E-BOTS FAIL: " + m)
	os.Exit(1)
}

// check runs one named assertion group. A failure is recorded and returned so
// the scenario stops (later steps depend on earlier ones).
func (r *runner) check(scenario, name string, fn func() error) error {
	err := fn()
	r.results = append(r.results, result{scenario, name, err})
	if err != nil {
		r.failures++
		fmt.Printf("  FAIL %s: %v\n", name, err)
		return fmt.Errorf("%s: %w", name, err)
	}
	fmt.Printf("  ok   %s\n", name)
	return nil
}

// ── ledger and state ───────────────────────────────────────────────────────

func (r *runner) userParty(u int64) walletv1.Party {
	return walletv1.Party{Kind: walletv1.PartyUser, ID: fmt.Sprint(u)}
}

func (r *runner) balance(ctx context.Context, p walletv1.Party) (int64, error) {
	rep, err := natsx.Request[walletv1.BalanceRequest, walletv1.BalanceReply](ctx, r.nc, walletv1.SubjBalance,
		walletv1.BalanceRequest{Caller: r.wcaller, Party: p})
	if err != nil {
		return 0, fmt.Errorf("balance %s: %w", p, err)
	}
	for _, a := range rep.PerAsset {
		if a.Asset() == moneyv1.AssetTON {
			return a.Minor(), nil
		}
	}
	return 0, nil
}

func (r *runner) bal(ctx context.Context, u int64) int64 {
	b, err := r.balance(ctx, r.userParty(u))
	if err != nil {
		fatal(err.Error())
	}
	return b
}

func (r *runner) revenue(ctx context.Context) int64 {
	b, err := r.balance(ctx, walletv1.Party{Kind: walletv1.PartySystem, ID: "revenue"})
	if err != nil {
		fatal(err.Error())
	}
	return b
}

func (r *runner) chain(ctx context.Context) int64 {
	b, err := r.balance(ctx, walletv1.Party{Kind: walletv1.PartyExternal, ID: "ton"})
	if err != nil {
		fatal(err.Error())
	}
	return b
}

func (r *runner) wantBal(ctx context.Context, u int64, want int64) error {
	var got int64
	for end := time.Now().Add(15 * time.Second); ; time.Sleep(300 * time.Millisecond) {
		got = r.bal(ctx, u)
		if got == want {
			return nil
		}
		if time.Now().After(end) {
			return fmt.Errorf("user %d balance %s, want %s", u, ton(got), ton(want))
		}
	}
}

func (r *runner) statement(ctx context.Context, u int64) ([]walletv1.StatementEntry, error) {
	rep, err := natsx.Request[walletv1.StatementRequest, walletv1.StatementReply](ctx, r.nc, walletv1.SubjStatement,
		walletv1.StatementRequest{Caller: r.wcaller, TelegramID: u, Limit: 100})
	return rep.Entries, err
}

func (r *runner) withdrawals(ctx context.Context, u int64) ([]walletv1.Withdrawal, error) {
	rep, err := natsx.Request[walletv1.WithdrawalsRequest, walletv1.WithdrawalList](ctx, r.nc, walletv1.SubjWithdrawals,
		walletv1.WithdrawalsRequest{Caller: r.wcaller, TelegramID: u, Limit: 50})
	return rep.Items, err
}

// fund puts TON in a wallet the way a customer does: a top-up request and a
// deposit on the (fake) chain with its memo. It waits for the balance.
func (r *runner) fund(ctx context.Context, u int64, minor int64) error {
	before := r.bal(ctx, u)
	t, err := natsx.Request[creatorv1.TopupRequest, creatorv1.Topup](ctx, r.nc, creatorv1.SubjTopup, creatorv1.TopupRequest{
		Caller: r.caller, User: fmt.Sprintf("user:%d", u), Amount: creatorv1.Money{Asset: string(moneyv1.AssetTON), Minor: minor},
		Method: "ton", Reference: "e2ebots",
	})
	if err != nil {
		return fmt.Errorf("fund top-up: %w", err)
	}
	if err := r.chainDeposit(minor, t.Memo); err != nil {
		return err
	}
	return r.wantBal(ctx, u, before+minor)
}

var _ = nats.Version
