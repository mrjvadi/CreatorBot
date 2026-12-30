package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	moneyv1 "github.com/mrjvadi/platform-contracts/money/v1"

	"github.com/mrjvadi/creator/internal/api"
	"github.com/mrjvadi/creator/internal/payclient"
	"github.com/mrjvadi/creator/internal/store"
	"github.com/mrjvadi/creator/internal/tonwatch"
)

// tonConfig is the deposit watcher's environment. The watcher is off unless
// TON_DEPOSIT_ADDRESS is set.
type tonConfig struct {
	Address      tonwatch.Address
	Network      string // mainnet | testnet
	APIBase      string
	APIKey       string // secret; never logged
	PollEvery    time.Duration
	ConfirmAfter time.Duration

	// Reconciler: every 10 minutes by default; TON_RECONCILE_INTERVAL=0 turns
	// it off. The two tolerances are nanoton.
	ReconcileEvery time.Duration
	ReconcileBase  int64
	ReconcileFee   int64
}

func (c tonConfig) Enabled() bool { return c.APIBase != "" }

func loadTonConfig() (tonConfig, error) {
	raw := strings.TrimSpace(getenv("TON_DEPOSIT_ADDRESS"))
	if raw == "" {
		return tonConfig{}, nil
	}
	c := tonConfig{Network: strings.ToLower(envOr("TON_NETWORK", "mainnet")), APIKey: getenv("TON_API_KEY")}
	var err error
	if c.Address, err = tonwatch.ParseAddress(raw); err != nil {
		return tonConfig{}, fmt.Errorf("config: TON_DEPOSIT_ADDRESS: %w", err)
	}
	def := "https://toncenter.com/api/v3"
	switch c.Network {
	case "mainnet":
		if c.Address.Testnet {
			return tonConfig{}, fmt.Errorf("config: TON_DEPOSIT_ADDRESS is a testnet address but TON_NETWORK is mainnet")
		}
	case "testnet":
		def = "https://testnet.toncenter.com/api/v3"
		if c.Address.Friendly && !c.Address.Testnet {
			return tonConfig{}, fmt.Errorf("config: TON_DEPOSIT_ADDRESS is a mainnet address but TON_NETWORK is testnet")
		}
	default:
		return tonConfig{}, fmt.Errorf("config: TON_NETWORK must be mainnet or testnet")
	}
	c.APIBase = strings.TrimRight(envOr("TON_API_BASE", def), "/")
	if !strings.HasPrefix(c.APIBase, "https://") && !strings.HasPrefix(c.APIBase, "http://") {
		return tonConfig{}, fmt.Errorf("config: TON_API_BASE must be an http(s) URL")
	}
	// Without a key toncenter allows about one request per second; 15s is far
	// below that and a deposit is not time-critical.
	if c.PollEvery, err = envDur("TON_POLL_INTERVAL", 15*time.Second); err != nil {
		return tonConfig{}, err
	}
	if c.PollEvery < 2*time.Second {
		return tonConfig{}, fmt.Errorf("config: TON_POLL_INTERVAL must be at least 2s")
	}
	if c.ConfirmAfter, err = envDurZero("TON_CONFIRM_AFTER", 30*time.Second); err != nil {
		return tonConfig{}, err
	}
	if c.ReconcileEvery, err = envDurZero("TON_RECONCILE_INTERVAL", 10*time.Minute); err != nil {
		return tonConfig{}, err
	}
	if c.ReconcileEvery != 0 && c.ReconcileEvery < 2*time.Second {
		return tonConfig{}, fmt.Errorf("config: TON_RECONCILE_INTERVAL must be 0 (off) or at least 2s")
	}
	if c.ReconcileBase, err = envInt("TON_RECONCILE_BASE_TOLERANCE", 50_000_000); err != nil {
		return tonConfig{}, err
	}
	if c.ReconcileFee, err = envInt("TON_RECONCILE_FEE_PER_DEPOSIT", 10_000_000); err != nil {
		return tonConfig{}, err
	}
	return c, nil
}

// tonApprover adapts the API's approval to the watcher's interface.
type tonApprover struct{ svc *api.API }

func (a tonApprover) ApproveTopup(ctx context.Context, id int64, by, note string) (store.Topup, error) {
	t, err := a.svc.ApproveTopup(ctx, id, by, note)
	if errors.Is(err, api.ErrTopupDecided) {
		return t, tonwatch.ErrDecided
	}
	if errors.Is(err, api.ErrTopupRefused) {
		return t, tonwatch.ErrRefused
	}
	return t, err
}

// startTonWatcher runs the watcher in the background.
func startTonWatcher(ctx context.Context, c tonConfig, st *store.Store, svc *api.API, log *slog.Logger) error {
	w, err := tonwatch.New(tonwatch.Config{
		Account: c.Address, PollEvery: c.PollEvery, ConfirmAfter: c.ConfirmAfter,
	}, &tonwatch.Client{Base: c.APIBase, APIKey: c.APIKey, HTTP: &http.Client{Timeout: 20 * time.Second}},
		tonwatch.PGLedger{S: st}, tonApprover{svc}, func() time.Time { return time.Now().UTC() }, log)
	if err != nil {
		return err
	}
	log.Info("ton deposit watcher on", "network", c.Network, "api", c.APIBase, "account", c.Address.Raw(),
		"poll", c.PollEvery.String(), "confirm_after", c.ConfirmAfter.String(), "api_key", c.APIKey != "")
	go w.Run(ctx)
	return nil
}

// chainCredited reads -balance(chain:ton) from the wallet. creator may already
// ask svc.v1.wallet.balance; the party external:ton is the account chain:ton.
type chainCredited struct{ w *payclient.Client }

func (c chainCredited) ChainCredited(ctx context.Context) (int64, error) {
	r, err := c.w.Balance(ctx, api.DefaultChainParty)
	if err != nil {
		return 0, err
	}
	for _, a := range r.PerAsset {
		if a.Asset() == moneyv1.AssetTON {
			return -a.Minor(), nil
		}
	}
	return 0, fmt.Errorf("the wallet's answer has no TON balance")
}

// payouts reads the wallet's withdrawal totals for the reconciler.
type payouts struct{ w *payclient.Client }

func (p payouts) Payouts(ctx context.Context) (tonwatch.PayoutTotals, error) {
	t, err := p.w.WithdrawTotals(ctx)
	if err != nil {
		return tonwatch.PayoutTotals{}, err
	}
	return tonwatch.PayoutTotals{
		PendingPayout: t.PendingPayout.Minor(),
		SentCount:     t.SentCount,
		SentPayout:    t.SentPayout.Minor(),
	}, nil
}

// startTonReconciler runs the reconciler next to the watcher. It shares
// nothing with it but the database: a reconcile that fails or hangs cannot
// hold the watcher up.
func startTonReconciler(ctx context.Context, c tonConfig, st *store.Store, w *payclient.Client, log *slog.Logger) error {
	if c.ReconcileEvery == 0 {
		log.Info("ton reconciler off (TON_RECONCILE_INTERVAL=0)")
		return nil
	}
	rec, err := tonwatch.NewReconciler(tonwatch.ReconcileConfig{
		Account: c.Address, Every: c.ReconcileEvery, BaseTolerance: c.ReconcileBase, FeePerDeposit: c.ReconcileFee,
	}, &tonwatch.Client{Base: c.APIBase, APIKey: c.APIKey, HTTP: &http.Client{Timeout: 20 * time.Second}},
		chainCredited{w}, st, func() time.Time { return time.Now().UTC() }, log)
	if err != nil {
		return err
	}
	rec.WithPayouts(payouts{w})
	log.Info("ton reconciler on", "every", c.ReconcileEvery.String(), "base_tolerance", c.ReconcileBase, "fee_per_deposit", c.ReconcileFee)
	go rec.Run(ctx)
	return nil
}
