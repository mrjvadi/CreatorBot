package payhttp

import (
	"context"
	"net/http"

	"github.com/mrjvadi/products/kit/panelapi"
	"github.com/mrjvadi/products/kit/payments"
)

func (a *Admin) kinds(ctx context.Context) []kindView {
	out := []kindView{}
	for _, k := range a.Engine.Kinds() {
		v := kindView{Kind: k.Kind, Label: a.text(ctx, "pay."+k.Kind+".label"), Note: a.text(ctx, "pay."+k.Kind+".note"),
			Online: k.Online, Currency: k.Currency, Min: k.Min, Max: k.Max, PublicAddress: k.PublicAddress, Docs: k.Docs,
			Fields: []fieldView{}, CanTest: k.CanTest, Unproven: k.Unproven}
		if k.Unproven {
			v.Warning = a.text(ctx, "pay.gw.unproven")
		}
		for _, f := range k.Fields {
			key := "pay." + k.Kind + "." + f.Name
			v.Fields = append(v.Fields, fieldView{Name: f.Name, Label: a.text(ctx, key), Help: a.text(ctx, key+".help"),
				Kind: f.Kind, Secret: f.Secret, Required: f.Required, Max: f.Max})
		}
		out = append(out, v)
	}
	return out
}

func (a *Admin) methodOf(ctx context.Context, m payments.Method) (methodView, error) {
	ready, reason, err := a.Engine.Ready(ctx, m)
	if err != nil {
		return methodView{}, err
	}
	v := methodView{Kind: m.Kind, Label: m.Label, Note: m.Note, Enabled: m.Enabled, Position: m.Position, Min: m.Min, Max: m.Max,
		MinAccountDays: m.MinAccountDays, AutoApproveMinutes: m.AutoApproveMinutes, Version: m.Version, Ready: ready,
		Reason: reason, Problem: m.Problem, Values: m.Values, SecretsSet: panelapi.List(m.SecretSet)}
	if reason != "" {
		v.ReasonText = a.text(ctx, reason)
	}
	if a.PublicURL != "" {
		if m.Kind == payments.KindCard {
			v.DepositURL = a.PublicURL + "/pay/deposit/" + m.PublicID
		} else {
			v.WebhookURL = a.PublicURL + "/pay/h/" + m.Kind + "/" + m.PublicID
		}
	}
	return v, nil
}

func (a *Admin) methods(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	list, err := a.Engine.Methods(ctx)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	views := []methodView{}
	for _, m := range list {
		v, err := a.methodOf(ctx, m)
		if err != nil {
			a.fail(w, r, err)
			return
		}
		views = append(views, v)
	}
	cards, err := a.Engine.Cards(ctx)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	cv := []cardView{}
	for _, c := range cards {
		cv = append(cv, cardOf(c))
	}
	switches := map[string]bool{payments.FeatureOnline: false, payments.FeatureSMS: false, payments.FeatureAuto: false}
	if a.Switches != nil {
		switches = a.Switches(ctx)
	}
	panelapi.Reply(w, http.StatusOK, map[string]any{"methods": views, "kinds": a.kinds(ctx), "cards": cv,
		"switches": switches, "public_url": a.PublicURL})
}

type methodBody struct {
	Label              string            `json:"label"`
	Enabled            bool              `json:"enabled"`
	Min                int64             `json:"min"`
	Max                int64             `json:"max"`
	Note               string            `json:"note"`
	MinAccountDays     int               `json:"min_account_days"`
	AutoApproveMinutes int               `json:"auto_approve_minutes"`
	Values             map[string]string `json:"values"`
	Clear              []string          `json:"clear"`
	Version            int64             `json:"version"`
}

func (a *Admin) saveMethod(w http.ResponseWriter, r *http.Request) {
	var in methodBody
	if !panelapi.Decode(w, r, &in) {
		return
	}
	old, err := a.before(r.Context(), r.PathValue("kind"))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	m, err := a.Engine.SaveMethod(r.Context(), payments.MethodInput{Kind: r.PathValue("kind"), Label: in.Label,
		Enabled: in.Enabled, Min: in.Min, Max: in.Max, Note: in.Note, MinAccountDays: in.MinAccountDays,
		AutoApproveMinutes: in.AutoApproveMinutes, Values: in.Values, Clear: in.Clear, Version: in.Version})
	if err != nil {
		a.fail(w, r, err)
		return
	}
	a.changed(r.Context(), a.Actor(r), Change{Action: ChangedMethod, Kind: m.Kind, Fields: a.methodFields(old, m, in), Method: &m})
	v, err := a.methodOf(r.Context(), m)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	panelapi.Reply(w, http.StatusOK, v)
}

func (a *Admin) order(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Kinds []string `json:"kinds"`
	}
	if !panelapi.Decode(w, r, &in) {
		return
	}
	if len(in.Kinds) > 64 {
		panelapi.Fail(w, http.StatusBadRequest, "too many kinds")
		return
	}
	if err := a.Engine.Order(r.Context(), in.Kinds); err != nil {
		a.fail(w, r, err)
		return
	}
	a.changed(r.Context(), a.Actor(r), Change{Action: ChangedMethodOrder})
	ok(w)
}

func (a *Admin) test(w http.ResponseWriter, r *http.Request) {
	res, err := a.Engine.TestMethod(r.Context(), r.PathValue("kind"))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	panelapi.Reply(w, http.StatusOK, map[string]any{"supported": res.Supported, "ok": res.OK, "message": res.Message})
}

func (a *Admin) access(w http.ResponseWriter, r *http.Request) {
	list, err := a.Engine.AccessList(r.Context(), r.PathValue("kind"))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	panelapi.Reply(w, http.StatusOK, map[string]any{"access": panelapi.List(list)})
}

func (a *Admin) setAccess(w http.ResponseWriter, r *http.Request) {
	var in struct {
		User int64  `json:"user_id"`
		Mode string `json:"mode"`
		Note string `json:"note"`
	}
	if !panelapi.Decode(w, r, &in) {
		return
	}
	if err := a.Engine.SetAccess(r.Context(), r.PathValue("kind"), in.User, in.Mode, in.Note, a.Actor(r)); err != nil {
		a.fail(w, r, err)
		return
	}
	a.changed(r.Context(), a.Actor(r), Change{Action: ChangedAccess, Kind: r.PathValue("kind"), ID: in.User,
		Fields: []string{"mode"}})
	ok(w)
}

type cardBody struct {
	Number   string `json:"number"`
	Holder   string `json:"holder"`
	Bank     string `json:"bank"`
	DailyCap int64  `json:"daily_cap"`
	Enabled  bool   `json:"enabled"`
}

func (a *Admin) addCard(w http.ResponseWriter, r *http.Request) { a.card(w, r, 0) }

func (a *Admin) saveCard(w http.ResponseWriter, r *http.Request) {
	id, good := panelapi.PathID(w, r)
	if good {
		a.card(w, r, id)
	}
}

func (a *Admin) card(w http.ResponseWriter, r *http.Request, id int64) {
	var in cardBody
	if !panelapi.Decode(w, r, &in) {
		return
	}
	old, err := a.cardBefore(r.Context(), id)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	id, err = a.Engine.SaveCard(r.Context(), payments.CardInput{ID: id, Number: in.Number, Holder: in.Holder,
		Bank: in.Bank, DailyCap: in.DailyCap, Enabled: in.Enabled})
	if err != nil {
		a.fail(w, r, err)
		return
	}
	a.changed(r.Context(), a.Actor(r), Change{Action: ChangedCard, Kind: payments.KindCard, ID: id, Fields: cardFields(old, in)})
	panelapi.Reply(w, http.StatusOK, map[string]int64{"id": id})
}

func (a *Admin) orderCards(w http.ResponseWriter, r *http.Request) {
	var in struct {
		IDs []int64 `json:"ids"`
	}
	if !panelapi.Decode(w, r, &in) {
		return
	}
	if len(in.IDs) > payments.MaxCards {
		panelapi.Fail(w, http.StatusBadRequest, "too many cards")
		return
	}
	if err := a.Engine.OrderCards(r.Context(), in.IDs); err != nil {
		a.fail(w, r, err)
		return
	}
	a.changed(r.Context(), a.Actor(r), Change{Action: ChangedCardOrder, Kind: payments.KindCard})
	ok(w)
}

func (a *Admin) removeCard(w http.ResponseWriter, r *http.Request) {
	id, good := panelapi.PathID(w, r)
	if !good {
		return
	}
	deleted, err := a.Engine.RemoveCard(r.Context(), id)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	a.changed(r.Context(), a.Actor(r), Change{Action: ChangedCardRemoved, Kind: payments.KindCard, ID: id})
	panelapi.Reply(w, http.StatusOK, map[string]bool{"deleted": deleted})
}
