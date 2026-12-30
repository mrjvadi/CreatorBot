// e2e is the first end-to-end purchase against the dev stack: seed the catalog,
// wait for an agent, top up a user, buy the uploader plan, wait for the
// instance, and check the money moved by exactly the price.
package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/nats-io/nats.go"

	agentv1 "github.com/mrjvadi/platform-contracts/agent/v1"
	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
	memberv1 "github.com/mrjvadi/platform-contracts/member/v1"
	moneyv1 "github.com/mrjvadi/platform-contracts/money/v1"
	walletv1 "github.com/mrjvadi/platform-contracts/wallet/v1"
	"github.com/mrjvadi/platform-sdk-go/natsx"
	"github.com/mrjvadi/platform-sdk-go/servicekey"
)

const (
	productID = "prod-uploader"
	slug      = "uploader"
	versionID = "ver-uploader-1"
	oneTON    = int64(1_000_000_000)
	callerID  = "panel"

	// memberCaller is who asks memberbotd in step 8: the ads service is the
	// caller with the highest rate allowance in production.
	memberCaller = "ads"
)

func env(k, d string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return d
}

func main() {
	natsURL := flag.String("nats", env("NATS_URL", "nats://127.0.0.1:54222"), "NATS URL")
	secret := flag.String("secret", os.Getenv("SERVICE_HMAC_SECRET"), "service HMAC secret (prefer env)")
	dsn := flag.String("creator-dsn", os.Getenv("CREATOR_DSN"), "creator database DSN")
	ref := flag.String("artifact", os.Getenv("ARTIFACT_REF"), "artifact ref, uploader@sha256:<hex>")
	userID := flag.String("user", env("E2E_USER", "900000001"), "numeric user id")
	planID := flag.String("plan", env("E2E_PLAN", "plan-uploader-dev"), "plan id")
	flag.Parse()

	if *secret == "" || *dsn == "" || *ref == "" {
		fail("SERVICE_HMAC_SECRET, CREATOR_DSN and ARTIFACT_REF are required")
	}
	r := &runner{
		user:   "user:" + *userID,
		plan:   *planID,
		ref:    *ref,
		caller: creatorv1.Caller{ServiceID: callerID, ServiceKey: servicekey.Derive(*secret, callerID)},
	}
	r.wcaller = walletv1.Caller{ServiceID: r.caller.ServiceID, ServiceKey: r.caller.ServiceKey}
	// The wallet's debit policy lets only creator draw on system:treasury (the
	// panel may not), so the step-3 seed transfer is made as creator, which is
	// who credits top-ups in production.
	r.treasuryCaller = walletv1.Caller{ServiceID: "creator", ServiceKey: servicekey.Derive(*secret, "creator")}

	ctx := context.Background()
	pg, err := pgx.Connect(ctx, *dsn)
	if err != nil {
		fail("creator database: " + redact(err.Error(), *dsn))
	}
	defer pg.Close(ctx)
	r.pg = pg

	r.natsURL = *natsURL
	r.webprobeRef = os.Getenv("WEBPROBE_REF")
	r.zoneFile = env("ZONE_FILE", "dns/zone.json")
	if r.webprobeRef == "" {
		fail("WEBPROBE_REF is required (run scripts/up.sh)")
	}
	r.productEnv = os.Getenv("PRODUCT_ENV_FILE")
	// The e2e role's identity comes from NATS_NKEY_SEED / NATS_INBOX_PREFIX in
	// the environment (scripts/e2e.sh loads env/e2e.env).
	conn, err := natsx.Connect(*natsURL, "devstack-e2e", slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn})), natsx.WithEnvAuth())
	if err != nil {
		fail("nats: " + err.Error())
	}
	defer conn.Close()
	r.nc = conn

	if err := r.run(ctx); err != nil {
		fail(err.Error())
	}
	fmt.Println("E2E PASS")
}

func fail(msg string) {
	fmt.Println("E2E FAIL: " + msg)
	os.Exit(1)
}

func redact(s, secret string) string { return strings.ReplaceAll(s, secret, "***") }

func step(n int, format string, a ...any) {
	fmt.Printf("[%d] %s\n", n, fmt.Sprintf(format, a...))
}

type runner struct {
	pg      *pgx.Conn
	nc      *natsx.Conn
	user    string
	plan    string
	ref     string
	caller  creatorv1.Caller
	wcaller walletv1.Caller

	// treasuryCaller is the caller allowed to debit system:treasury.
	treasuryCaller walletv1.Caller

	natsURL    string
	productEnv string // path to the product role's env file (step 9)

	// Step 10 (domains.go).
	webprobeRef string // WEBPROBE_REF
	zoneFile    string // fakedns zone file the driver rewrites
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

func ton(m int64) string { return fmt.Sprintf("%.9f TON (%d minor)", float64(m)/1e9, m) }

func (r *runner) run(ctx context.Context) error {
	userParty := walletv1.Party{Kind: walletv1.PartyUser, ID: strings.TrimPrefix(r.user, "user:")}
	revParty := walletv1.Party{Kind: walletv1.PartySystem, ID: "revenue"}

	// 1. seed
	step(1, "seed catalog (idempotent): product %s, version %s, plan %s", slug, versionID, r.plan)
	price, err := r.seed(ctx)
	if err != nil {
		return fmt.Errorf("seed: %w", err)
	}
	step(1, "plan price = %s", ton(price))

	// 2. wait for a server
	step(2, "wait (<=60s) for a fresh agent heartbeat that holds the artifact")
	deadline := time.Now().Add(60 * time.Second)
	var server string
	for {
		err := r.pg.QueryRow(ctx, `select id from servers
			where capacity > 0 and not draining and memory_free_mb >= 128
			  and last_seen > now() - interval '60 seconds' and $1 = any(images)
			order by last_seen desc limit 1`, r.ref).Scan(&server)
		if err == nil {
			break
		}
		if err != pgx.ErrNoRows {
			return fmt.Errorf("servers query: %w", err)
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("no server with the artifact registered within 60s (check agentd logs and that ARTIFACT_REF matches ALLOWED_IMAGES)")
		}
		time.Sleep(2 * time.Second)
	}
	step(2, "server %q is ready", server)

	// 3. top up
	// Was this plan already bought by this user? Then a re-run replays it and
	// the money check is skipped.
	prior, err := natsx.Request[creatorv1.ForUser, creatorv1.PurchaseList](ctx, r.nc, creatorv1.SubjPurchases,
		creatorv1.ForUser{Caller: r.caller, User: r.user})
	if err != nil {
		return fmt.Errorf("list purchases: %w", err)
	}
	already := false
	for _, p := range prior.Items {
		if p.Plan == r.plan && p.State == "completed" {
			already = true
		}
	}

	step(3, "top up %s with 5 TON from system:treasury (idempotent key)", r.user)
	before0, err := r.balance(ctx, userParty)
	if err != nil {
		return err
	}
	_, err = natsx.Request[walletv1.TransferRequest, walletv1.PayReply](ctx, r.nc, walletv1.SubjTransfer, walletv1.TransferRequest{
		Caller:         r.treasuryCaller,
		IdempotencyKey: "devstack-topup-" + strings.TrimPrefix(r.user, "user:"),
		From:           walletv1.Party{Kind: walletv1.PartySystem, ID: "treasury"},
		To:             userParty,
		Amount:         moneyv1.MustPositive(moneyv1.AssetTON, 5*oneTON),
		Reason:         "topup",
	})
	if err != nil {
		return fmt.Errorf("topup: %w", err)
	}
	userBefore, err := r.balance(ctx, userParty)
	if err != nil {
		return err
	}
	revBefore, err := r.balance(ctx, revParty)
	if err != nil {
		return err
	}
	step(3, "balance before topup %s, after %s; revenue %s", ton(before0), ton(userBefore), ton(revBefore))

	// 4. purchase
	step(4, "purchase plan %s (idempotent key)", r.plan)
	pur, err := natsx.Request[creatorv1.PurchaseRequest, creatorv1.Purchase](ctx, r.nc, creatorv1.SubjPurchase, creatorv1.PurchaseRequest{
		Caller:   r.caller,
		User:     r.user,
		Plan:     r.plan,
		Title:    "devstack uploader",
		Username: "devstack_bot",
		Settings: []byte(`{"bot_token":"123456:devstack-fake"}`),
		Key:      "devstack-purchase-" + strings.TrimPrefix(r.user, "user:"),
	})
	if err != nil {
		return fmt.Errorf("purchase: %w", err)
	}
	step(4, "purchase %s state=%s", pur.ID, pur.State)

	// 5. poll purchase
	step(5, "poll purchase until completed (<=3m)")
	deadline = time.Now().Add(3 * time.Minute)
	last := ""
	var instanceID string
	for {
		list, err := natsx.Request[creatorv1.ForUser, creatorv1.PurchaseList](ctx, r.nc, creatorv1.SubjPurchases,
			creatorv1.ForUser{Caller: r.caller, User: r.user})
		if err != nil {
			return fmt.Errorf("poll purchases: %w", err)
		}
		var cur *creatorv1.Purchase
		for i := range list.Items {
			if list.Items[i].ID == pur.ID {
				cur = &list.Items[i]
			}
		}
		if cur == nil {
			return fmt.Errorf("purchase %s not found in the user's list", pur.ID)
		}
		if cur.State != last {
			step(5, "state=%s", cur.State)
			last = cur.State
		}
		if cur.State == "failed" || cur.State == "refused" {
			return fmt.Errorf("purchase %s: failure=%q", cur.State, cur.Failure)
		}
		if cur.State == "completed" {
			instanceID = cur.Instance
			break
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("purchase stuck in state %q after 3m", cur.State)
		}
		time.Sleep(2 * time.Second)
	}

	// 6. poll instance
	step(6, "poll instance %s until observed=running (<=3m)", instanceID)
	deadline = time.Now().Add(3 * time.Minute)
	var inst creatorv1.Instance
	last = ""
	for {
		list, err := natsx.Request[creatorv1.ForUser, creatorv1.InstanceList](ctx, r.nc, creatorv1.SubjInstances,
			creatorv1.ForUser{Caller: r.caller, User: r.user})
		if err != nil {
			return fmt.Errorf("poll instances: %w", err)
		}
		found := false
		for _, i := range list.Items {
			if i.ID == instanceID {
				inst, found = i, true
			}
		}
		if found {
			st := fmt.Sprintf("observed=%s health=%s", inst.Observed, inst.Health)
			if st != last {
				step(6, "%s", st)
				last = st
			}
			if inst.Observed == "running" {
				break
			}
			if inst.Observed == "failed" {
				return fmt.Errorf("instance failed: %q", inst.Failure)
			}
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("instance not running after 3m (last: %s)", last)
		}
		time.Sleep(2 * time.Second)
	}
	step(6, "instance=%s server=%s admin_url=%q", inst.ID, inst.Server, inst.AdminURL)

	// 7. money
	userAfter, err := r.balance(ctx, userParty)
	if err != nil {
		return err
	}
	revAfter, err := r.balance(ctx, revParty)
	if err != nil {
		return err
	}
	step(7, "user %s -> %s ; revenue %s -> %s", ton(userBefore), ton(userAfter), ton(revBefore), ton(revAfter))
	if already {
		step(7, "plan was already bought in an earlier run; purchase replayed, exact-delta check skipped")
	} else {
		if d := userBefore - userAfter; d != price {
			return fmt.Errorf("user balance dropped by %d, expected the price %d", d, price)
		}
		if d := revAfter - revBefore; d != price {
			return fmt.Errorf("revenue rose by %d, expected the price %d", d, price)
		}
		step(7, "user dropped by exactly the price and revenue rose by the same amount")
	}

	if err := r.memberCheck(ctx); err != nil {
		return err
	}
	if err := r.boundaries(ctx); err != nil {
		return err
	}
	if err := r.customDomains(ctx); err != nil {
		return err
	}
	return r.tonDeposits(ctx)
}

// readEnvFile parses KEY=VALUE lines. Values are never printed.
func readEnvFile(path string) (map[string]string, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if k, v, ok := strings.Cut(line, "="); ok {
			out[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
	}
	return out, nil
}

// authOptsFrom returns the dial options for the identity in an env file, by
// the same code path a service uses (natsx.AuthFromEnv), without leaving the
// values in this process's environment.
func authOptsFrom(path string) ([]nats.Option, error) {
	kv, err := readEnvFile(path)
	if err != nil {
		return nil, err
	}
	keys := []string{natsx.EnvNKeySeed, natsx.EnvNKeySeedFile, natsx.EnvInboxPrefix}
	saved := map[string]string{}
	for _, k := range keys {
		saved[k] = os.Getenv(k)
		os.Unsetenv(k)
		if v, ok := kv[k]; ok {
			os.Setenv(k, v)
		}
	}
	defer func() {
		for _, k := range keys {
			if saved[k] == "" {
				os.Unsetenv(k)
			} else {
				os.Setenv(k, saved[k])
			}
		}
	}()
	return natsx.AuthFromEnv()
}

// boundaries is step 9: the bus refuses what the roles may not do. Every check
// prints one line; an outcome other than the expected one fails the run.
func (r *runner) boundaries(ctx context.Context) error {
	step(9, "NATS boundaries (role product, and no credentials)")
	if r.productEnv == "" {
		return fmt.Errorf("PRODUCT_ENV_FILE is not set")
	}
	auth, err := authOptsFrom(r.productEnv)
	if err != nil {
		return fmt.Errorf("product credentials: %w", err)
	}

	var mu sync.Mutex
	var violations []string
	onErr := func(_ *nats.Conn, sub *nats.Subscription, err error) {
		mu.Lock()
		defer mu.Unlock()
		subj := ""
		if sub != nil {
			subj = sub.Subject
		}
		violations = append(violations, subj+"|"+err.Error())
	}
	waitViolation := func(match string) (string, bool) {
		for end := time.Now().Add(3 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
			mu.Lock()
			for _, v := range violations {
				if strings.Contains(v, "Permissions Violation") && strings.Contains(v, match) {
					mu.Unlock()
					return v, true
				}
			}
			mu.Unlock()
		}
		return "", false
	}

	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))
	opts := append(append([]nats.Option{}, auth...), nats.ErrorHandler(onErr))
	pc, err := natsx.Connect(r.natsURL, "devstack-e2e-product", log, natsx.WithNATSOptions(opts...), natsx.WithTimeout(3*time.Second))
	if err != nil {
		return fmt.Errorf("product connect: %w", err)
	}
	defer pc.Close()
	// The raw connection for subscribe/publish checks, same identity.
	raw, err := nats.Connect(r.natsURL, append([]nats.Option{nats.Name("devstack-e2e-product-raw")}, opts...)...)
	if err != nil {
		return fmt.Errorf("product raw connect: %w", err)
	}
	defer raw.Close()

	// a. the product must not reach the wallet.
	cctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	_, err = natsx.Request[walletv1.BalanceRequest, walletv1.BalanceReply](cctx, pc, walletv1.SubjBalance,
		walletv1.BalanceRequest{Caller: r.wcaller, Party: walletv1.Party{Kind: walletv1.PartySystem, ID: "revenue"}})
	cancel()
	if err == nil || (errorsv1.CodeOf(err) != errorsv1.CodeDeadlineExceeded && errorsv1.CodeOf(err) != errorsv1.CodeUnavailable) {
		return fmt.Errorf("[9a] product asking %s: expected no answer, got err=%v", walletv1.SubjBalance, err)
	}
	if v, ok := waitViolation(walletv1.SubjBalance); ok {
		step(9, "a. product -> %s: no answer (%s), and the server reported a violation: OK", walletv1.SubjBalance, errorsv1.CodeOf(err))
		_ = v
	} else {
		step(9, "a. product -> %s: no answer (%s): OK", walletv1.SubjBalance, errorsv1.CodeOf(err))
	}

	// b. the product must not take work off the member-workers queue.
	mark := len(violations)
	if _, err := raw.QueueSubscribe(memberv1.SubjCheck, memberv1.SubjQueue, func(*nats.Msg) {}); err != nil {
		return fmt.Errorf("[9b] subscribe call itself failed (the refusal is expected asynchronously): %w", err)
	}
	_ = raw.Flush()
	if _, ok := waitViolation(memberv1.SubjCheck); !ok {
		return fmt.Errorf("[9b] product subscribing to %s (queue %s) was NOT refused (violations seen after mark: %d)", memberv1.SubjCheck, memberv1.SubjQueue, len(violations)-mark)
	}
	step(9, "b. product subscribe %s queue %s: refused (Permissions Violation): OK", memberv1.SubjCheck, memberv1.SubjQueue)

	// c. the product may ask memberbot.
	rep, err := natsx.Request[memberv1.CheckRequest, memberv1.CheckReply](ctx, pc, memberv1.SubjCheck,
		memberv1.CheckRequest{Caller: memberCaller, ChatID: -100500, TelegramID: 100001})
	if err != nil {
		return fmt.Errorf("[9c] product asking %s must be answered: %w", memberv1.SubjCheck, err)
	}
	if !rep.Member {
		return fmt.Errorf("[9c] product got a reply but member=%v, want true", rep.Member)
	}
	step(9, "c. product -> %s: answered (member=%v status=%s): OK", memberv1.SubjCheck, rep.Member, rep.Status)

	// d. no credentials, no connection.
	bad, err := nats.Connect(r.natsURL, nats.Name("devstack-e2e-anon"), nats.Timeout(3*time.Second), nats.MaxReconnects(0))
	if err == nil {
		bad.Close()
		return fmt.Errorf("[9d] a connection with no credentials was ACCEPTED")
	}
	step(9, "d. no credentials: connect refused (%v): OK", err)

	// e. the product must not publish agent heartbeats.
	if err := raw.Publish(agentv1.SubjHeartbeat, []byte("{}")); err != nil {
		return fmt.Errorf("[9e] publish call failed locally: %w", err)
	}
	_ = raw.Flush()
	if _, ok := waitViolation(agentv1.SubjHeartbeat); !ok {
		return fmt.Errorf("[9e] product publishing %s was NOT refused", agentv1.SubjHeartbeat)
	}
	step(9, "e. product publish %s: refused (Permissions Violation): OK", agentv1.SubjHeartbeat)
	return nil
}

// memberCheck asks memberbotd, as caller "ads", the four questions faketg
// answers deterministically (cmd/faketg): the user id's last digit picks the
// status, and one chat is one the bot cannot see into.
func (r *runner) memberCheck(ctx context.Context) error {
	step(8, "member.check as caller %q against memberbotd (faketg answers by user id)", memberCaller)
	for _, c := range []struct {
		what                 string
		chat, user           int64
		member, unverifiable bool
		status               memberv1.Status
	}{
		{"member", -100500, 100001, true, false, memberv1.StatusMember},
		{"left", -100500, 100002, false, false, memberv1.StatusLeft},
		{"restricted, is_member=false", -100500, 100003, false, false, memberv1.StatusLeft},
		{"chat the bot cannot see", -1009999, 100001, false, true, memberv1.StatusUnknown},
	} {
		rep, err := r.checkMember(ctx, c.chat, c.user)
		if err != nil {
			return fmt.Errorf("member.check %s: %w", c.what, err)
		}
		step(8, "%-28s -> member=%v status=%s unverifiable=%v", c.what, rep.Member, rep.Status, rep.Unverifiable)
		if rep.Member != c.member || rep.Status != c.status || rep.Unverifiable != c.unverifiable {
			return fmt.Errorf("member.check %s: got member=%v status=%s unverifiable=%v, want member=%v status=%s unverifiable=%v",
				c.what, rep.Member, rep.Status, rep.Unverifiable, c.member, c.status, c.unverifiable)
		}
		if rep.CheckedAt.IsZero() {
			return fmt.Errorf("member.check %s: CheckedAt is empty", c.what)
		}
	}
	return nil
}

// checkMember retries only "nobody is serving": memberbotd may have started a
// moment before this ran. Any other failure is the answer.
func (r *runner) checkMember(ctx context.Context, chat, user int64) (memberv1.CheckReply, error) {
	req := memberv1.CheckRequest{Caller: memberCaller, ChatID: chat, TelegramID: user}
	deadline := time.Now().Add(30 * time.Second)
	for {
		rep, err := natsx.Request[memberv1.CheckRequest, memberv1.CheckReply](ctx, r.nc, memberv1.SubjCheck, req)
		if err == nil || errorsv1.CodeOf(err) != errorsv1.CodeUnavailable || time.Now().After(deadline) {
			return rep, err
		}
		time.Sleep(time.Second)
	}
}

// seed inserts the catalog rows if missing and returns the plan price.
func (r *runner) seed(ctx context.Context) (int64, error) {
	tx, err := r.pg.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	stmts := []struct {
		sql  string
		args []any
	}{
		{`insert into products (id, slug, title, description) values ($1,$2,'Uploader','Dev stack uploader bot')
		  on conflict (id) do nothing`, []any{productID, slug}},
		{`insert into product_versions (id, product_id, version, artifact_ref, released, memory_mb)
		  values ($1,$2,'1.0.0',$3,true,128)
		  on conflict (id) do update set artifact_ref = excluded.artifact_ref, released = true, memory_mb = 128`,
			[]any{versionID, productID, r.ref}},
		{`insert into plans (id, product_id, version_id, title, price_minor, price_asset, term_days, renewable, grace_period_days, free)
		  values ($1,$2,$3,'Uploader dev',$4,'TON',30,true,3,false)
		  on conflict (id) do nothing`, []any{r.plan, productID, versionID, oneTON}},
	}
	for _, s := range stmts {
		if _, err := tx.Exec(ctx, s.sql, s.args...); err != nil {
			return 0, err
		}
	}
	if err := seedWebprobe(ctx, tx, r.webprobeRef); err != nil {
		return 0, err
	}
	var price int64
	var asset string
	if err := tx.QueryRow(ctx, `select price_minor, price_asset from plans where id = $1`, r.plan).Scan(&price, &asset); err != nil {
		return 0, err
	}
	if asset != "TON" {
		return 0, fmt.Errorf("plan priced in %s, expected TON", asset)
	}
	return price, tx.Commit(ctx)
}
