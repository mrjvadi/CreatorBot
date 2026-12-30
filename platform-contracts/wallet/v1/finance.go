package walletv1

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	moneyv1 "github.com/mrjvadi/platform-contracts/money/v1"
)

// The operator's read-only view of the ledger. Every total is computed by the
// wallet; a caller never adds amounts up itself. Only the services in the
// wallet's admin list (default "panel") may ask.
const (
	// SubjAdminFinanceOverview — query. Balances now and movements of a period.
	// producer: panel · consumer: wallet · timeout: 5s · retry: safe (read only)
	SubjAdminFinanceOverview = "svc.v1.wallet.admin.finance.overview"
	// SubjAdminLedger — query. Ledger transactions, filtered, newest first.
	// producer: panel · consumer: wallet · timeout: 5s · retry: safe (read only)
	SubjAdminLedger = "svc.v1.wallet.admin.ledger"
	// SubjAdminLedgerTx — query. One transaction with all of its sides.
	// producer: panel · consumer: wallet · timeout: 3s · retry: safe (read only)
	SubjAdminLedgerTx = "svc.v1.wallet.admin.ledger.tx"
	// SubjAdminRefund — command. Pays back to the payer money the platform
	// received, as a new transaction. Off unless the wallet has a refund cap.
	// producer: panel · consumer: wallet · timeout: 5s · retry: same Key only
	SubjAdminRefund = "svc.v1.wallet.admin.refund"
)

// LedgerMaxLimit is the largest ledger page.
const LedgerMaxLimit = 200

// FinanceOverviewRequest asks for the overview of [From, To). A zero From means
// since the beginning, a zero To means until now.
type FinanceOverviewRequest struct {
	Caller Caller    `json:"caller"`
	From   time.Time `json:"from,omitzero"`
	To     time.Time `json:"to,omitzero"`
}

// Validate checks the request.
func (r FinanceOverviewRequest) Validate() error {
	if err := r.Caller.Validate(); err != nil {
		return err
	}
	return validRange(r.From, r.To)
}

// FinanceOverview is TON only. Balances are as of At; flows and revenue are of
// the requested period.
type FinanceOverview struct {
	At time.Time `json:"at"`

	UserBalances moneyv1.Amount `json:"user_balances"` // spendable, all users
	Held         moneyv1.Amount `json:"held"`          // reserved by open holds

	Deposited    moneyv1.Amount `json:"deposited"`     // credited from the chain
	ManualCredit moneyv1.Amount `json:"manual_credit"` // issued from the treasury (card, manual)
	Withdrawn    moneyv1.Amount `json:"withdrawn"`     // sent out of the platform

	Revenue      moneyv1.Amount `json:"revenue"`
	RevenueSales moneyv1.Amount `json:"revenue_sales"`
	RevenueAds   moneyv1.Amount `json:"revenue_ads"`
	RevenueFees  moneyv1.Amount `json:"revenue_fees"`
	RevenueOther moneyv1.Amount `json:"revenue_other"`
	// RevenueRefunds is what refunds took back, zero or negative; Revenue is
	// net of it.
	RevenueRefunds moneyv1.Amount `json:"revenue_refunds"`

	PendingWithdrawals      int64          `json:"pending_withdrawals"`
	PendingWithdrawalAmount moneyv1.Amount `json:"pending_withdrawal_amount"` // payouts, fee excluded

	// The ledger's own checks: accounts whose balance does not match their
	// entries, and assets whose entries do not sum to zero. Both are 0 in a
	// healthy ledger.
	DriftedAccounts  int `json:"drifted_accounts"`
	UnbalancedAssets int `json:"unbalanced_assets"`
}

// LedgerRequest asks for a page of transactions. Every filter is optional.
type LedgerRequest struct {
	Caller     Caller    `json:"caller"`
	Reason     string    `json:"reason,omitempty"`
	TelegramID int64     `json:"telegram_id,omitempty"`
	From       time.Time `json:"from,omitzero"`
	To         time.Time `json:"to,omitzero"`
	MinMinor   int64     `json:"min_minor,omitempty"`
	MaxMinor   int64     `json:"max_minor,omitempty"`
	// Before is the cursor of the previous page (LedgerReply.NextBefore).
	Before int64 `json:"before,omitempty"`
	Limit  int   `json:"limit,omitempty"`
}

// Validate checks the request.
func (r LedgerRequest) Validate() error {
	if err := r.Caller.Validate(); err != nil {
		return err
	}
	switch {
	case r.Limit < 0 || r.Limit > LedgerMaxLimit:
		return fmt.Errorf("walletv1: limit must be between 0 and %d", LedgerMaxLimit)
	case r.Before < 0 || r.TelegramID < 0 || r.MinMinor < 0 || r.MaxMinor < 0:
		return fmt.Errorf("walletv1: filters must not be negative")
	case r.MaxMinor > 0 && r.MinMinor > r.MaxMinor:
		return fmt.Errorf("walletv1: min is above max")
	}
	return validRange(r.From, r.To)
}

func validRange(from, to time.Time) error {
	if !from.IsZero() && !to.IsZero() && !from.Before(to) {
		return fmt.Errorf("walletv1: from must be before to")
	}
	return nil
}

// LedgerRow is one transaction. Amount is what moved (the sum of the credited
// sides); From and To are account ids.
type LedgerRow struct {
	TransactionID string         `json:"transaction_id"`
	Seq           int64          `json:"seq"`
	Reason        string         `json:"reason"`
	At            time.Time      `json:"at"`
	Amount        moneyv1.Amount `json:"amount"`
	From          []string       `json:"from"`
	To            []string       `json:"to"`
}

// LedgerReply is a page. Count and Sum cover every transaction matching the
// filter, not only the page. Reasons lists every reason the ledger holds, for
// the filter.
type LedgerReply struct {
	Items      []LedgerRow    `json:"items"`
	NextBefore int64          `json:"next_before,omitempty"`
	Count      int64          `json:"count"`
	Sum        moneyv1.Amount `json:"sum"`
	Reasons    []string       `json:"reasons"`
}

// LedgerTxRequest asks for one transaction.
type LedgerTxRequest struct {
	Caller        Caller `json:"caller"`
	TransactionID string `json:"transaction_id"`
}

// Validate checks the request.
func (r LedgerTxRequest) Validate() error {
	if err := r.Caller.Validate(); err != nil {
		return err
	}
	if r.TransactionID == "" || len(r.TransactionID) > 64 {
		return fmt.Errorf("walletv1: transaction_id is required")
	}
	return nil
}

// LedgerSide is one entry of a transaction.
type LedgerSide struct {
	Seq          int64          `json:"seq"`
	Account      string         `json:"account"`
	Type         string         `json:"type"` // user, hold, system, external
	Amount       moneyv1.Amount `json:"amount"`
	BalanceAfter moneyv1.Amount `json:"balance_after"`
}

// LedgerTx is a transaction with both sides and its reference (the idempotency
// key, which names what was paid for).
type LedgerTx struct {
	TransactionID string       `json:"transaction_id"`
	Reason        string       `json:"reason"`
	Reference     string       `json:"reference"`
	At            time.Time    `json:"at"`
	Sides         []LedgerSide `json:"sides"`
	// Refund says what can still be paid back; nil from a wallet without
	// refunds.
	Refund *RefundState `json:"refund,omitempty"`
}

// RefundState is what a transaction can still give back. Available is what a
// refund may ask for now: zero when refunds are off (Cap is zero), when the
// transaction is not money a user paid the platform, or when all is refunded.
type RefundState struct {
	Refundable bool           `json:"refundable"`
	Cap        moneyv1.Amount `json:"cap"` // the most one transaction can ever give back
	Received   moneyv1.Amount `json:"received"`
	Refunded   moneyv1.Amount `json:"refunded"`
	Available  moneyv1.Amount `json:"available"`
	Items      []Refund       `json:"items"`
}

// Refund is one refund that was made.
type Refund struct {
	TransactionID string         `json:"transaction_id"`
	Amount        moneyv1.Amount `json:"amount"`
	Actor         string         `json:"actor"`
	Reason        string         `json:"reason"`
	At            time.Time      `json:"at"`
}

// RefundReason is the longest reason accepted, in characters.
const RefundReasonMax = 500

// RefundRequest pays Minor nanoton of TransactionID back to whoever paid it.
// Key is made once per press of the button: sending it again returns the first
// result and moves nothing.
type RefundRequest struct {
	Caller        Caller `json:"caller"`
	TransactionID string `json:"transaction_id"`
	Minor         int64  `json:"minor"`
	Key           string `json:"key"`
	Actor         string `json:"actor"`
	Reason        string `json:"reason"`
}

// Validate checks the request.
func (r RefundRequest) Validate() error {
	if err := r.Caller.Validate(); err != nil {
		return err
	}
	switch {
	case r.TransactionID == "" || len(r.TransactionID) > 64:
		return fmt.Errorf("walletv1: transaction_id is required")
	case r.Minor <= 0:
		return fmt.Errorf("walletv1: the amount must be positive")
	case len(r.Key) < 8 || len(r.Key) > 128:
		return fmt.Errorf("walletv1: a key of 8 to 128 bytes is required")
	case !strings.HasPrefix(r.Actor, "user:"):
		return fmt.Errorf("walletv1: an actor is required")
	case strings.TrimSpace(r.Reason) == "" || utf8.RuneCountInString(r.Reason) > RefundReasonMax:
		return fmt.Errorf("walletv1: a reason of 1 to %d characters is required", RefundReasonMax)
	}
	return nil
}

// RefundReply is the refund that exists for the key.
type RefundReply struct {
	Refund   Refund `json:"refund"`
	Replayed bool   `json:"replayed,omitempty"`
}

// The reasons a refund is refused with.
const (
	ReasonRefundsOff    = "refunds_off"
	ReasonNotRefundable = "not_refundable"
	ReasonOverRefund    = "over_refund"
	ReasonOverRefundCap = "over_refund_cap"
)
