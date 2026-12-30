package hub

import (
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/mrjvadi/panel/internal/console"
	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
)

// The operator's lists take ?q=&status=&limit=&offset= (and ?pending=1 on
// top-ups). Everything is clamped here so a typo or a hostile URL cannot ask
// creator for an unbounded page or an unknown state.

const (
	maxQueryRunes = 100
	maxOffset     = 1_000_000
	topupScan     = 200 // rows per fetch while filtering top-ups by decision
	topupScanMax  = 5   // fetches: at most 1000 decided top-ups are searched
)

var (
	healthWords = map[string]bool{"healthy": true, "starting": true, "unhealthy": true, "unknown": true, "stopped": true}
	purchaseSts = map[string]bool{"requested": true, "held": true, "provisioning": true, "completed": true, "refused": true, "failed": true}
)

// adminQuery reads and validates the list parameters. ok is false when it has
// already answered 400.
func adminQuery(w http.ResponseWriter, r *http.Request, allowed map[string]bool) (q console.AdminQuery, ok bool) {
	q.Limit, q.Offset = page(r)
	if q.Offset > maxOffset {
		q.Offset = maxOffset
	}
	qs := strings.TrimSpace(r.URL.Query().Get("q"))
	if utf8.RuneCountInString(qs) > maxQueryRunes {
		qs = string([]rune(qs)[:maxQueryRunes])
	}
	q.Query = qs
	st := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("status")))
	if st != "" && st != "all" {
		if allowed != nil && !allowed[st] {
			fail(w, http.StatusBadRequest, "unknown status")
			return q, false
		}
		q.Status = st
	}
	return q, true
}

func (h *Hub) adminInstances(w http.ResponseWriter, r *http.Request, _ int64) {
	q, ok := adminQuery(w, r, healthWords)
	if !ok {
		return
	}
	q.Server = strings.TrimSpace(r.URL.Query().Get("server"))
	if len(q.Server) > 160 {
		fail(w, http.StatusBadRequest, "invalid server")
		return
	}
	h.answer(w, func() (any, error) {
		if l, can := h.cfg.Console.(console.AdminLister); can {
			return l.AdminInstancesQ(r.Context(), q)
		}
		return h.cfg.Console.AdminInstances(r.Context(), q.Limit, q.Offset)
	})
}

func (h *Hub) adminPurchases(w http.ResponseWriter, r *http.Request, _ int64) {
	q, ok := adminQuery(w, r, purchaseSts)
	if !ok {
		return
	}
	h.answer(w, func() (any, error) {
		if l, can := h.cfg.Console.(console.AdminLister); can {
			return l.AdminPurchasesQ(r.Context(), q)
		}
		return h.cfg.Console.AdminPurchases(r.Context(), q.Limit, q.Offset)
	})
}

// adminTopups: status is pending | approved | rejected | all. Creator filters
// only pending natively, so approved/rejected are cut from the decided list
// here (bounded scan), with Total the size of that cut.
func (h *Hub) adminTopups(w http.ResponseWriter, r *http.Request, _ int64) {
	q, ok := adminQuery(w, r, map[string]bool{"pending": true, "approved": true, "rejected": true})
	if !ok {
		return
	}
	// Older callers send ?pending=1.
	if q.Status == "" && r.URL.Query().Get("pending") == "1" {
		q.Status = "pending"
	}
	l, can := h.cfg.Console.(console.AdminLister)
	h.answer(w, func() (any, error) {
		ctx := r.Context()
		if !can {
			return h.cfg.Console.AdminTopups(ctx, q.Status == "pending")
		}
		if q.Status == "" || q.Status == "pending" {
			q.PendingOnly = q.Status == "pending"
			return l.AdminTopupsQ(ctx, q)
		}
		// approved / rejected
		var kept []creatorv1.Topup
		for i := 0; i < topupScanMax; i++ {
			got, err := l.AdminTopupsQ(ctx, console.AdminQuery{Limit: topupScan, Offset: i * topupScan, Query: q.Query})
			if err != nil {
				return nil, err
			}
			for _, t := range got.Items {
				if t.State == q.Status {
					kept = append(kept, t)
				}
			}
			if len(got.Items) < topupScan {
				break
			}
		}
		out := creatorv1.TopupList{Items: []creatorv1.Topup{}, Total: len(kept)}
		if q.Offset < len(kept) {
			end := min(len(kept), q.Offset+q.Limit)
			out.Items = kept[q.Offset:end]
		}
		return out, nil
	})
}

// depositOutcomes are the words ?status= may carry on the deposit list, plus
// not_credited (the operator's default: everything the watcher did not pay).
var depositOutcomes = map[string]bool{
	"not_credited": true, "pending_credit": true, "credited": true, "underpaid": true, "no_memo": true,
	"unknown_memo": true, "already_decided": true, "bounced": true, "aborted": true,
	"wrong_asset": true, "predates_request": true, "not_final": true, "wallet_refused": true, "overpaid": true,
}

// adminDeposits lists incoming TON transactions and the last reconciliation.
// Read only: nothing here credits a deposit.
func (h *Hub) adminDeposits(w http.ResponseWriter, r *http.Request, _ int64) {
	q, ok := adminQuery(w, r, depositOutcomes)
	if !ok {
		return
	}
	l, can := h.cfg.Console.(console.DepositLister)
	if !can {
		fail(w, http.StatusNotImplemented, "deposit list is not available")
		return
	}
	h.answer(w, func() (any, error) {
		return l.AdminDeposits(r.Context(), console.DepositQuery{Limit: q.Limit, Offset: q.Offset, Query: q.Query, Outcome: q.Status})
	})
}
