package hub

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"

	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
	monitorv1 "github.com/mrjvadi/platform-contracts/monitor/v1"

	"github.com/mrjvadi/panel/internal/console"
)

// The operator's monitoring pages. monitord keeps the record; the hub passes
// the page's question on and adds nothing up. Test and restart are creator's.

// monitorCheckTime covers creator's check, which may take 15 seconds.
const monitorCheckTime = 20 * time.Second

type monitorHandler func(w http.ResponseWriter, r *http.Request, operator string, m console.MonitorAdmin)

type adminRoute = func(func(http.ResponseWriter, *http.Request, int64)) http.HandlerFunc

func (h *Hub) mountMonitor(admin adminRoute) {
	const base = "/api/admin/monitor"
	route := func(pattern string, fn monitorHandler) {
		h.mux.HandleFunc(pattern, admin(func(w http.ResponseWriter, r *http.Request, id int64) {
			m, ok := h.cfg.Console.(console.MonitorAdmin)
			if !ok {
				fail(w, http.StatusNotImplemented, "monitoring is not available")
				return
			}
			fn(w, r, console.User(id), m)
		}))
	}
	route("GET "+base+"/overview", func(w http.ResponseWriter, r *http.Request, _ string, m console.MonitorAdmin) {
		h.answer(w, func() (any, error) {
			o, err := m.MonitorOverview(r.Context())
			return h.named(r.Context(), m, o, err, overviewBots(o))
		})
	})
	route("GET "+base+"/errors", func(w http.ResponseWriter, r *http.Request, _ string, m console.MonitorAdmin) {
		limit, offset := page(r)
		q := r.URL.Query()
		h.answer(w, func() (any, error) {
			return m.MonitorErrors(r.Context(), monitorv1.ListErrors{
				Status: monitorv1.ErrorStatus(q.Get("status")), Source: q.Get("source"), Limit: limit, Offset: offset,
			})
		})
	})
	route("GET "+base+"/errors/{id}", func(w http.ResponseWriter, r *http.Request, _ string, m console.MonitorAdmin) {
		if id, ok := recordID(w, r); ok {
			h.answer(w, func() (any, error) {
				e, err := m.MonitorError(r.Context(), id)
				return h.named(r.Context(), m, e, err, errorBots(e))
			})
		}
	})
	route("POST "+base+"/errors/{id}/resolve", func(w http.ResponseWriter, r *http.Request, operator string, m console.MonitorAdmin) {
		if id, ok := recordID(w, r); ok {
			h.answer(w, func() (any, error) { return m.MonitorResolve(r.Context(), id, operator) })
		}
	})
	route("GET "+base+"/actions", func(w http.ResponseWriter, r *http.Request, _ string, m console.MonitorAdmin) {
		limit, offset := page(r)
		h.answer(w, func() (any, error) {
			list, err := m.MonitorActions(r.Context(), limit, offset)
			return h.named(r.Context(), m, list, err, actionBots(list))
		})
	})
	route("POST "+base+"/services/{name}/forget", func(w http.ResponseWriter, r *http.Request, operator string, m console.MonitorAdmin) {
		h.answer(w, func() (any, error) { return m.MonitorForget(r.Context(), r.PathValue("name"), operator) })
	})
	h.mountMonitorAlerts(route, base)
	h.mountMonitorBot(route, base)
	h.mountMonitorRestart(admin)
	h.mountMonitorSettings(route, base)
}

func (h *Hub) mountMonitorAlerts(route func(string, monitorHandler), base string) {
	route("GET "+base+"/alerts", func(w http.ResponseWriter, r *http.Request, _ string, m console.MonitorAdmin) {
		limit, offset := page(r)
		h.answer(w, func() (any, error) {
			list, err := m.MonitorAlerts(r.Context(), monitorv1.ListAlerts{OpenOnly: r.URL.Query().Get("open") == "1", Limit: limit, Offset: offset})
			return h.named(r.Context(), m, list, err, alertBots(list))
		})
	})
	route("POST "+base+"/alerts/{id}/ack", func(w http.ResponseWriter, r *http.Request, operator string, m console.MonitorAdmin) {
		if id, ok := recordID(w, r); ok {
			h.answer(w, func() (any, error) { return m.MonitorAck(r.Context(), id, operator) })
		}
	})
	route("POST "+base+"/alerts/{id}/mute", func(w http.ResponseWriter, r *http.Request, operator string, m console.MonitorAdmin) {
		id, ok := recordID(w, r)
		var body struct {
			Hours *int `json:"hours"`
		}
		if !ok || !decode(w, r, &body) {
			return
		}
		if body.Hours == nil {
			fail(w, http.StatusBadRequest, "hours is required")
			return
		}
		h.answer(w, func() (any, error) { return m.MonitorMute(r.Context(), id, *body.Hours, operator) })
	})
}

func (h *Hub) mountMonitorBot(route func(string, monitorHandler), base string) {
	route("GET "+base+"/bots/{instance}", func(w http.ResponseWriter, r *http.Request, _ string, m console.MonitorAdmin) {
		h.answer(w, func() (any, error) {
			bot, err := m.MonitorBot(r.Context(), r.PathValue("instance"))
			return h.named(r.Context(), m, bot, err, []string{r.PathValue("instance")})
		})
	})
	route("POST "+base+"/bots/{instance}/check", func(w http.ResponseWriter, r *http.Request, _ string, m console.MonitorAdmin) {
		ctx, cancel := context.WithTimeout(r.Context(), monitorCheckTime)
		defer cancel()
		h.answer(w, func() (any, error) { return m.CheckInstance(ctx, r.PathValue("instance")) })
	})
}

// restartRoute is the panel's pattern for a restart. creator writes the audit
// line (bot.restart), so the gate writes none.
const restartRoute = "POST /api/admin/monitor/bots/{instance}/restart"

func (h *Hub) mountMonitorRestart(admin adminRoute) {
	h.mux.HandleFunc(restartRoute, admin(func(w http.ResponseWriter, r *http.Request, id int64) {
		m, ok := h.cfg.Console.(console.MonitorAdmin)
		if !ok {
			fail(w, http.StatusNotImplemented, "monitoring is not available")
			return
		}
		h.answer(w, func() (any, error) {
			i, err := m.RestartInstance(r.Context(), r.PathValue("instance"), console.User(id))
			if unanswered(err) {
				// creator never answered, so its own line may not exist.
				h.record(r, id, restartRoute, map[string]any{"reached": false})
			}
			if err != nil {
				return nil, err
			}
			return toView(i), nil
		})
	}))
}

// unanswered reports a request that got no reply: only a failure of the bus
// carries a cause, a refusal creator sent has none.
func unanswered(err error) bool {
	var e *errorsv1.Error
	return err != nil && (!errors.As(err, &e) || e.Unwrap() != nil)
}

func (h *Hub) mountMonitorSettings(route func(string, monitorHandler), base string) {
	route("GET "+base+"/settings", func(w http.ResponseWriter, r *http.Request, _ string, m console.MonitorAdmin) {
		h.answer(w, func() (any, error) { return m.MonitorSettings(r.Context()) })
	})
	route("POST "+base+"/switches/{key}", func(w http.ResponseWriter, r *http.Request, operator string, m console.MonitorAdmin) {
		var body struct {
			Enabled *bool `json:"enabled"`
		}
		if !decode(w, r, &body) {
			return
		}
		if body.Enabled == nil {
			fail(w, http.StatusBadRequest, "enabled is required")
			return
		}
		h.answer(w, func() (any, error) {
			return m.SetMonitorSwitch(r.Context(), r.PathValue("key"), *body.Enabled, operator)
		})
	})
	route("GET "+base+"/recipients", func(w http.ResponseWriter, r *http.Request, _ string, m console.MonitorAdmin) {
		h.answer(w, func() (any, error) { return m.MonitorRecipients(r.Context()) })
	})
	route("POST "+base+"/recipients", func(w http.ResponseWriter, r *http.Request, operator string, m console.MonitorAdmin) {
		var body monitorv1.Recipients
		if !decode(w, r, &body) {
			return
		}
		h.answer(w, func() (any, error) { return m.SetMonitorRecipients(r.Context(), body, operator) })
	})
}

// recordID reads a numbered record's id from the path.
func recordID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		fail(w, http.StatusBadRequest, "bad id")
		return 0, false
	}
	return id, true
}
