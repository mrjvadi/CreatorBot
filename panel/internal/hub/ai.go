package hub

import (
	"errors"
	"net/http"
	"slices"
	"strconv"

	"github.com/nats-io/nats.go"

	aiv1 "github.com/mrjvadi/platform-contracts/ai/v1"
	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"

	"github.com/mrjvadi/panel/internal/baseprog"
	"github.com/mrjvadi/panel/internal/console"
)

// The AI service (aigate): the operator's prices, rate and use. The customer's
// switch is in ai_owner.go. The panel holds no AI state and does no money
// arithmetic: it passes the session's person to aigate and shows its answer.

// defaultAIProducts are the products whose bots have the PUT /api/ai-key route
// and so can be switched on. The shop bot is added here when it ships that
// route (step A3 of aigate/SPEC.md); until then no customer sees AI.
func defaultAIProducts() []string { return []string{} }

func (h *Hub) aiProducts() []string {
	if h.cfg.AIProducts != nil {
		return h.cfg.AIProducts
	}
	return defaultAIProducts()
}

func (h *Hub) aiCapable(product string) bool { return slices.Contains(h.aiProducts(), product) }

// usageRows is how many customers one usage answer lists (the contract's cap).
const usageRows = 200

const (
	reasonAINotRunning = "ai_not_running"
	msgAINotRunning    = "هوش مصنوعی هنوز فعال نشده"
	msgAINoReply       = "پاسخی از سرویس هوش مصنوعی نرسید. صفحه را تازه کنید و ببینید تغییر اعمال شده است یا نه."
)

func (h *Hub) mountAI(need, admin func(func(http.ResponseWriter, *http.Request, int64)) http.HandlerFunc) {
	h.mux.HandleFunc("GET /api/admin/ai/models", admin(h.adminAIModels))
	h.mux.HandleFunc("POST /api/admin/ai/models", admin(h.adminAIModelSave))
	h.mux.HandleFunc("GET /api/admin/ai/settings", admin(h.adminAISettings))
	h.mux.HandleFunc("POST /api/admin/ai/settings", admin(h.adminAISettingsSave))
	h.mux.HandleFunc("GET /api/admin/ai/usage", admin(h.adminAIUsage))
	h.mux.HandleFunc("GET /api/instances/{id}/ai", need(h.botAI))
	h.mux.HandleFunc("POST /api/instances/{id}/ai", need(h.botAISet))
}

// ai is the console's AI side; without one the service counts as not running.
func (h *Hub) ai(w http.ResponseWriter) (console.AI, bool) {
	a, ok := h.cfg.Console.(console.AI)
	if !ok {
		failWith(w, http.StatusServiceUnavailable, msgAINotRunning, string(errorsv1.CodeUnavailable), reasonAINotRunning)
	}
	return a, ok
}

// failAI says calmly that nobody is running AI when that is what happened, and
// otherwise answers like every other console call. write marks a change, whose
// timeout may or may not have been carried out.
func (h *Hub) failAI(w http.ResponseWriter, err error, write bool) {
	var platform *errorsv1.Error
	if !errors.As(err, &platform) { // refused by the contract before it was sent
		badField(w, "bad_value", err.Error())
		return
	}
	code := errorsv1.CodeOf(err)
	silent := code == errorsv1.CodeDeadlineExceeded || (code == errorsv1.CodeUnavailable && errorsv1.Reason(err) == "")
	switch {
	case errors.Is(err, nats.ErrNoResponders), silent && !write:
		failWith(w, http.StatusServiceUnavailable, msgAINotRunning, string(errorsv1.CodeUnavailable), reasonAINotRunning)
	case silent:
		failWith(w, http.StatusGatewayTimeout, msgAINoReply, string(code), "ai_no_reply")
	default:
		h.failFrom(w, err)
	}
}

func (h *Hub) adminAIModels(w http.ResponseWriter, r *http.Request, op int64) {
	a, ok := h.ai(w)
	if !ok {
		return
	}
	v, err := a.AIModels(r.Context(), op)
	if err != nil {
		h.failAI(w, err, false)
		return
	}
	v.Models = baseprog.NonNil(v.Models)
	reply(w, http.StatusOK, v)
}

func (h *Hub) adminAIModelSave(w http.ResponseWriter, r *http.Request, op int64) {
	var m aiv1.Model
	if !decode(w, r, &m) {
		return
	}
	a, ok := h.ai(w)
	if !ok {
		return
	}
	v, err := a.AIModelSave(r.Context(), op, m)
	if err != nil {
		h.failAI(w, err, true)
		return
	}
	v.Models = baseprog.NonNil(v.Models)
	reply(w, http.StatusOK, v)
}

// settingsView adds the server's clock, so the age of the rate does not depend
// on the browser's.
type settingsView struct {
	Settings aiv1.Settings `json:"settings"`
	NowUnix  int64         `json:"now_unix"`
}

func (h *Hub) adminAISettings(w http.ResponseWriter, r *http.Request, op int64) {
	a, ok := h.ai(w)
	if !ok {
		return
	}
	v, err := a.AISettings(r.Context(), op)
	if err != nil {
		h.failAI(w, err, false)
		return
	}
	reply(w, http.StatusOK, settingsView{Settings: v.Settings, NowUnix: h.now().Unix()})
}

func (h *Hub) adminAISettingsSave(w http.ResponseWriter, r *http.Request, op int64) {
	var body struct {
		Settings aiv1.Settings `json:"settings"`
		NewRate  bool          `json:"new_rate"`
	}
	if !decode(w, r, &body) {
		return
	}
	a, ok := h.ai(w)
	if !ok {
		return
	}
	v, err := a.AISettingsSave(r.Context(), op, body.Settings, body.NewRate)
	if err != nil {
		h.failAI(w, err, true)
		return
	}
	reply(w, http.StatusOK, settingsView{Settings: v.Settings, NowUnix: h.now().Unix()})
}

func (h *Hub) adminAIUsage(w http.ResponseWriter, r *http.Request, op int64) {
	days, err := strconv.Atoi(r.URL.Query().Get("days"))
	if err != nil || days < 1 || days > 366 {
		days = 30
	}
	a, ok := h.ai(w)
	if !ok {
		return
	}
	v, err := a.AIUsage(r.Context(), op, days, usageRows)
	if err != nil {
		h.failAI(w, err, false)
		return
	}
	v.Customers = baseprog.NonNil(v.Customers)
	reply(w, http.StatusOK, v)
}
