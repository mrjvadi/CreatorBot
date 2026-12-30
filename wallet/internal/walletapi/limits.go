package walletapi

import (
	"fmt"
	"strings"
	"time"

	walletv1 "github.com/mrjvadi/platform-contracts/wallet/v1"
)

// ServiceWalletBot is the only service id that may use the user-facing
// subjects (P2P, withdraw request, withdraw cancel). The Telegram bot is the
// most exposed service on the platform, so it gets exactly these and nothing
// of the general money subjects.
const ServiceWalletBot = "walletbot"

// botServices are the services that are bots. They are refused outright on the
// general money subjects (transfer, pay, hold, capture, release), whatever the
// debit policy says: a policy typo must not hand a bot the treasury. Their own
// subjects are separate (P2P, withdrawals), and NATS permissions (platform-nats
// roles) keep them off the rest as well; this is the wallet's own second lock.
var botServices = map[string]bool{
	ServiceWalletBot: true,
	"creatorbot":     true,
	"adsbot":         true,
}

// reservedServiceID is the namespace of the holds walletd itself owns
// (store.HoldIDPrefix is "walletd:withdraw:"). No caller may be called this.
const reservedServiceID = "walletd"

// Nano is one TON in nanoton.
const nano = 1_000_000_000

// Limits are the numbers that bound what a compromised bot could do.
type Limits struct {
	// P2PDailyCap is the most one sender may send in one UTC day, in nanoton.
	P2PDailyCap int64
	// P2PMaxPerTransfer is the most in a single transfer.
	P2PMaxPerTransfer int64
	// WithdrawMin is the smallest withdrawal request.
	WithdrawMin int64
	// WithdrawFee is the fixed fee kept from each withdrawal; the user
	// receives the amount minus it.
	WithdrawFee int64
	// WithdrawMaxPending is how many pending requests a user may have.
	WithdrawMaxPending int
}

// DefaultLimits are the owner's defaults: 5 TON a day, 2 TON per transfer,
// withdrawals from 1 TON with a 0.05 TON fee, one pending request at a time.
func DefaultLimits() Limits {
	return Limits{
		P2PDailyCap:        5 * nano,
		P2PMaxPerTransfer:  2 * nano,
		WithdrawMin:        1 * nano,
		WithdrawFee:        nano / 20,
		WithdrawMaxPending: 1,
	}
}

// Validate refuses a configuration that could not work or would be unsafe.
func (l Limits) Validate() error {
	switch {
	case l.P2PDailyCap <= 0:
		return fmt.Errorf("limits: P2P_DAILY_CAP_MINOR must be positive")
	case l.P2PMaxPerTransfer <= 0:
		return fmt.Errorf("limits: P2P_MAX_PER_TRANSFER_MINOR must be positive")
	case l.P2PMaxPerTransfer > l.P2PDailyCap:
		return fmt.Errorf("limits: P2P_MAX_PER_TRANSFER_MINOR (%d) is above the daily cap (%d), so a transfer could be allowed that the cap always refuses",
			l.P2PMaxPerTransfer, l.P2PDailyCap)
	case l.WithdrawFee < 0:
		return fmt.Errorf("limits: WITHDRAW_FEE_MINOR must not be negative")
	case l.WithdrawMin <= l.WithdrawFee:
		return fmt.Errorf("limits: WITHDRAW_MIN_MINOR (%d) must exceed WITHDRAW_FEE_MINOR (%d), or the user would receive nothing",
			l.WithdrawMin, l.WithdrawFee)
	case l.WithdrawMaxPending <= 0:
		return fmt.Errorf("limits: WITHDRAW_MAX_PENDING must be at least 1")
	}
	return nil
}

// Access says which services may call the operator and read-only subjects.
type Access struct {
	// Admin may list every withdrawal and decide on them. Default: panel.
	Admin []string
	// Totals may read the aggregate payout figures. Default: panel, creator
	// (creator's reconciler needs them).
	Totals []string
	// Readers may read one user's statement and withdrawals. Default:
	// walletbot, panel.
	Readers []string
}

// DefaultAccess is the built-in service lists.
func DefaultAccess() Access {
	return Access{
		Admin:   []string{"panel"},
		Totals:  []string{"panel", "creator"},
		Readers: []string{ServiceWalletBot, "panel"},
	}
}

func in(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// WithLimits replaces the limits. An invalid set is a startup error in walletd;
// here it is a panic-free no-op guard: callers validate first.
func (a *API) WithLimits(l Limits) *API { a.limits = l; return a }

// WithRefundCap sets the most one transaction can ever be refunded, in
// nanoton. Zero, the default, turns refunds off.
func (a *API) WithRefundCap(minor int64) *API { a.refundCap = minor; return a }

// WithFinanceCache keeps the finance pages' sums for ttl. Without it every
// request reads the ledger.
func (a *API) WithFinanceCache(ttl time.Duration) *API {
	a.totalsCache.ttl, a.checksCache.ttl, a.ledgerCache.ttl = ttl, ttl, ttl
	return a
}

// WithAccess replaces the service lists.
func (a *API) WithAccess(x Access) *API { a.access = x; return a }

// WithRevenueAccount sets where a withdrawal fee is posted.
func (a *API) WithRevenueAccount(id string) *API {
	if strings.TrimSpace(id) != "" {
		a.revenue = ledgerAccount(id)
	}
	return a
}

// ReasonServiceNotAllowed marks a refusal because the calling service may not
// use this subject. Same value as walletv1.ReasonServiceNotAllowed.
const ReasonServiceNotAllowed = walletv1.ReasonServiceNotAllowed

// guardGeneral is the check the general money subjects (transfer, pay, hold,
// capture, release) run after authentication.
//
// Two things. A bot service is refused outright. And a service id that is
// "walletd" or contains a colon is refused, because the wallet scopes a
// caller's keys and hold ids as "<service id>:<key>": a caller named "walletd"
// with the hold id "withdraw:7", or one named "walletd:withdraw" with the id
// "7", would otherwise name the hold that reserves withdrawal 7 and capture
// someone's withdrawal to itself.
func (a *API) guardGeneral(c walletv1.Caller) error {
	if botServices[c.ServiceID] {
		return because(CodePermissionDenied, ReasonServiceNotAllowed,
			"service %q may not use the general money subjects", c.ServiceID)
	}
	if strings.Contains(c.ServiceID, ":") || c.ServiceID == reservedServiceID {
		return because(CodeInvalidArgument, "", "service_id %q is reserved or contains ':'", c.ServiceID)
	}
	return nil
}

// requireService refuses a caller that is not on the list. It runs after
// authentication, so an unauthenticated caller learns nothing about the lists.
func requireService(c walletv1.Caller, allowed ...string) error {
	if in(allowed, c.ServiceID) {
		return nil
	}
	return because(CodePermissionDenied, ReasonServiceNotAllowed,
		"service %q may not use this subject", c.ServiceID)
}
