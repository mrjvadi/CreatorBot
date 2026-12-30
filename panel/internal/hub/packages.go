package hub

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"

	"github.com/mrjvadi/panel/internal/console"
	"github.com/mrjvadi/panel/internal/telegram"
)

// Resource packages (creator/PACKAGES.md). Like every customer route, the
// person is the session's; a bot token is checked with Telegram's getMe here
// (as at purchase) and goes to creator only inside the settings, never into a
// log or an error. Creator owns every rule: quota, product, expiry, servers.

func (h *Hub) packagesAPI(w http.ResponseWriter) (console.Packages, bool) {
	c, ok := h.cfg.Console.(console.Packages)
	if !ok {
		fail(w, http.StatusServiceUnavailable, "packages are not configured")
	}
	return c, ok
}

func (h *Hub) mountPackages(need, admin func(func(http.ResponseWriter, *http.Request, int64)) http.HandlerFunc) {
	h.mux.HandleFunc("GET /api/packages/catalog", need(func(w http.ResponseWriter, r *http.Request, _ int64) {
		if c, ok := h.packagesAPI(w); ok {
			h.answer(w, func() (any, error) { return c.PackageCatalog(r.Context()) })
		}
	}))
	h.mux.HandleFunc("GET /api/packages", need(func(w http.ResponseWriter, r *http.Request, id int64) {
		if c, ok := h.packagesAPI(w); ok {
			h.answer(w, func() (any, error) { return c.Packages(r.Context(), console.User(id)) })
		}
	}))
	h.mux.HandleFunc("POST /api/packages", need(h.buyPackage))
	h.mux.HandleFunc("POST /api/packages/{id}/renew", need(h.renewPackage))
	h.mux.HandleFunc("POST /api/packages/{id}/renewal/{action}", need(h.packageRenewal))
	h.mux.HandleFunc("POST /api/packages/{id}/bots", need(h.createPackageBot))
	h.mux.HandleFunc("POST /api/package-bots/{id}/remove", need(h.removePackageBot))

	h.mux.HandleFunc("GET /api/admin/package-plans", admin(func(w http.ResponseWriter, r *http.Request, _ int64) {
		if c, ok := h.packagesAPI(w); ok {
			h.answer(w, func() (any, error) { return c.AdminPackagePlans(r.Context()) })
		}
	}))
	h.mux.HandleFunc("POST /api/admin/package-plans", admin(func(w http.ResponseWriter, r *http.Request, _ int64) {
		var req creatorv1.AdminPackagePlanCreate
		if !decode(w, r, &req) {
			return
		}
		if c, ok := h.packagesAPI(w); ok {
			h.answer(w, func() (any, error) { return c.AdminPackagePlanCreate(r.Context(), req) })
		}
	}))
	h.mux.HandleFunc("GET /api/admin/users/{id}/packages", admin(func(w http.ResponseWriter, r *http.Request, _ int64) {
		user := adminTargetUser(w, r)
		if user == "" {
			return
		}
		if c, ok := h.packagesAPI(w); ok {
			h.answer(w, func() (any, error) { return c.AdminUserPackages(r.Context(), user) })
		}
	}))
}

func (h *Hub) buyPackage(w http.ResponseWriter, r *http.Request, id int64) {
	var req struct {
		Plan string `json:"plan"`
		Key  string `json:"key"`
	}
	if !decode(w, r, &req) {
		return
	}
	if req.Plan == "" || req.Key == "" || len(req.Key) > 200 {
		fail(w, http.StatusBadRequest, "plan and key are required")
		return
	}
	if c, ok := h.packagesAPI(w); ok {
		h.answer(w, func() (any, error) {
			return c.PackageBuy(r.Context(), creatorv1.PackageBuyRequest{User: console.User(id), Plan: req.Plan, Key: req.Key})
		})
	}
}

func (h *Hub) renewPackage(w http.ResponseWriter, r *http.Request, id int64) {
	var req struct {
		Key string `json:"key"`
	}
	if !decode(w, r, &req) {
		return
	}
	if req.Key == "" || len(req.Key) > 200 {
		fail(w, http.StatusBadRequest, "key is required")
		return
	}
	if c, ok := h.packagesAPI(w); ok {
		h.answer(w, func() (any, error) {
			return c.PackageRenew(r.Context(), creatorv1.PackageRef{User: console.User(id), Package: r.PathValue("id"), Key: req.Key})
		})
	}
}

func (h *Hub) packageRenewal(w http.ResponseWriter, r *http.Request, id int64) {
	action := r.PathValue("action")
	if action != "cancel" && action != "resume" {
		fail(w, http.StatusNotFound, "unknown action")
		return
	}
	if c, ok := h.packagesAPI(w); ok {
		h.answer(w, func() (any, error) {
			return c.PackageRenewal(r.Context(), creatorv1.PackageRef{User: console.User(id), Package: r.PathValue("id")}, action == "cancel")
		})
	}
}

func (h *Hub) createPackageBot(w http.ResponseWriter, r *http.Request, id int64) {
	var req struct {
		Product  string `json:"product"`
		Title    string `json:"title"`
		BotToken string `json:"bot_token"`
		Key      string `json:"key"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 8<<10)
	if !decode(w, r, &req) {
		return
	}
	req.BotToken = strings.TrimSpace(req.BotToken)
	switch {
	case req.Product == "" || req.Key == "" || len(req.Key) > 200:
		fail(w, http.StatusBadRequest, "product and key are required")
		return
	case !telegram.LooksLikeToken(req.BotToken):
		failWith(w, http.StatusBadRequest, "That does not look like a bot token", "invalid_argument", "bad_token")
		return
	case h.cfg.Telegram == nil:
		fail(w, http.StatusServiceUnavailable, "token check is not configured")
		return
	}
	c, ok := h.packagesAPI(w)
	if !ok {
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
		return c.PackageBotCreate(r.Context(), creatorv1.PackageBotRequest{User: console.User(id), Package: r.PathValue("id"),
			Product: req.Product, Title: title, Username: me.Username, Settings: settings, Key: req.Key})
	})
}

// removePackageBot removes a bot from its package. The body repeats the bot's
// @username: the confirmation names the bot, and creator checks it.
func (h *Hub) removePackageBot(w http.ResponseWriter, r *http.Request, id int64) {
	var req struct {
		Username string `json:"username"`
	}
	if !decode(w, r, &req) {
		return
	}
	if c, ok := h.packagesAPI(w); ok {
		h.answer(w, func() (any, error) {
			return c.PackageBotRemove(r.Context(), creatorv1.PackageBotRemoveRequest{User: console.User(id),
				Instance: r.PathValue("id"), Username: req.Username})
		})
	}
}
