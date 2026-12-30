package referral

import (
	"context"
	"net/http"
	"strconv"

	"github.com/mrjvadi/products/kit/panelapi"
)

// Report is what the totals route reads; *Program is one.
type Report interface {
	Referrals(ctx context.Context, f Filter) ([]Invited, error)
	ReferralTotals(ctx context.Context) (paid, reversed map[string]int64, err error)
}

// Mux is where the routes are added; *http.ServeMux is one.
type Mux interface {
	HandleFunc(pattern string, handler func(http.ResponseWriter, *http.Request))
}

// HTTP is what the panel routes need from the product.
type HTTP struct {
	Report Report
	// AllowSettings and AllowMoney say whether the caller may change the
	// program and see the totals, answering the refusal themselves. Required.
	AllowSettings, AllowMoney func(w http.ResponseWriter, r *http.Request) bool
	// Decode reads a strict JSON body and answers the refusal itself.
	Decode func(w http.ResponseWriter, r *http.Request, v any) bool
	// Read is the stored settings; it answers the refusal itself.
	Read func(w http.ResponseWriter, r *http.Request) (Settings, bool)
	// Save validates and stores them, answering the refusal itself.
	Save func(w http.ResponseWriter, r *http.Request, s Settings) bool
	// StoreError answers a failure of the store.
	StoreError func(w http.ResponseWriter, err error)
}

type settingsBody struct {
	Enabled bool `json:"enabled"`
	Percent int  `json:"percent"`
}

type inviterView struct {
	ID      int64            `json:"inviter_id"`
	Name    string           `json:"username"`
	Invited int              `json:"invited"`
	Earned  map[string]int64 `json:"earned"`
}

// Register adds GET/PUT /api/sales/referral and GET /api/sales/referral/totals.
func (h HTTP) Register(m Mux) {
	m.HandleFunc("GET /api/sales/referral", h.get)
	m.HandleFunc("PUT /api/sales/referral", h.put)
	m.HandleFunc("GET /api/sales/referral/totals", h.totals)
}

func (h HTTP) get(w http.ResponseWriter, r *http.Request) {
	if !h.AllowSettings(w, r) {
		return
	}
	h.reply(w, r)
}

func (h HTTP) reply(w http.ResponseWriter, r *http.Request) {
	if s, ok := h.Read(w, r); ok {
		panelapi.Reply(w, http.StatusOK, struct {
			settingsBody
			Active bool `json:"active"`
		}{settingsBody(s), s.Active()})
	}
}

func (h HTTP) put(w http.ResponseWriter, r *http.Request) {
	var b settingsBody
	if !h.AllowSettings(w, r) || !h.Decode(w, r, &b) {
		return
	}
	if h.Save(w, r, Settings(b)) {
		h.reply(w, r)
	}
}

// page reads ?limit=: 1 to 200, else 50.
func page(r *http.Request) int {
	n, err := strconv.Atoi(r.URL.Query().Get("limit"))
	if err != nil || n <= 0 || n > 200 {
		return 50
	}
	return n
}

// totals answers the rewards paid and taken back, and one row per inviter.
func (h HTTP) totals(w http.ResponseWriter, r *http.Request) {
	if !h.AllowMoney(w, r) {
		return
	}
	q := r.URL.Query()
	user, _ := panelapi.PositiveInt(q.Get("user"))
	before, _ := panelapi.PositiveInt(q.Get("before"))
	limit := page(r)
	list, err := h.Report.Referrals(r.Context(), Filter{User: user, Before: before, Limit: limit})
	if err != nil {
		h.StoreError(w, err)
		return
	}
	paid, reversed, err := h.Report.ReferralTotals(r.Context())
	if err != nil {
		h.StoreError(w, err)
		return
	}
	items := make([]inviterView, 0, len(list))
	for _, v := range list {
		items = append(items, inviterView{v.Inviter, v.Name, v.Invited, v.Earned})
	}
	var next *int64
	if len(list) == limit {
		next = &list[len(list)-1].Inviter
	}
	panelapi.Reply(w, http.StatusOK, map[string]any{"paid": paid, "reversed": reversed, "items": items, "next": next})
}
