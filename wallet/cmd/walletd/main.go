// Command walletd is the wallet service.
//
// It owns the ledger database and answers money requests over NATS. It is the
// only process that connects to the wallet's Postgres — the bot, and every
// other service, reaches it through the same subjects any consumer uses, with
// no privileged path (see STRUCTURE.md).
//
// Only `svc.v1.wallet.*` is served (LAW-SECCLOSE-05). The legacy botpay
// `pay.*` surface, its float amounts and its events are removed, not
// disabled: no code, client or NATS role names them.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	servicev1 "github.com/mrjvadi/platform-contracts/service/v1"
	walletv1 "github.com/mrjvadi/platform-contracts/wallet/v1"

	"github.com/mrjvadi/platform-sdk-go/natsx"

	"github.com/mrjvadi/wallet/internal/auth"
	"github.com/mrjvadi/wallet/internal/ledger"
	"github.com/mrjvadi/wallet/internal/money"
	"github.com/mrjvadi/wallet/internal/policy"
	"github.com/mrjvadi/wallet/internal/store"
	"github.com/mrjvadi/wallet/internal/tonrate"
	"github.com/mrjvadi/wallet/internal/walletapi"
)

// version is set at build time with -ldflags.
var version = "dev"

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))

	if err := run(log); err != nil {
		log.Error("walletd stopped", "err", err)
		os.Exit(1)
	}
}

func run(log *slog.Logger) error {
	cfg, err := loadConfig()
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	// ── the ledger ─────────────────────────────────────────────────────────

	st, err := store.Open(ctx, cfg.PostgresDSN)
	if err != nil {
		return err
	}
	defer st.Close()

	if err := ensureSystemAccounts(ctx, st, log); err != nil {
		return err
	}

	payer, err := policy.NewPayer(st, st.Registry(), []money.Asset{money.AssetCredit, money.AssetTON})
	if err != nil {
		return err
	}

	// ── authorization ──────────────────────────────────────────────────────
	// Authentication is the signed per-service identity on the transport
	// (natsx.WithEnvIdentity below): walletd does not start without its own
	// key and the public registry, and unsigned or forged deliveries never
	// reach a handler. The authorizer is the subject-level half.

	authorizer := auth.New(nil, cfg.TrustedServices...)
	log.Info("authorization", "policy", authorizer.Describe())

	debitSpec := cfg.DebitPolicy
	if debitSpec == "" {
		debitSpec = auth.DefaultDebitSpec
	}
	debit, err := auth.ParseDebitPolicy(debitSpec)
	if err != nil {
		return err // a typo must not silently widen or narrow who can debit whom
	}
	log.Info("limits", "p2p_daily_cap", cfg.Limits.P2PDailyCap, "p2p_max_per_transfer", cfg.Limits.P2PMaxPerTransfer,
		"withdraw_min", cfg.Limits.WithdrawMin, "withdraw_fee", cfg.Limits.WithdrawFee,
		"withdraw_max_pending", cfg.Limits.WithdrawMaxPending,
		"admin_services", strings.Join(cfg.AdminServices, ","), "totals_services", strings.Join(cfg.TotalsServices, ","))
	log.Info("debit policy", "services", debit.Describe(), "custom", cfg.DebitPolicy != "")

	// ── transport ──────────────────────────────────────────────────────────

	conn, err := natsx.Connect(cfg.NATSURL, "walletd/"+version, log, natsx.WithEnvAuth(), natsx.WithEnvIdentity())
	if err != nil {
		return err
	}
	defer conn.Close()

	// The one Toman-to-TON path: the live rate comes from baseprog's
	// currency service on this same bus; no fresh rate, no quote.
	tonQuoter := &tonrate.Client{Req: natsRequester{conn: conn}}
	if err := serveV1(conn, walletapi.New(st, payer, authorizer, uuidIDs{}, systemClock{}).
		WithTonQuoter(tonQuoter).
		WithDebitPolicy(debit).
		WithLimits(cfg.Limits).
		WithRefundCap(cfg.RefundCap).
		WithFinanceCache(time.Minute).
		WithAccess(walletapi.Access{Admin: cfg.AdminServices, Totals: cfg.TotalsServices, Readers: walletapi.DefaultAccess().Readers}), log); err != nil {
		return err
	}

	// ── health ─────────────────────────────────────────────────────────────

	identity := servicev1.Identity{
		Name:     "wallet",
		Version:  version,
		Instance: cfg.Instance,
	}
	if err := identity.Validate(); err != nil {
		return err
	}
	health := newHealth(identity, st, conn)
	srv := &http.Server{
		Addr:              cfg.HealthAddr,
		Handler:           health,
		ReadHeaderTimeout: 5 * time.Second,
	}
	go func() {
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Error("health server", "err", err)
		}
	}()

	log.Info("walletd listening",
		"version", version,
		"instance", cfg.Instance,
		"nats", cfg.NATSURL,
		"health", cfg.HealthAddr,
		"v1_subjects", walletv1.Service)

	<-ctx.Done()
	log.Info("shutting down")

	shutdown, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	_ = srv.Shutdown(shutdown)
	return nil
}

// ── system accounts ────────────────────────────────────────────────────────

// ensureSystemAccounts opens the accounts the platform itself needs.
//
// They are created here rather than in a migration because their names come
// from configuration, and a migration cannot read it. Opening one that exists
// is not an error worth stopping for — it means the work was already done.
func ensureSystemAccounts(ctx context.Context, st *store.Store, log *slog.Logger) error {
	for _, a := range systemAccounts() {
		have, err := st.Account(ctx, a.ID)
		if err == nil {
			// An account opened by an older build keeps the flag it was
			// opened with. Say so loudly: the migration that tightens it
			// (0003) refuses to run while the account is overdrawn.
			if have.AllowNegative && !a.AllowNegative {
				log.Warn("system account may still go negative; apply migration 0003 once it is funded",
					"id", a.ID)
			}
			continue
		}
		if err := st.OpenAccount(ctx, a); err != nil {
			return fmt.Errorf("opening system account %q: %w", a.ID, err)
		}
		log.Info("opened system account", "id", a.ID, "asset", a.Asset)
	}
	return nil
}

// systemAccounts is the list ensureSystemAccounts opens. It is a function of
// nothing so a test can assert which of them may go negative.
//
// Negative-capable accounts represent money entering the platform, so each one
// must be matched by something outside this ledger:
//
//   - chain:ton is the blockchain; negative means "this much TON was deposited".
//   - issuanceAccount is where internal credit is minted.
//   - system:treasury:* pays the top-ups that do NOT come from the chain
//     (card, manual; creator). It is NOT bounded by anything in the wallet: it
//     mints TON/CREDIT for those. Automatic (and TON-method) top-ups now come
//     out of chain:ton instead, which creator reconciles against the real
//     deposit address; the treasury stays negative-capable only until card and
//     manual top-ups have a backing account of their own.
//
// system:ads is NOT in that list. It holds money advertisers paid in
// (campaign budgets, escrowed) and nothing else: a payout, a fee or a refund
// can only move what is there, and the ledger refuses the transaction that
// would take it below zero. ads checks the same bound before it reserves a
// reward, so the refusal is an exhausted budget, not a half-finished payout.
func systemAccounts() []ledger.Account {
	return []ledger.Account{
		{ID: "chain:ton", Owner: "platform", Asset: money.AssetTON,
			Type: ledger.TypeExternal, AllowNegative: true},
		{ID: issuanceAccount, Owner: "platform", Asset: money.AssetCredit,
			Type: ledger.TypeSystem, AllowNegative: true},
		{ID: "system:revenue", Owner: "platform", Asset: money.AssetTON,
			Type: ledger.TypeSystem},
		// The v1 revenue account (party system:revenue, asset TON): purchases
		// land here and so do withdrawal fees. Opened up front so the first
		// withdrawal does not depend on a purchase having created it.
		{ID: "system:revenue:TON", Owner: "platform", Asset: money.AssetTON,
			Type: ledger.TypeSystem},
		{ID: "system:revenue:CREDIT", Owner: "platform", Asset: money.AssetCredit,
			Type: ledger.TypeSystem},
		{ID: "system:treasury:CREDIT", Owner: "platform", Asset: money.AssetCredit,
			Type: ledger.TypeSystem, AllowNegative: true},
		{ID: "system:treasury:TON", Owner: "platform", Asset: money.AssetTON,
			Type: ledger.TypeSystem, AllowNegative: true},
		// The ads escrow: funded by advertisers, drained by payouts, fees and
		// refunds, never negative (G-32).
		{ID: "system:ads:CREDIT", Owner: "platform", Asset: money.AssetCredit,
			Type: ledger.TypeSystem},
		{ID: "system:ads:TON", Owner: "platform", Asset: money.AssetTON,
			Type: ledger.TypeSystem},
	}
}

// ── small adapters ─────────────────────────────────────────────────────────

// The store already satisfies policy.Ledger, so it is
// passed straight in. That the two interfaces — declared separately, by their
// own consumers — line up with one implementation is the point of declaring
// them at the consumer rather than exporting one big interface from the store.

// issuanceAccount is where internal credit is minted. Its balance, always
// negative or zero, is the total credit in circulation.
const issuanceAccount ledger.AccountID = "system:issuance:CREDIT"

type uuidIDs struct{}

func (uuidIDs) NewTxID() (ledger.TxID, error) {
	id, err := newUUID()
	return ledger.TxID(id), err
}

// natsRequester adapts the raw NATS connection to tonrate.Requester:
// baseprog answers plain JSON, not the platform error envelope, so this
// request bypasses natsx.Request's envelope decoding on purpose.
type natsRequester struct{ conn *natsx.Conn }

func (r natsRequester) Request(ctx context.Context, subject string, data []byte) ([]byte, error) {
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
	}
	signed, err := r.conn.SignDelivery(subject, data)
	if err != nil {
		return nil, err
	}
	msg, err := r.conn.Raw().RequestWithContext(ctx, subject, signed)
	if err != nil {
		return nil, err
	}
	// Fail closed: a forged rate reply moves money, so an unsigned reply is
	// refused even though baseprog is a separate project. Its currency
	// service must sign with a registered identity (LAW-SECCLOSE-01); until
	// then the quote fails and no price is guessed.
	_, body, err := r.conn.VerifyDelivery(ctx, "svc.v1.currency.symbol#reply", msg.Data)
	if err != nil {
		return nil, err
	}
	return body, nil
}

type systemClock struct{}

func (systemClock) Now() time.Time { return time.Now().UTC() }
