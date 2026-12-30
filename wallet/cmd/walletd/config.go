package main

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/mrjvadi/wallet/internal/walletapi"
)

// config is everything walletd reads from the environment.
//
// Each service reads its own configuration; there is no shared mega-config and
// no struct in a platform package that has to know about this service's
// variables (G-60).
type config struct {
	// PostgresDSN is the wallet's own database. No other service connects to
	// it, and this service connects to no other database (G-20).
	PostgresDSN string

	NATSURL string

	// ServiceHMACSecret is the master secret every trusted service derives its
	// key from. Without it the service refuses every money request — see
	// internal/auth for why that is the only safe default.
	ServiceHMACSecret string

	// TrustedServices optionally narrows who may call, beyond holding a valid
	// key. Empty means any holder of the master secret, which is the default
	// because a hard-coded list is what caused a real outage in botpay when
	// someone forgot to add a new service to it.
	TrustedServices []string

	// RevenueAccount is where payments land. It is a holding account, not a
	// split: dividing revenue is revenue-service's job (CB-04).
	RevenueAccount string

	HealthAddr string

	// DebitPolicy is "service=rule,rule;service=rule": whose money each
	// service may take (see auth.DebitPolicy). Empty means the built-in
	// defaults, not "everything".
	DebitPolicy string

	// Limits bound what a compromised bot could do (P2P_*) and set the
	// withdrawal terms (WITHDRAW_*). All amounts are nanoton.
	Limits walletapi.Limits

	// AdminServices may list and decide withdrawals (ADMIN_SERVICES, default
	// "panel"); TotalsServices may read the payout totals (TOTALS_SERVICES,
	// default "panel,creator").
	AdminServices  []string
	TotalsServices []string

	// RefundCap is the most one transaction can ever be refunded, in nanoton
	// (REFUND_CAP_MINOR). Unset or 0: nobody can refund.
	RefundCap int64

	// Instance distinguishes this replica in logs and health replies. Every
	// service runs horizontally scaled, so a reply without it is ambiguous.
	Instance string
}

func loadConfig() (config, error) {
	c := config{
		PostgresDSN:       os.Getenv("POSTGRES_DSN"),
		NATSURL:           envOr("NATS_URL", "nats://127.0.0.1:4222"),
		ServiceHMACSecret: os.Getenv("SERVICE_HMAC_SECRET"),
		RevenueAccount:    envOr("REVENUE_ACCOUNT", "system:revenue"),
		HealthAddr:        envOr("HEALTH_ADDR", ":8087"),
		Instance:          os.Getenv("INSTANCE_ID"),
		DebitPolicy:       os.Getenv("DEBIT_POLICY"),
	}

	var err error
	if c.Limits, err = loadLimits(); err != nil {
		return config{}, err
	}
	access := walletapi.DefaultAccess()
	c.AdminServices = envList("ADMIN_SERVICES", access.Admin)
	c.TotalsServices = envList("TOTALS_SERVICES", access.Totals)
	if v := strings.TrimSpace(os.Getenv("REFUND_CAP_MINOR")); v != "" {
		if c.RefundCap, err = strconv.ParseInt(v, 10, 64); err != nil || c.RefundCap < 0 {
			return config{}, fmt.Errorf("config: REFUND_CAP_MINOR=%q is not a whole number of nanoton", v)
		}
	}

	if trusted := os.Getenv("TRUSTED_SERVICES"); trusted != "" {
		for _, s := range strings.Split(trusted, ",") {
			if s = strings.TrimSpace(s); s != "" {
				c.TrustedServices = append(c.TrustedServices, s)
			}
		}
	}

	// A missing database is fatal: there is nothing this service can do
	// without its ledger. A missing HMAC secret is not, because a process that
	// starts and visibly refuses everything is easier to diagnose than one
	// that crash-loops, and it cannot do any harm in that state.
	if c.PostgresDSN == "" {
		return config{}, fmt.Errorf("config: POSTGRES_DSN is required")
	}

	if c.Instance == "" {
		suffix, err := randomSuffix()
		if err != nil {
			return config{}, err
		}
		c.Instance = "wallet-" + suffix
	}
	return c, nil
}

// loadLimits reads the P2P and withdrawal settings. An unparsable or unsafe
// value stops the wallet starting: a typo in a money limit must not quietly
// fall back to something else.
func loadLimits() (walletapi.Limits, error) {
	l := walletapi.DefaultLimits()
	for _, f := range []struct {
		env string
		dst *int64
	}{
		{"P2P_DAILY_CAP_MINOR", &l.P2PDailyCap},
		{"P2P_MAX_PER_TRANSFER_MINOR", &l.P2PMaxPerTransfer},
		{"WITHDRAW_MIN_MINOR", &l.WithdrawMin},
		{"WITHDRAW_FEE_MINOR", &l.WithdrawFee},
	} {
		if v := os.Getenv(f.env); v != "" {
			n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
			if err != nil {
				return walletapi.Limits{}, fmt.Errorf("config: %s=%q is not an integer count of nanoton", f.env, v)
			}
			*f.dst = n
		}
	}
	if v := os.Getenv("WITHDRAW_MAX_PENDING"); v != "" {
		n, err := strconv.Atoi(strings.TrimSpace(v))
		if err != nil {
			return walletapi.Limits{}, fmt.Errorf("config: WITHDRAW_MAX_PENDING=%q is not an integer", v)
		}
		l.WithdrawMaxPending = n
	}
	if err := l.Validate(); err != nil {
		return walletapi.Limits{}, fmt.Errorf("config: %w", err)
	}
	return l, nil
}

// envList reads a comma separated list, or returns the fallback when unset.
func envList(key string, fallback []string) []string {
	v := os.Getenv(key)
	if v == "" {
		return fallback
	}
	var out []string
	for _, s := range strings.Split(v, ",") {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func randomSuffix() (string, error) {
	var b [4]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("config: generate instance id: %w", err)
	}
	return hex.EncodeToString(b[:]), nil
}

// newUUID returns a random version-4 UUID.
//
// Written here rather than pulled in as a dependency: the ledger's transaction
// ids need to be uuids because the column is one, and sixteen random bytes with
// two fields set is the whole specification.
func newUUID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("generate uuid: %w", err)
	}
	b[6] = (b[6] & 0x0f) | 0x40 // version 4
	b[8] = (b[8] & 0x3f) | 0x80 // variant 10
	h := hex.EncodeToString(b[:])
	return fmt.Sprintf("%s-%s-%s-%s-%s", h[0:8], h[8:12], h[12:16], h[16:20], h[20:32]), nil
}
