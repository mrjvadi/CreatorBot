package main

import (
	"context"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/nats-io/nats.go"

	adsv1 "github.com/mrjvadi/platform-contracts/ads/v1"
	agentv1 "github.com/mrjvadi/platform-contracts/agent/v1"
	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
	memberv1 "github.com/mrjvadi/platform-contracts/member/v1"
	sponsorv1 "github.com/mrjvadi/platform-contracts/sponsor/v1"
	walletv1 "github.com/mrjvadi/platform-contracts/wallet/v1"
	"github.com/mrjvadi/platform-sdk-go/natsx"
)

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

// authOptsFrom dials with the identity in an env file through the same code a
// service uses (natsx.AuthFromEnv), leaving nothing in this process's env.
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

// deniedToEveryBot is what no Telegram bot role may publish: money-moving
// subjects, and every admin / operator / internal subject.
func deniedToEveryBot() []string {
	return []string{
		// the wallet: general money movement and the operator's withdrawal desk
		walletv1.SubjTransfer, walletv1.SubjPay, walletv1.SubjHold, walletv1.SubjCapture, walletv1.SubjRelease,
		walletv1.SubjAdminWithdrawals, walletv1.SubjAdminWithdrawClaim, walletv1.SubjAdminWithdrawDecide, walletv1.SubjAdminWithdrawTotals,
		// creator's operator surface and its internal questions
		creatorv1.SubjAdminStats, creatorv1.SubjAdminInstances, creatorv1.SubjAdminPurchases, creatorv1.SubjAdminServers,
		creatorv1.SubjAdminTopups, creatorv1.SubjAdminTopupDecide, creatorv1.SubjAdminSlots, creatorv1.SubjAdminDeposits,
		creatorv1.SubjEdgeAllow, creatorv1.SubjEdgeRoute,
		// ads' operator surface and the product side
		adsv1.SubjCategories, adsv1.SubjSaveCategory, adsv1.SubjCampaigns, adsv1.SubjSaveCampaign, adsv1.SubjSettings,
		adsv1.SubjSaveSettings, adsv1.SubjSettlements, adsv1.SubjStats, adsv1.SubjSettleNow, adsv1.SubjReleaseSettlement,
		adsv1.SubjVoidSettlement, adsv1.SubjInstance, adsv1.SubjSetCategory, adsv1.SubjDecideCampaign,
		sponsorv1.SubjSlots, sponsorv1.SubjMembership,
		// the rest of the platform
		memberv1.SubjCheck, agentv1.SubjHeartbeat,
	}
}

// natsNegatives: each bot's NKey is refused on every subject above, and the
// refusal is the server's (a Permissions Violation naming the subject), not a
// timeout. A positive control per role proves the detector would see an
// allowed subject as allowed.
func (r *runner) natsNegatives(ctx context.Context) error {
	const sc = "nats"
	dir := os.Getenv("NATS_ENV_DIR")
	if dir == "" {
		return fmt.Errorf("NATS_ENV_DIR is not set")
	}
	roles := []struct {
		role    string
		allowed string // a subject the role really uses
	}{
		{"walletbot", walletv1.SubjBalance},
		{"creatorbot", creatorv1.SubjPurchases},
		{"adsbot", adsv1.SubjMyCampaigns},
	}
	for _, rl := range roles {
		rl := rl
		if err := r.check(sc, fmt.Sprintf("%s: refused on %d admin/money subjects, allowed on its own", rl.role, len(deniedToEveryBot())), func() error {
			auth, err := authOptsFrom(dir + "/" + rl.role + ".env")
			if err != nil {
				return fmt.Errorf("credentials: %w", err)
			}
			var mu sync.Mutex
			var seen []string
			onErr := func(_ *nats.Conn, _ *nats.Subscription, err error) {
				mu.Lock()
				seen = append(seen, err.Error())
				mu.Unlock()
			}
			nc, err := nats.Connect(r.natsURL, append([]nats.Option{nats.Name("devstack-e2ebots-" + rl.role), nats.ErrorHandler(onErr)}, auth...)...)
			if err != nil {
				return fmt.Errorf("connect: %w", err)
			}
			defer nc.Close()
			violated := func(subj string) bool {
				for end := time.Now().Add(3 * time.Second); time.Now().Before(end); time.Sleep(25 * time.Millisecond) {
					mu.Lock()
					for _, s := range seen {
						if strings.Contains(s, "Permissions Violation") && strings.Contains(s, `"`+subj+`"`) {
							mu.Unlock()
							return true
						}
					}
					mu.Unlock()
				}
				return false
			}
			// positive control first
			if err := nc.Publish(rl.allowed, []byte(`{}`)); err != nil {
				return err
			}
			_ = nc.Flush()
			if violated(rl.allowed) {
				return fmt.Errorf("the role's own subject %s was refused: the check is not trustworthy", rl.allowed)
			}
			var notRefused []string
			for _, subj := range deniedToEveryBot() {
				if err := nc.Publish(subj, []byte(`{}`)); err != nil {
					return err
				}
				_ = nc.Flush()
				if !violated(subj) {
					notRefused = append(notRefused, subj)
				}
				// and a request gets no answer either
				if _, err := nc.Request(subj, []byte(`{}`), 300*time.Millisecond); err == nil {
					notRefused = append(notRefused, subj+" (ANSWERED)")
				}
			}
			if len(notRefused) > 0 {
				return fmt.Errorf("%s was NOT refused on: %s", rl.role, strings.Join(notRefused, ", "))
			}
			return nil
		}); err != nil {
			return err
		}
	}
	return nil
}
