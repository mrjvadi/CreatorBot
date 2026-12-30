package discount

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/mrjvadi/products/kit/panelapi"
)

// Admin is what the panel routes read and write; *Codes is one.
type Admin interface {
	Discounts(ctx context.Context) ([]Discount, error)
	SaveDiscount(ctx context.Context, d Discount) (Discount, error)
	DeleteDiscount(ctx context.Context, id int) error
}

// Mux is where the routes are added; *http.ServeMux is one.
type Mux interface {
	HandleFunc(pattern string, handler func(http.ResponseWriter, *http.Request))
}

// HTTP is what the panel routes need from the product.
type HTTP struct {
	Codes Admin
	// Allow says whether the caller may manage codes, answering the refusal
	// itself when not. Required.
	Allow func(w http.ResponseWriter, r *http.Request) bool
	// Decode reads a strict JSON body and answers the refusal itself.
	Decode func(w http.ResponseWriter, r *http.Request, v any) bool
	// Fail answers a refusal; field names the input it is about, "" for none.
	Fail func(w http.ResponseWriter, status int, code, message, field string)
	// StoreError answers a failure of the store.
	StoreError func(w http.ResponseWriter, err error)
	// Conflict is the store's "something else holds this" error.
	Conflict error
	// Currency accepts a currency code. Required.
	Currency func(string) bool
	// Audit records an accepted change; nil records nothing.
	Audit func(r *http.Request, action string, id int, detail map[string]any)
}

type view struct {
	ID        int        `json:"id"`
	Code      string     `json:"code"`
	Percent   int        `json:"percent"`
	Amount    int64      `json:"amount_minor"`
	Currency  string     `json:"currency"`
	MaxUses   int        `json:"max_uses"`
	PerUser   int        `json:"per_user"`
	MinOrder  int64      `json:"min_order_minor"`
	ExpiresAt *time.Time `json:"expires_at"`
	Enabled   bool       `json:"enabled"`
	Used      int        `json:"used"`
	CreatedAt time.Time  `json:"created_at"`
}

func show(d Discount) view { return view(d) }

type body struct {
	Code      string     `json:"code"`
	Percent   int        `json:"percent"`
	Amount    int64      `json:"amount_minor"`
	Currency  string     `json:"currency"`
	MaxUses   int        `json:"max_uses"`
	PerUser   *int       `json:"per_user"` // absent: 1
	MinOrder  int64      `json:"min_order_minor"`
	ExpiresAt *time.Time `json:"expires_at"`
	Enabled   bool       `json:"enabled"`
}

// Register adds GET/POST /api/discounts and PUT/DELETE /api/discounts/{id}.
func (h HTTP) Register(m Mux) {
	m.HandleFunc("GET /api/discounts", h.list)
	m.HandleFunc("POST /api/discounts", func(w http.ResponseWriter, r *http.Request) {
		if h.Allow(w, r) {
			h.save(w, r, 0, http.StatusCreated, "discount.create")
		}
	})
	m.HandleFunc("PUT /api/discounts/{id}", func(w http.ResponseWriter, r *http.Request) {
		if !h.Allow(w, r) {
			return
		}
		if id, ok := h.id(w, r); ok {
			h.save(w, r, id, http.StatusOK, "discount.update")
		}
	})
	m.HandleFunc("DELETE /api/discounts/{id}", h.remove)
}

func (h HTTP) id(w http.ResponseWriter, r *http.Request) (int, bool) {
	n, err := strconv.Atoi(r.PathValue("id"))
	if err != nil || n <= 0 {
		h.Fail(w, http.StatusBadRequest, "bad_id", "شناسه معتبر نیست.", "")
		return 0, false
	}
	return n, true
}

func (h HTTP) list(w http.ResponseWriter, r *http.Request) {
	if !h.Allow(w, r) {
		return
	}
	list, err := h.Codes.Discounts(r.Context())
	if err != nil {
		h.StoreError(w, err)
		return
	}
	out := make([]view, 0, len(list))
	for _, d := range list {
		out = append(out, show(d))
	}
	panelapi.Reply(w, http.StatusOK, map[string]any{"items": out})
}

func (h HTTP) input(w http.ResponseWriter, r *http.Request, id int) (Discount, bool) {
	var b body
	if !h.Decode(w, r, &b) {
		return Discount{}, false
	}
	d := Discount{ID: id, Code: NormalizeCode(b.Code), Percent: b.Percent, Amount: b.Amount, Currency: b.Currency,
		MaxUses: b.MaxUses, PerUser: 1, MinOrder: b.MinOrder, ExpiresAt: b.ExpiresAt, Enabled: b.Enabled}
	if b.PerUser != nil {
		d.PerUser = *b.PerUser
	}
	if d.Currency != "" && !h.Currency(d.Currency) {
		h.Fail(w, http.StatusBadRequest, "invalid", "واحد پول باید 3 تا 5 حرف بزرگ انگلیسی باشد.", "currency")
		return d, false
	}
	if err := d.Check(); err != nil {
		h.Fail(w, http.StatusBadRequest, "invalid", "کد (2 تا 32 حرف انگلیسی یا عدد)، درصد (1 تا 100) یا مبلغ (یکی از دو) و واحد پول را بررسی کنید.", "")
		return d, false
	}
	return d, true
}

func (h HTTP) save(w http.ResponseWriter, r *http.Request, id, status int, action string) {
	in, ok := h.input(w, r, id)
	if !ok {
		return
	}
	d, err := h.Codes.SaveDiscount(r.Context(), in)
	if err != nil {
		h.StoreError(w, err)
		return
	}
	h.audit(r, action, d.ID, map[string]any{"code": d.Code, "percent": d.Percent,
		"amount_minor": d.Amount, "max_uses": d.MaxUses, "enabled": d.Enabled})
	panelapi.Reply(w, status, map[string]any{"discount": show(d)})
}

func (h HTTP) remove(w http.ResponseWriter, r *http.Request) {
	if !h.Allow(w, r) {
		return
	}
	id, ok := h.id(w, r)
	if !ok {
		return
	}
	switch err := h.Codes.DeleteDiscount(r.Context(), id); {
	case errors.Is(err, h.Conflict):
		h.Fail(w, http.StatusConflict, "used", "این کد استفاده شده است؛ به‌جای حذف، غیرفعالش کنید.", "")
	case err != nil:
		h.StoreError(w, err)
	default:
		h.audit(r, "discount.delete", id, nil)
		panelapi.Reply(w, http.StatusOK, map[string]bool{"ok": true})
	}
}

func (h HTTP) audit(r *http.Request, action string, id int, detail map[string]any) {
	if h.Audit != nil {
		h.Audit(r, action, id, detail)
	}
}
