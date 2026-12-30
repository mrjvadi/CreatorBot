package payhttp

import (
	"net/http"

	"github.com/mrjvadi/products/kit/panelapi"
	"github.com/mrjvadi/products/kit/payments"
)

// tabs are the panel's lists.
func tabs() map[string][]payments.State {
	return map[string][]payments.State{
		"":        nil,
		"review":  {payments.Review},
		"held":    {payments.Held},
		"paid":    {payments.Paid, payments.Refunded},
		"failed":  {payments.Failed, payments.Rejected},
		"waiting": {payments.Open},
	}
}

func (a *Admin) payments(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	q := r.URL.Query()
	states, known := tabs()[q.Get("tab")]
	if !known {
		panelapi.Fail(w, http.StatusBadRequest, "unknown tab")
		return
	}
	list, err := a.Engine.Payments(ctx, payments.Filter{States: states, Kind: q.Get("kind"), User: queryInt(r, "user_id"),
		Code: q.Get("code"), Before: queryInt(r, "before"), Limit: int(queryInt(r, "limit"))})
	if err != nil {
		a.fail(w, r, err)
		return
	}
	cards, err := a.Engine.Cards(ctx)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	out := []paymentView{}
	for _, p := range list {
		out = append(out, a.paymentOf(ctx, p, cards))
	}
	panelapi.Reply(w, http.StatusOK, map[string]any{"payments": out})
}

// one answers a payment with its history.
func (a *Admin) one(w http.ResponseWriter, r *http.Request, p payments.Payment, changed bool) {
	cards, err := a.Engine.Cards(r.Context())
	if err != nil {
		a.fail(w, r, err)
		return
	}
	events, err := a.Engine.History(r.Context(), p.ID)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	panelapi.Reply(w, http.StatusOK, map[string]any{"payment": a.paymentOf(r.Context(), p, cards),
		"events": events, "changed": changed})
}

func (a *Admin) payment(w http.ResponseWriter, r *http.Request) {
	id, good := panelapi.PathID(w, r)
	if !good {
		return
	}
	p, err := a.Engine.Payment(r.Context(), id)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	a.one(w, r, p, false)
}

func (a *Admin) approve(w http.ResponseWriter, r *http.Request) {
	id, good := panelapi.PathID(w, r)
	if !good {
		return
	}
	p, changed, err := a.Engine.Approve(r.Context(), id, a.Actor(r))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	a.one(w, r, p, changed)
}

func (a *Admin) reject(w http.ResponseWriter, r *http.Request) {
	id, good := panelapi.PathID(w, r)
	if !good {
		return
	}
	p, changed, err := a.Engine.Reject(r.Context(), id, a.Actor(r))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	a.one(w, r, p, changed)
}

func (a *Admin) ask(w http.ResponseWriter, r *http.Request) {
	id, good := panelapi.PathID(w, r)
	if !good {
		return
	}
	p, err := a.Engine.Check(r.Context(), id)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	a.one(w, r, p, false)
}

func (a *Admin) deposits(w http.ResponseWriter, r *http.Request) {
	list, err := a.Engine.Deposits(r.Context(), r.URL.Query().Get("status"), queryInt(r, "before"))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	out := []depositView{}
	for _, d := range list {
		v := depositView{ID: d.ID, Source: d.Source, AmountRial: d.AmountRial, Bank: d.Bank, Sender: d.Sender, Body: d.Body,
			ReceivedAt: d.ReceivedAt, Status: d.Status, Note: d.Note, PaymentID: d.PaymentID}
		if d.PaymentID != 0 {
			v.PaymentCode = a.Engine.Code(d.PaymentID)
		}
		if d.Note != "" {
			v.NoteText = a.text(r.Context(), d.Note)
		}
		out = append(out, v)
	}
	panelapi.Reply(w, http.StatusOK, map[string]any{"deposits": out})
}

func (a *Admin) attach(w http.ResponseWriter, r *http.Request) {
	id, good := panelapi.PathID(w, r)
	if !good {
		return
	}
	var in struct {
		Code string `json:"code"` // the tracking code of the payment
	}
	if !panelapi.Decode(w, r, &in) {
		return
	}
	payment, found := a.Engine.PaymentByCode(in.Code)
	if !found {
		a.fail(w, r, payments.ErrNotFound)
		return
	}
	p, err := a.Engine.Attach(r.Context(), id, payment, a.Actor(r))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	a.one(w, r, p, true)
}
