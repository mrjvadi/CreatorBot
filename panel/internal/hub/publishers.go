package hub

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	adsv1 "github.com/mrjvadi/platform-contracts/ads/v1"
	linkv1 "github.com/mrjvadi/platform-contracts/link/v1"

	"github.com/mrjvadi/panel/internal/console"
)

// Channel and group publishers and the platform-wide verification, through
// the ads service. Operator routes sit under /api/admin/ads and refuse a
// customer; the owner's routes under /api/ads/publisher always act for the
// signed-in person, never for an id the browser names.

func (h *Hub) mountPublishers(need, admin func(func(http.ResponseWriter, *http.Request, int64)) http.HandlerFunc) {
	pub := func(fn func(http.ResponseWriter, *http.Request, console.Publishers, int64)) func(http.ResponseWriter, *http.Request, int64) {
		return func(w http.ResponseWriter, r *http.Request, id int64) {
			p, ok := h.cfg.Ads.(console.Publishers)
			if !ok {
				fail(w, http.StatusServiceUnavailable, "publishers are not configured")
				return
			}
			fn(w, r, p, id)
		}
	}
	op := func(fn func(http.ResponseWriter, *http.Request, console.Publishers, int64)) http.HandlerFunc {
		return admin(pub(fn))
	}
	me := func(fn func(http.ResponseWriter, *http.Request, console.Publishers, int64)) http.HandlerFunc {
		return need(pub(fn))
	}

	h.mux.HandleFunc("GET /api/admin/ads/publishers", op(func(w http.ResponseWriter, r *http.Request, p console.Publishers, _ int64) {
		q := r.URL.Query()
		limit, ok := queryInt(w, q.Get("limit"), "limit")
		if !ok {
			return
		}
		h.answer(w, func() (any, error) {
			return p.PublisherChats(r.Context(), adsv1.PublisherListRequest{
				Kind: q.Get("kind"), State: q.Get("state"), Query: q.Get("q"), Limit: limit, Cursor: q.Get("cursor"),
			})
		})
	}))
	h.mux.HandleFunc("GET /api/admin/ads/publishers/{chat}", op(func(w http.ResponseWriter, r *http.Request, p console.Publishers, _ int64) {
		chat, ok := chatID(w, r)
		if !ok {
			return
		}
		h.answer(w, func() (any, error) { return p.PublisherChat(r.Context(), chat) })
	}))
	h.mux.HandleFunc("POST /api/admin/ads/publishers/{chat}/review", op(func(w http.ResponseWriter, r *http.Request, p console.Publishers, id int64) {
		var req struct {
			Approve bool         `json:"approve"`
			Rate    *adsv1.Money `json:"rate"`
			Note    string       `json:"note"`
		}
		chat, ok := chatID(w, r)
		if !ok || !decode(w, r, &req) {
			return
		}
		h.answer(w, func() (any, error) {
			return p.PublisherReview(r.Context(), adsv1.PublisherDecide{ChatID: chat, Approve: req.Approve, Rate: req.Rate, By: console.User(id), Note: req.Note})
		})
	}))
	h.mux.HandleFunc("POST /api/admin/ads/publishers/{chat}/update", op(func(w http.ResponseWriter, r *http.Request, p console.Publishers, id int64) {
		var req struct {
			Rate     *adsv1.Money `json:"rate"`
			Tier     *string      `json:"tier"`
			Enabled  *bool        `json:"enabled"`
			DailyCap *int         `json:"daily_cap"`
		}
		chat, ok := chatID(w, r)
		if !ok || !decode(w, r, &req) {
			return
		}
		h.answer(w, func() (any, error) {
			return p.PublisherUpdate(r.Context(), adsv1.PublisherUpdate{ChatID: chat, By: console.User(id), Rate: req.Rate, Tier: req.Tier, Enabled: req.Enabled, DailyCap: req.DailyCap})
		})
	}))
	h.mux.HandleFunc("GET /api/admin/ads/publisher-tiers", op(func(w http.ResponseWriter, r *http.Request, p console.Publishers, _ int64) {
		h.answer(w, func() (any, error) { return p.GroupTiers(r.Context()) })
	}))
	h.mux.HandleFunc("POST /api/admin/ads/publisher-tiers", op(func(w http.ResponseWriter, r *http.Request, p console.Publishers, _ int64) {
		var t adsv1.GroupTierTable
		if !decode(w, r, &t) {
			return
		}
		if err := t.Validate(); err != nil {
			fail(w, http.StatusBadRequest, err.Error())
			return
		}
		h.answer(w, func() (any, error) { return p.SaveGroupTiers(r.Context(), t) })
	}))

	h.mux.HandleFunc("GET /api/admin/ads/bans", op(func(w http.ResponseWriter, r *http.Request, p console.Publishers, _ int64) {
		q := r.URL.Query()
		limit, ok := queryInt(w, q.Get("limit"), "limit")
		if !ok {
			return
		}
		h.answer(w, func() (any, error) {
			return p.Bans(r.Context(), adsv1.BansRequest{Target: q.Get("target"), Active: q.Get("active") == "1", Limit: limit, Cursor: q.Get("cursor")})
		})
	}))
	ban := func(lift bool) http.HandlerFunc {
		return op(func(w http.ResponseWriter, r *http.Request, p console.Publishers, id int64) {
			var req struct {
				Target string `json:"target"`
				ID     int64  `json:"id"`
				Reason string `json:"reason"`
				Void   bool   `json:"void"`
			}
			if !decode(w, r, &req) {
				return
			}
			b := adsv1.BanRequest{Target: req.Target, ID: req.ID, By: console.User(id), Reason: req.Reason, Void: req.Void}
			h.answer(w, func() (any, error) {
				if lift {
					return p.Unban(r.Context(), b)
				}
				return p.Ban(r.Context(), b)
			})
		})
	}
	h.mux.HandleFunc("POST /api/admin/ads/ban", ban(false))
	h.mux.HandleFunc("POST /api/admin/ads/unban", ban(true))

	h.mux.HandleFunc("GET /api/admin/ads/verify/source", op(func(w http.ResponseWriter, r *http.Request, p console.Publishers, _ int64) {
		q := r.URL.Query()
		days, ok1 := queryInt(w, q.Get("days"), "days")
		recent, ok2 := queryInt(w, q.Get("recent"), "recent")
		if !ok1 || !ok2 {
			return
		}
		h.answer(w, func() (any, error) {
			return p.VerifySource(r.Context(), adsv1.VerifySourceRequest{Source: q.Get("source"), Days: days, Recent: recent})
		})
	}))
	h.mux.HandleFunc("GET /api/admin/ads/verify/user", op(func(w http.ResponseWriter, r *http.Request, p console.Publishers, _ int64) {
		q := r.URL.Query()
		user, err := strconv.ParseInt(q.Get("user"), 10, 64)
		recent, ok := queryInt(w, q.Get("recent"), "recent")
		if err != nil || user == 0 {
			fail(w, http.StatusBadRequest, "user must be a Telegram id")
			return
		}
		if !ok {
			return
		}
		h.answer(w, func() (any, error) {
			return p.VerifyUser(r.Context(), adsv1.VerifyUserRequest{User: user, Recent: recent})
		})
	}))
	h.mux.HandleFunc("GET /api/admin/ads/audit", op(func(w http.ResponseWriter, r *http.Request, p console.Publishers, _ int64) {
		req, ok := auditQuery(w, r)
		if !ok {
			return
		}
		h.answer(w, func() (any, error) { return p.Audit(r.Context(), req) })
	}))

	// The chat owner. The user is the session's, whatever the body says.
	h.mux.HandleFunc("GET /api/ads/publisher/chats", me(func(w http.ResponseWriter, r *http.Request, p console.Publishers, id int64) {
		h.answer(w, func() (any, error) { return p.MyChats(r.Context(), console.User(id)) })
	}))
	h.mux.HandleFunc("GET /api/ads/publisher/earnings", me(func(w http.ResponseWriter, r *http.Request, p console.Publishers, id int64) {
		h.answer(w, func() (any, error) { return p.MyEarnings(r.Context(), console.User(id)) })
	}))
	h.mux.HandleFunc("POST /api/ads/publisher/chats/{chat}", me(func(w http.ResponseWriter, r *http.Request, p console.Publishers, id int64) {
		var req struct {
			Approval *string          `json:"approval"`
			Windows  *[]linkv1.Window `json:"windows"`
			DailyCap *int             `json:"daily_cap"`
		}
		chat, ok := chatID(w, r)
		if !ok || !decode(w, r, &req) {
			return
		}
		h.answer(w, func() (any, error) {
			return p.MyChatUpdate(r.Context(), adsv1.MyChatUpdate{User: console.User(id), ChatID: chat, Approval: req.Approval, Windows: req.Windows, DailyCap: req.DailyCap})
		})
	}))
}

// chatID reads {chat}: a Telegram chat id, negative for channels and groups.
func chatID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("chat"), 10, 64)
	if err != nil || id == 0 {
		fail(w, http.StatusBadRequest, "chat must be a chat id")
		return 0, false
	}
	return id, true
}

// queryInt reads an optional non-negative number from a query value.
func queryInt(w http.ResponseWriter, v, name string) (int, bool) {
	if v == "" {
		return 0, true
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 0 {
		fail(w, http.StatusBadRequest, name+" must be a non-negative number")
		return 0, false
	}
	return n, true
}

// auditQuery builds an AuditRequest from ?by=&id=&kinds=a,b&from=&to=&limit=&cursor=.
func auditQuery(w http.ResponseWriter, r *http.Request) (adsv1.AuditRequest, bool) {
	q := r.URL.Query()
	req := adsv1.AuditRequest{By: q.Get("by"), Cursor: q.Get("cursor")}
	id, err := strconv.ParseInt(q.Get("id"), 10, 64)
	if err != nil || id == 0 {
		fail(w, http.StatusBadRequest, "id must be a number")
		return req, false
	}
	req.ID = id
	limit, ok := queryInt(w, q.Get("limit"), "limit")
	if !ok {
		return req, false
	}
	req.Limit = limit
	if k := q.Get("kinds"); k != "" {
		req.Kinds = strings.Split(k, ",")
	}
	for name, dst := range map[string]*time.Time{"from": &req.From, "to": &req.To} {
		if v := q.Get(name); v != "" {
			t, err := time.Parse(time.RFC3339, v)
			if err != nil {
				fail(w, http.StatusBadRequest, name+" must be an RFC 3339 time")
				return req, false
			}
			*dst = t
		}
	}
	return req, true
}
