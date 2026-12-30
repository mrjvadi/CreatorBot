package hub

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"slices"
	"strconv"

	"github.com/mrjvadi/panel/internal/console"
	"github.com/mrjvadi/panel/internal/session"
	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
	panelv1 "github.com/mrjvadi/platform-contracts/panel/v1"
	walletv1 "github.com/mrjvadi/platform-contracts/wallet/v1"
)

func (h *Hub) canOpenUserPanel(id int64) bool {
	return h.isAdmin(id) && slices.Contains(h.cfg.UserPanelOperators, id)
}

func panelSession(r *http.Request) string {
	cookie, err := r.Cookie(session.Name)
	if err != nil {
		return ""
	}
	digest := sha256.Sum256([]byte(cookie.Value))
	return hex.EncodeToString(digest[:])
}

func adminTargetUser(w http.ResponseWriter, r *http.Request) string {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 || id >= 1<<52 {
		fail(w, http.StatusBadRequest, "invalid Telegram user")
		return ""
	}
	return console.User(id)
}

func (h *Hub) userAdmin(w http.ResponseWriter) (console.AdminUsers, bool) {
	c, ok := h.cfg.Console.(console.AdminUsers)
	if !ok {
		fail(w, http.StatusNotImplemented, "user management is unavailable")
	}
	return c, ok
}

func (h *Hub) adminUsers(w http.ResponseWriter, r *http.Request, _ int64) {
	c, ok := h.userAdmin(w)
	if !ok {
		return
	}
	q, ok := adminQuery(w, r, nil)
	if ok {
		h.answer(w, func() (any, error) { return c.AdminUsers(r.Context(), q) })
	}
}

func (h *Hub) adminUser(w http.ResponseWriter, r *http.Request, operator int64) {
	user := adminTargetUser(w, r)
	if user == "" {
		return
	}
	c, ok := h.userAdmin(w)
	if !ok {
		return
	}
	h.answer(w, func() (any, error) {
		detail, err := c.AdminUser(r.Context(), user)
		if err != nil {
			return nil, err
		}
		view := struct {
			creatorv1.AdminUserDetail
			Balance      *walletv1.BalanceReply `json:"balance,omitempty"`
			CanOpenPanel bool                   `json:"can_open_panel"`
		}{AdminUserDetail: detail, CanOpenPanel: h.canOpenUserPanel(operator)}
		if !slices.Contains(h.permissions(r.Context(), operator), creatorv1.PermFinanceView) {
			return view, nil
		}
		balance, err := h.cfg.Console.Balance(r.Context(), user)
		if err == nil {
			view.Balance = &balance
		} else {
			h.log.Warn("admin user balance unavailable", "user", user, "err", err)
		}
		return view, nil
	})
}

func (h *Hub) adminUserCredit(w http.ResponseWriter, r *http.Request, operator int64) {
	user := adminTargetUser(w, r)
	if user == "" {
		return
	}
	c, ok := h.userAdmin(w)
	if !ok {
		return
	}
	var body struct {
		Amount string `json:"amount_ton"`
		Reason string `json:"reason"`
		Key    string `json:"key"`
	}
	if !decode(w, r, &body) {
		return
	}
	h.answer(w, func() (any, error) {
		return c.AdminUserCredit(r.Context(), creatorv1.AdminUserCreditRequest{
			AdminUserRequest: creatorv1.AdminUserRequest{User: user},
			Operator:         console.User(operator), Key: body.Key, AmountTON: body.Amount, Reason: body.Reason,
		})
	})
}

func (h *Hub) adminUserPanel(w http.ResponseWriter, r *http.Request, operator int64) {
	if !h.canOpenUserPanel(operator) {
		fail(w, http.StatusForbidden, "operator panel access is not enabled")
		return
	}
	user := adminTargetUser(w, r)
	if user == "" {
		return
	}
	c, ok := h.userAdmin(w)
	if !ok {
		return
	}
	var body struct {
		Reason string `json:"reason"`
	}
	if !decode(w, r, &body) {
		return
	}
	instance := r.PathValue("instance")
	h.answer(w, func() (any, error) {
		_, err := c.AdminUserPanel(r.Context(), creatorv1.AdminUserPanelRequest{
			Operator: console.User(operator), Session: panelSession(r), Instance: instance, User: user, Reason: body.Reason,
		})
		if err != nil {
			return nil, err
		}
		return map[string]string{"panel": panelv1.PathFor(instance) + "/"}, nil
	})
}
