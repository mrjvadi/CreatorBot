package hub

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	walletv1 "github.com/mrjvadi/platform-contracts/wallet/v1"

	"github.com/mrjvadi/panel/internal/console"
)

// The operator's withdrawals (wallet WITHDRAW.md). The order of the flow is the
// safety mechanism: claim ("start payout") -> the operator sends TON by hand ->
// decide(approve, tx_hash). Everything here is behind the same admin guard as
// the other /api/admin routes.
//
// Who acted comes from the session, never from the body, and the idempotency
// key is derived here from (action, withdrawal id, operator): one operator
// intent has one key, so a double click or a retry after a timeout replays on
// the wallet instead of conflicting.

var withdrawStatuses = map[string]bool{
	walletv1.WithdrawPending: true, walletv1.WithdrawProcessing: true, walletv1.WithdrawSent: true,
	walletv1.WithdrawRejected: true, walletv1.WithdrawCancelled: true,
}

// countScan is the page used to count rejected / cancelled requests, which
// the wallet's totals do not include. More than this shows as "N+".
const countScan = walletv1.StatementMaxLimit

func (h *Hub) withdrawals(w http.ResponseWriter, f func(console.WithdrawalAdmin) (any, error)) {
	wa, ok := h.cfg.Console.(console.WithdrawalAdmin)
	if !ok {
		fail(w, http.StatusNotImplemented, "withdrawals are not available")
		return
	}
	h.answer(w, func() (any, error) { return f(wa) })
}

// operator is the name written to the wallet's audit trail: the session's
// Telegram id in the platform's spelling.
func operator(id int64) string { return console.User(id) }

// wdKey is the stable idempotency key of one operator intent.
func wdKey(action string, wid, op int64) string {
	return fmt.Sprintf("panel:wd:%s:%d:%d", action, wid, op)
}

func (h *Hub) adminWithdrawals(w http.ResponseWriter, r *http.Request, _ int64) {
	st := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("status")))
	if st == "all" {
		st = ""
	}
	if st != "" && !withdrawStatuses[st] {
		fail(w, http.StatusBadRequest, "unknown status")
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 || limit > walletv1.StatementMaxLimit {
		limit = 50
	}
	before, _ := strconv.ParseInt(r.URL.Query().Get("before"), 10, 64)
	if before < 0 {
		before = 0
	}
	h.withdrawals(w, func(wa console.WithdrawalAdmin) (any, error) {
		l, err := wa.AdminWithdrawals(r.Context(), st, limit, before)
		if err != nil {
			return nil, err
		}
		if l.Items == nil {
			l.Items = []walletv1.Withdrawal{}
		}
		return l, nil
	})
}

func (h *Hub) adminWithdrawTotals(w http.ResponseWriter, r *http.Request, _ int64) {
	h.withdrawals(w, func(wa console.WithdrawalAdmin) (any, error) { return wa.AdminWithdrawTotals(r.Context()) })
}

// withdrawCounts feeds the tabs: pending / processing / sent from the wallet's
// totals, rejected / cancelled from one capped page each.
type withdrawCounts struct {
	Pending       int64 `json:"pending"`
	Processing    int64 `json:"processing"`
	Sent          int64 `json:"sent"`
	Rejected      int   `json:"rejected"`
	RejectedMore  bool  `json:"rejected_more"`
	Cancelled     int   `json:"cancelled"`
	CancelledMore bool  `json:"cancelled_more"`
}

func (h *Hub) adminWithdrawCounts(w http.ResponseWriter, r *http.Request, _ int64) {
	h.withdrawals(w, func(wa console.WithdrawalAdmin) (any, error) {
		t, err := wa.AdminWithdrawTotals(r.Context())
		if err != nil {
			return nil, err
		}
		c := withdrawCounts{Pending: t.PendingCount - t.ProcessingCount, Processing: t.ProcessingCount, Sent: t.SentCount}
		rej, err := wa.AdminWithdrawals(r.Context(), walletv1.WithdrawRejected, countScan, 0)
		if err != nil {
			return nil, err
		}
		c.Rejected, c.RejectedMore = len(rej.Items), rej.NextBefore != 0
		can, err := wa.AdminWithdrawals(r.Context(), walletv1.WithdrawCancelled, countScan, 0)
		if err != nil {
			return nil, err
		}
		c.Cancelled, c.CancelledMore = len(can.Items), can.NextBefore != 0
		return c, nil
	})
}

func withdrawID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		fail(w, http.StatusBadRequest, "bad id")
		return 0, false
	}
	return id, true
}

func (h *Hub) adminWithdrawClaim(w http.ResponseWriter, r *http.Request, op int64) {
	wid, ok := withdrawID(w, r)
	if !ok {
		return
	}
	h.withdrawals(w, func(wa console.WithdrawalAdmin) (any, error) {
		return wa.AdminWithdrawClaim(r.Context(), wdKey("claim", wid, op), wid, operator(op))
	})
}

// validTxHash is the wallet's own rule (internal/walletapi/withdraw.go):
// 1..MaxTxHashChars of base64 / base64url / hex characters, nothing else.
func validTxHash(s string) bool {
	if s == "" || len(s) > walletv1.MaxTxHashChars {
		return false
	}
	for _, c := range s {
		switch {
		case c >= '0' && c <= '9', c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c == '+', c == '/', c == '=', c == '-', c == '_':
		default:
			return false
		}
	}
	return true
}

func (h *Hub) adminWithdrawDecide(w http.ResponseWriter, r *http.Request, op int64) {
	wid, ok := withdrawID(w, r)
	if !ok {
		return
	}
	var body struct {
		Decision string `json:"decision"`
		TxHash   string `json:"tx_hash"`
		Reason   string `json:"reason"`
	}
	if !decode(w, r, &body) {
		return
	}
	d := console.WithdrawDecision{ID: wid, Decision: body.Decision, By: operator(op)}
	switch body.Decision {
	case walletv1.DecisionApprove:
		d.TxHash = strings.TrimSpace(body.TxHash)
		if !validTxHash(d.TxHash) {
			failWith(w, http.StatusBadRequest, "That is not a usable transaction hash", "invalid_argument", walletv1.ReasonBadTxHash)
			return
		}
	case walletv1.DecisionReject:
		d.Reason = strings.TrimSpace(body.Reason)
		if d.Reason == "" || utf8.RuneCountInString(d.Reason) > walletv1.MaxReasonChars {
			failWith(w, http.StatusBadRequest, "A reason is required (up to 500 characters)", "invalid_argument", "bad_reason")
			return
		}
	default:
		fail(w, http.StatusBadRequest, "decision must be approve or reject")
		return
	}
	d.Key = wdKey(body.Decision, wid, op)
	h.withdrawals(w, func(wa console.WithdrawalAdmin) (any, error) { return wa.AdminWithdrawDecide(r.Context(), d) })
}

// adminUserStatement is the operator's check on a requester: card and manual
// top-ups mint balance, so the statement is the only way to see where a large
// balance came from.
func (h *Hub) adminUserStatement(w http.ResponseWriter, r *http.Request, _ int64) {
	tg, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || tg <= 0 {
		fail(w, http.StatusBadRequest, "bad id")
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 || limit > 50 {
		limit = 10
	}
	h.withdrawals(w, func(wa console.WithdrawalAdmin) (any, error) {
		s, err := wa.UserStatement(r.Context(), tg, limit)
		if err != nil {
			return nil, err
		}
		if s.Entries == nil {
			s.Entries = []walletv1.StatementEntry{}
		}
		return s, nil
	})
}
