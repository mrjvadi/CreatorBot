package hub

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
	walletv1 "github.com/mrjvadi/platform-contracts/wallet/v1"

	"github.com/mrjvadi/panel/internal/console"
	"github.com/mrjvadi/panel/internal/telegram"
)

// The customer console and the platform admin, as JSON over the hub's
// session. Every handler names the person from the session and never from
// the request body; creator is told "user:<id>" and decides the rest.
//
// Errors come back with creator's stable code and reason, so the app can say
// "you cannot afford this plan" rather than "request failed".

func (h *Hub) mountConsole() {
	need := func(fn func(http.ResponseWriter, *http.Request, int64)) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			id := h.user(r)
			if id == 0 {
				fail(w, http.StatusUnauthorized, "login required")
				return
			}
			if h.cfg.Console == nil {
				fail(w, http.StatusServiceUnavailable, "console is not configured")
				return
			}
			if r.Method != http.MethodGet && !h.sameOrigin(r) {
				fail(w, http.StatusForbidden, "forbidden")
				return
			}
			fn(w, r, id)
		}
	}
	admin := func(fn func(http.ResponseWriter, *http.Request, int64)) http.HandlerFunc {
		return need(func(w http.ResponseWriter, r *http.Request, id int64) {
			if !h.isOperator(r, id) {
				fail(w, http.StatusForbidden, "not a platform admin")
				return
			}
			fn(w, r, id)
		})
	}

	h.mux.HandleFunc("GET /api/catalog", need(h.catalog))
	h.mux.HandleFunc("GET /api/instances", need(h.instances))
	h.mux.HandleFunc("POST /api/instances", need(h.createInstance))
	h.mux.HandleFunc("GET /api/instances/{id}", need(h.instance))
	h.mux.HandleFunc("POST /api/instances/{id}/renew", need(h.renew))
	h.mountDomains(need)
	h.mountRenewal(need)
	h.mountCustomerVersions(need)
	h.mountCustomerToken(need)
	h.mux.HandleFunc("POST /api/instances/{id}/entry-link", need(h.entryLink))
	h.mux.HandleFunc("GET /api/purchases", need(h.purchases))
	h.mux.HandleFunc("GET /api/wallet", need(h.wallet))
	h.mux.HandleFunc("GET /api/wallet/statement", need(h.walletStatement))
	h.mux.HandleFunc("POST /api/wallet/topup", need(h.topup))

	h.mux.HandleFunc("GET /api/admin/baseprog/services", admin(h.baseProgServices))
	h.mux.HandleFunc("PUT /api/admin/baseprog/services/{service}/offer", admin(h.baseProgOffer))
	h.mux.HandleFunc("PUT /api/admin/baseprog/services/{service}/access", admin(h.baseProgAccess))
	h.mux.HandleFunc("POST /api/admin/baseprog/services/{service}/check", admin(h.baseProgCheck))
	h.mux.HandleFunc("GET /api/admin/stats", admin(func(w http.ResponseWriter, r *http.Request, _ int64) {
		h.answer(w, func() (any, error) { return h.cfg.Console.AdminStats(r.Context()) })
	}))
	h.mux.HandleFunc("GET /api/admin/reports", admin(h.adminReports))
	h.mux.HandleFunc("GET /api/admin/instances", admin(h.adminInstances))
	h.mux.HandleFunc("GET /api/admin/purchases", admin(h.adminPurchases))
	h.mux.HandleFunc("GET /api/admin/servers", admin(func(w http.ResponseWriter, r *http.Request, _ int64) {
		h.answer(w, func() (any, error) { return h.cfg.Console.AdminServers(r.Context()) })
	}))
	h.mux.HandleFunc("POST /api/admin/servers/{id}/placement", admin(h.serverPlacement))
	h.mountEdges(admin)
	h.mux.HandleFunc("GET /api/admin/topups", admin(h.adminTopups))
	h.mux.HandleFunc("GET /api/admin/deposits", admin(h.adminDeposits))
	h.mountFinance(admin)
	h.mux.HandleFunc("POST /api/admin/topups/{id}", admin(h.decideTopup))
	h.mux.HandleFunc("POST /api/admin/instances/{id}/slots", admin(h.setSlots))
	h.mux.HandleFunc("GET /api/admin/withdrawals", admin(h.adminWithdrawals))
	h.mux.HandleFunc("GET /api/admin/withdrawals/totals", admin(h.adminWithdrawTotals))
	h.mux.HandleFunc("GET /api/admin/withdrawals/counts", admin(h.adminWithdrawCounts))
	h.mux.HandleFunc("POST /api/admin/withdrawals/{id}/claim", admin(h.adminWithdrawClaim))
	h.mux.HandleFunc("POST /api/admin/withdrawals/{id}/decide", admin(h.adminWithdrawDecide))
	h.mountCatalog(admin)
	h.mountTraffic(need, admin)
	h.mountPackages(need, admin)
	h.mux.HandleFunc("GET /api/admin/users", admin(h.adminUsers))
	h.mux.HandleFunc("GET /api/admin/users/{id}", admin(h.adminUser))
	h.mux.HandleFunc("POST /api/admin/users/{id}/credit", admin(h.adminUserCredit))
	h.mux.HandleFunc("POST /api/admin/users/{id}/bots/{instance}/panel", admin(h.adminUserPanel))
	h.mux.HandleFunc("GET /api/admin/users/{id}/statement", admin(h.adminUserStatement))
	h.mountVersions(admin)
	h.mountAds(need, admin)
	h.mountAdReports(need, admin)
	h.mountPublishers(need, admin)
	h.mountTGAccounts(admin)
	h.mountArchive(admin)
	h.mountMonitor(admin)
	h.mountAI(need, admin)
}

func (h *Hub) isAdmin(id int64) bool {
	for _, a := range h.cfg.Admins {
		if a == id {
			return true
		}
	}
	return false
}

// ── views ──────────────────────────────────────────────────────────────────

// instanceView is creatorv1.Instance without the admin address: the browser
// gets the panel path instead, and whether it can be opened yet.
type instanceView struct {
	creatorv1.Instance
	AdminURL string `json:"admin_url,omitempty"` // shadows the embedded one: always empty on the wire
	Panel    string `json:"panel"`
	Ready    bool   `json:"ready"`
}

func toView(i creatorv1.Instance) instanceView {
	ready := i.AdminURL != "" && i.Health == "healthy"
	i.AdminURL = ""
	if i.Upgrade != nil { // the operator's words (reasons, phases) are not for the owner
		u := *i.Upgrade
		u.Reason, u.Phase, u.Rollout = "", "", ""
		i.Upgrade = &u
	}
	return instanceView{Instance: i, Panel: "/bots/" + i.ID + "/", Ready: ready}
}

func toViews(l creatorv1.InstanceList) map[string]any {
	items := make([]instanceView, 0, len(l.Items))
	for _, i := range l.Items {
		items = append(items, toView(i))
	}
	return map[string]any{"items": items, "total": l.Total}
}

type walletView struct {
	Balance walletv1.BalanceReply `json:"balance"`
	Topups  []creatorv1.Topup     `json:"topups"`
}

// ── handlers ───────────────────────────────────────────────────────────────

func (h *Hub) catalog(w http.ResponseWriter, r *http.Request, _ int64) {
	h.answer(w, func() (any, error) { return h.cfg.Console.Catalog(r.Context()) })
}

func (h *Hub) instances(w http.ResponseWriter, r *http.Request, id int64) {
	h.answer(w, func() (any, error) {
		l, err := h.cfg.Console.Instances(r.Context(), console.User(id))
		if err != nil {
			return nil, err
		}
		return toViews(l), nil
	})
}

func (h *Hub) instance(w http.ResponseWriter, r *http.Request, id int64) {
	h.answer(w, func() (any, error) {
		i, err := h.cfg.Console.Instance(r.Context(), r.PathValue("id"), console.User(id))
		if err != nil {
			return nil, err
		}
		return toView(i), nil
	})
}

type createRequest struct {
	Plan     string `json:"plan"`
	Title    string `json:"title"`
	BotToken string `json:"bot_token"`
	Key      string `json:"key"`
}

// createInstance is the "new bot" form: the token is checked with Telegram
// first, the @username comes from that, and the token goes to creator sealed
// inside the product's settings. It is never logged and never echoed.
func (h *Hub) createInstance(w http.ResponseWriter, r *http.Request, id int64) {
	var req createRequest
	if !decode(w, r, &req) {
		return
	}
	req.BotToken = strings.TrimSpace(req.BotToken)
	switch {
	case req.Plan == "" || req.Key == "":
		fail(w, http.StatusBadRequest, "plan and key are required")
		return
	case !telegram.LooksLikeToken(req.BotToken):
		failWith(w, http.StatusBadRequest, "That does not look like a bot token", "invalid_argument", "bad_token")
		return
	case h.cfg.Telegram == nil:
		fail(w, http.StatusServiceUnavailable, "token check is not configured")
		return
	}
	me, err := h.cfg.Telegram.GetMe(r.Context(), req.BotToken)
	if err != nil {
		var bad telegram.ErrBadToken
		if errors.As(err, &bad) {
			failWith(w, http.StatusBadRequest, "Telegram does not recognise this token", "invalid_argument", "bad_token")
			return
		}
		h.log.Warn("telegram getMe", "err", err)
		failWith(w, http.StatusBadGateway, "Telegram could not be reached; try again", "unavailable", "")
		return
	}
	title := strings.TrimSpace(req.Title)
	if title == "" {
		title = me.Title
	}
	settings, _ := json.Marshal(map[string]string{"bot_token": req.BotToken})
	h.answer(w, func() (any, error) {
		return h.cfg.Console.Purchase(r.Context(), creatorv1.PurchaseRequest{
			User: console.User(id), Plan: req.Plan, Title: title, Username: me.Username,
			Settings: settings, Key: req.Key,
		})
	})
}

func (h *Hub) renew(w http.ResponseWriter, r *http.Request, id int64) {
	var req struct {
		Key string `json:"key"`
	}
	if !decode(w, r, &req) {
		return
	}
	h.answer(w, func() (any, error) {
		return h.cfg.Console.Renew(r.Context(), creatorv1.RenewRequest{User: console.User(id), Instance: r.PathValue("id"), Key: req.Key})
	})
}

func (h *Hub) purchases(w http.ResponseWriter, r *http.Request, id int64) {
	h.answer(w, func() (any, error) { return h.cfg.Console.Purchases(r.Context(), console.User(id)) })
}

func (h *Hub) wallet(w http.ResponseWriter, r *http.Request, id int64) {
	h.answer(w, func() (any, error) {
		bal, err := h.cfg.Console.Balance(r.Context(), console.User(id))
		if err != nil {
			return nil, err
		}
		tops, err := h.cfg.Console.Topups(r.Context(), console.User(id))
		if err != nil {
			return nil, err
		}
		if tops.Items == nil {
			tops.Items = []creatorv1.Topup{}
		}
		return walletView{Balance: bal, Topups: tops.Items}, nil
	})
}

// walletStatement is the customer's own recent ledger lines, read-only. The
// person is the session's: there is no id in the request, so nobody can ask for
// another user's statement. The other side of a transfer is dropped.
func (h *Hub) walletStatement(w http.ResponseWriter, r *http.Request, id int64) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 || limit > 50 {
		limit = 10
	}
	h.withdrawals(w, func(wa console.WithdrawalAdmin) (any, error) {
		s, err := wa.UserStatement(r.Context(), id, limit)
		if err != nil {
			return nil, err
		}
		if s.Entries == nil {
			s.Entries = []walletv1.StatementEntry{}
		}
		for i := range s.Entries {
			s.Entries[i].Counterparty = ""
		}
		return s, nil
	})
}

func (h *Hub) topup(w http.ResponseWriter, r *http.Request, id int64) {
	var req struct {
		Asset     string `json:"asset"`
		Minor     int64  `json:"minor"`
		Method    string `json:"method"`
		Reference string `json:"reference"`
	}
	if !decode(w, r, &req) {
		return
	}
	h.answer(w, func() (any, error) {
		return h.cfg.Console.Topup(r.Context(), creatorv1.TopupRequest{
			User: console.User(id), Amount: creatorv1.Money{Asset: req.Asset, Minor: req.Minor},
			Method: req.Method, Reference: req.Reference,
		})
	})
}

func (h *Hub) decideTopup(w http.ResponseWriter, r *http.Request, id int64) {
	var req struct {
		Approve bool   `json:"approve"`
		Note    string `json:"note"`
	}
	if !decode(w, r, &req) {
		return
	}
	tid, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		fail(w, http.StatusBadRequest, "bad id")
		return
	}
	h.answer(w, func() (any, error) {
		return h.cfg.Console.AdminTopupDecide(r.Context(), tid, req.Approve, console.User(id), req.Note)
	})
}

func (h *Hub) setSlots(w http.ResponseWriter, r *http.Request, _ int64) {
	var req struct {
		Slots int `json:"slots"`
	}
	if !decode(w, r, &req) {
		return
	}
	h.answer(w, func() (any, error) {
		i, err := h.cfg.Console.AdminSlots(r.Context(), r.PathValue("id"), req.Slots)
		if err != nil {
			return nil, err
		}
		return toView(i), nil
	})
}

// ── plumbing ───────────────────────────────────────────────────────────────

func page(r *http.Request) (limit, offset int) {
	limit, _ = strconv.Atoi(r.URL.Query().Get("limit"))
	offset, _ = strconv.Atoi(r.URL.Query().Get("offset"))
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}
	return limit, offset
}

func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	return decodeUpTo(w, r, v, 64<<10)
}

// decodeUpTo is decode with a larger body limit, for the one request that
// carries a picture. A body over the limit is malformed, not truncated.
func decodeUpTo(w http.ResponseWriter, r *http.Request, v any, limit int64) bool {
	body, err := io.ReadAll(io.LimitReader(r.Body, limit+1))
	if err != nil || int64(len(body)) > limit || json.Unmarshal(body, v) != nil {
		fail(w, http.StatusBadRequest, "malformed request")
		return false
	}
	return true
}

// answer runs a console call and writes its result or its error, translated.
func (h *Hub) answer(w http.ResponseWriter, fn func() (any, error)) {
	v, err := fn()
	if err != nil {
		h.failFrom(w, err)
		return
	}
	reply(w, http.StatusOK, v)
}

// failFrom maps a platform error onto HTTP, keeping code and reason so the
// app can act on them, and the message only when it is one a person may see.
func (h *Hub) failFrom(w http.ResponseWriter, err error) {
	code := errorsv1.CodeOf(err)
	status := map[errorsv1.Code]int{
		errorsv1.CodeInvalidArgument:    http.StatusBadRequest,
		errorsv1.CodeNotFound:           http.StatusNotFound,
		errorsv1.CodeAlreadyExists:      http.StatusConflict,
		errorsv1.CodeConflict:           http.StatusConflict,
		errorsv1.CodeFailedPrecondition: http.StatusConflict,
		errorsv1.CodePermissionDenied:   http.StatusForbidden,
		errorsv1.CodeUnauthenticated:    http.StatusBadGateway, // the hub's own key was refused: our fault, not theirs
		errorsv1.CodeUnavailable:        http.StatusServiceUnavailable,
		errorsv1.CodeDeadlineExceeded:   http.StatusGatewayTimeout,
		errorsv1.CodeResourceExhausted:  http.StatusTooManyRequests,
	}[code]
	msg := "the platform could not answer"
	var e *errorsv1.Error
	if status == 0 {
		status = http.StatusBadGateway
		h.log.Error("console", "err", err)
	} else if errors.As(err, &e) && code != errorsv1.CodeUnauthenticated {
		msg = e.Message
	} else if !errors.As(err, &e) {
		msg = err.Error() // a contract validation, before the wire
		status = http.StatusBadRequest
	}
	failWith(w, status, msg, string(code), errorsv1.Reason(err))
}

func failWith(w http.ResponseWriter, status int, msg, code, reason string) {
	reply(w, status, map[string]string{"error": msg, "code": code, "reason": reason})
}

func (h *Hub) serverPlacement(w http.ResponseWriter, r *http.Request, id int64) {
	var req creatorv1.SetServerPlacement
	if !decode(w, r, &req) {
		return
	}
	if req.Paused == nil && req.Capacity == nil && req.Role == nil && req.Tags == nil && req.AcceptUntagged == nil {
		fail(w, http.StatusBadRequest, "server policy is required")
		return
	}
	req.Server = r.PathValue("id")
	req.Operator = console.User(id)
	h.answer(w, func() (any, error) {
		return h.cfg.Console.AdminServerPlacement(r.Context(), req)
	})
}
