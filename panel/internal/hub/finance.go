package hub

import (
	"encoding/csv"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	moneyv1 "github.com/mrjvadi/platform-contracts/money/v1"
	walletv1 "github.com/mrjvadi/platform-contracts/wallet/v1"
	"github.com/mrjvadi/platform-sdk-go/botkit/fa"

	"github.com/mrjvadi/panel/internal/console"
)

// The operator's finance pages. Only the refund (refund.go) moves money. Every total comes from the wallet or
// creator; the hub turns the page's filters into a request and adds nothing up.

// ledgerCSVMax bounds one export; the file says when it was cut.
const ledgerCSVMax = 10_000

func (h *Hub) mountFinance(admin func(func(http.ResponseWriter, *http.Request, int64)) http.HandlerFunc) {
	h.mux.HandleFunc("GET /api/admin/finance/overview", admin(h.financeOverview))
	h.mux.HandleFunc("GET /api/admin/finance/ledger", admin(h.financeLedger))
	h.mux.HandleFunc("GET /api/admin/finance/ledger.csv", admin(h.financeLedgerCSV))
	h.mux.HandleFunc("GET /api/admin/finance/ledger/{id}", admin(h.financeLedgerTx))
	h.mux.HandleFunc("GET /api/admin/finance/reconciliations", admin(h.financeReconciliations))
	h.mux.HandleFunc("POST /api/admin/finance/ledger/{id}/refund", admin(h.financeRefund))
}

func (h *Hub) financeAdmin(w http.ResponseWriter) (console.FinanceAdmin, bool) {
	c, ok := h.cfg.Console.(console.FinanceAdmin)
	if !ok {
		fail(w, http.StatusNotImplemented, "finance is not available")
	}
	return c, ok
}

// financeRange reads ?period=today|7d|30d|all, or ?from=&to= (RFC 3339) for a
// chosen range. A day is a Tehran day. A zero time means unbounded.
func financeRange(r *http.Request, now time.Time) (period string, from, to time.Time, err error) {
	q := r.URL.Query()
	period = q.Get("period")
	local := now.In(fa.Tehran)
	today := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, fa.Tehran)
	switch period {
	case "today":
		from = today
	case "7d":
		from = today.AddDate(0, 0, -6)
	case "30d":
		from = today.AddDate(0, 0, -29)
	case "", "all":
		period = "all"
	case "custom":
		for _, b := range []struct {
			name string
			into *time.Time
		}{{"from", &from}, {"to", &to}} {
			if v := q.Get(b.name); v != "" {
				if *b.into, err = time.Parse(time.RFC3339, v); err != nil {
					return period, from, to, fmt.Errorf("%s is not a time", b.name)
				}
			}
		}
		if !from.IsZero() && !to.IsZero() && !from.Before(to) {
			return period, from, to, fmt.Errorf("the start must be before the end")
		}
	default:
		return period, from, to, fmt.Errorf("unknown period")
	}
	return period, from, to, nil
}

type financeQueues struct {
	// nil: the service that knows did not answer. Never shown as zero.
	Topups   *int `json:"topups"`
	Deposits *int `json:"uncredited_deposits"`
}

func (h *Hub) financeOverview(w http.ResponseWriter, r *http.Request, _ int64) {
	c, ok := h.financeAdmin(w)
	if !ok {
		return
	}
	period, from, to, err := financeRange(r, h.now())
	if err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	h.answer(w, func() (any, error) {
		ledger, err := c.FinanceOverview(r.Context(), walletv1.FinanceOverviewRequest{From: from, To: to})
		if err != nil {
			return nil, err
		}
		var queues financeQueues
		if st, err := h.cfg.Console.AdminStats(r.Context()); err == nil {
			queues.Topups = &st.PendingTopups
		} else {
			h.log.Warn("finance: top-up queue unavailable", "err", err)
		}
		if l, can := h.cfg.Console.(console.DepositLister); can {
			if d, err := l.AdminDeposits(r.Context(), console.DepositQuery{Limit: 1, Outcome: "not_credited"}); err == nil {
				queues.Deposits = &d.Total
			} else {
				h.log.Warn("finance: deposit queue unavailable", "err", err)
			}
		}
		if ledger.DriftedAccounts > 0 || ledger.UnbalancedAssets > 0 {
			h.log.Error("LEDGER CHECK FAILED", "drifted_accounts", ledger.DriftedAccounts, "unbalanced_assets", ledger.UnbalancedAssets)
		}
		return struct {
			Period string                   `json:"period"`
			From   time.Time                `json:"from,omitzero"`
			To     time.Time                `json:"to,omitzero"`
			Ledger walletv1.FinanceOverview `json:"ledger"`
			Queues financeQueues            `json:"queues"`
		}{period, from, to, ledger, queues}, nil
	})
}

// tonFilter reads a positive TON amount ("1.5") as nanoton; empty is 0.
func tonFilter(s string) (int64, error) {
	if s = strings.TrimSpace(s); s == "" {
		return 0, nil
	}
	p, err := moneyv1.ParsePositive(moneyv1.NewRegistry(), moneyv1.AssetTON, s)
	if err != nil {
		return 0, fmt.Errorf("%q is not a TON amount", s)
	}
	return p.Amount().Minor(), nil
}

// ledgerQuery turns the page's filters into the wallet's request.
func ledgerQuery(r *http.Request, now time.Time) (walletv1.LedgerRequest, error) {
	q := r.URL.Query()
	req := walletv1.LedgerRequest{Reason: q.Get("reason")}
	var err error
	if _, req.From, req.To, err = financeRange(r, now); err != nil {
		return req, err
	}
	if len(req.Reason) > 200 {
		return req, fmt.Errorf("unknown type")
	}
	for _, f := range []struct {
		name string
		into *int64
	}{{"user", &req.TelegramID}, {"before", &req.Before}} {
		if v := strings.TrimSpace(q.Get(f.name)); v != "" {
			if *f.into, err = strconv.ParseInt(v, 10, 64); err != nil || *f.into <= 0 {
				return req, fmt.Errorf("%s must be a number", f.name)
			}
		}
	}
	if req.MinMinor, err = tonFilter(q.Get("min")); err != nil {
		return req, err
	}
	if req.MaxMinor, err = tonFilter(q.Get("max")); err != nil {
		return req, err
	}
	if req.MaxMinor > 0 && req.MinMinor > req.MaxMinor {
		return req, fmt.Errorf("the minimum is above the maximum")
	}
	return req, nil
}

func (h *Hub) financeLedger(w http.ResponseWriter, r *http.Request, _ int64) {
	c, ok := h.financeAdmin(w)
	if !ok {
		return
	}
	req, err := ledgerQuery(r, h.now())
	if err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	req.Limit, _ = page(r)
	h.answer(w, func() (any, error) { return c.Ledger(r.Context(), req) })
}

// csvCell stops a spreadsheet from running a cell as a formula.
func csvCell(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		return "'" + s
	}
	return s
}

// tonText is nanoton as a plain decimal number of TON.
func tonText(minor int64) string {
	sign := ""
	if minor < 0 {
		sign, minor = "-", -minor
	}
	s := fmt.Sprintf("%d.%09d", minor/1_000_000_000, minor%1_000_000_000)
	return sign + strings.TrimSuffix(strings.TrimRight(s, "0"), ".")
}

func jalaliText(t time.Time) string {
	t = t.In(fa.Tehran)
	y, m, d := fa.Jalali(t.Year(), int(t.Month()), t.Day())
	return fmt.Sprintf("%04d/%02d/%02d %02d:%02d:%02d", y, m, d, t.Hour(), t.Minute(), t.Second())
}

// financeLedgerCSV writes every transaction matching the filters. It reads all
// pages before answering, so a failure part way is an error and never a short
// file that looks complete.
func (h *Hub) financeLedgerCSV(w http.ResponseWriter, r *http.Request, _ int64) {
	c, ok := h.financeAdmin(w)
	if !ok {
		return
	}
	req, err := ledgerQuery(r, h.now())
	if err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	req.Limit, req.Before = walletv1.LedgerMaxLimit, 0
	var rows []walletv1.LedgerRow
	for {
		p, err := c.Ledger(r.Context(), req)
		if err != nil {
			h.failFrom(w, err)
			return
		}
		rows = append(rows, p.Items...)
		req.Before = p.NextBefore
		if req.Before == 0 || len(rows) >= ledgerCSVMax {
			break
		}
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="ledger-`+h.now().In(fa.Tehran).Format("2006-01-02")+`.csv"`)
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write([]byte("\ufeff")) // lets a spreadsheet read Persian
	out := csv.NewWriter(w)
	_ = out.Write([]string{"time_tehran_jalali", "time_utc", "transaction", "type", "amount_ton", "from", "to"})
	for _, x := range rows {
		_ = out.Write([]string{jalaliText(x.At), x.At.UTC().Format(time.RFC3339), x.TransactionID, csvCell(x.Reason),
			tonText(x.Amount.Minor()), csvCell(strings.Join(x.From, " ")), csvCell(strings.Join(x.To, " "))})
	}
	if req.Before != 0 {
		_ = out.Write([]string{fmt.Sprintf("CUT: only the newest %d transactions are in this file; narrow the period", len(rows))})
	}
	out.Flush()
}

func (h *Hub) financeLedgerTx(w http.ResponseWriter, r *http.Request, _ int64) {
	c, ok := h.financeAdmin(w)
	if !ok {
		return
	}
	id := r.PathValue("id")
	if len(id) > 64 {
		fail(w, http.StatusBadRequest, "bad id")
		return
	}
	h.answer(w, func() (any, error) { return c.LedgerTx(r.Context(), id) })
}

// financeReconciliations answers the runs plus the payouts that are in transit
// now (nil when the wallet did not say).
func (h *Hub) financeReconciliations(w http.ResponseWriter, r *http.Request, _ int64) {
	c, ok := h.financeAdmin(w)
	if !ok {
		return
	}
	limit, offset := page(r)
	if offset > maxOffset {
		offset = maxOffset
	}
	h.answer(w, func() (any, error) {
		runs, err := c.Reconciliations(r.Context(), limit, offset)
		if err != nil {
			return nil, err
		}
		var transit *moneyv1.Amount
		if wa, can := h.cfg.Console.(console.WithdrawalAdmin); can {
			if t, err := wa.AdminWithdrawTotals(r.Context()); err == nil {
				transit = &t.PendingPayout
			} else {
				h.log.Warn("finance: payouts in transit unavailable", "err", err)
			}
		}
		return struct {
			Items     any             `json:"items"`
			Total     int             `json:"total"`
			Watching  bool            `json:"watching"`
			InTransit *moneyv1.Amount `json:"in_transit"`
		}{runs.Items, runs.Total, runs.Watching, transit}, nil
	})
}
