package hub

import (
	"net/http"
	"strconv"
	"strings"
	"time"
)

// The pages of the platform's Telegram agent. nilagentd keeps everything; the
// hub lets a platform admin through to the routes listed here and no others.

const (
	agentInstance = "platform-nilagent"
	agentPrefix   = "/api/admin/agent"
	// agentPages is where the agent's own page (the editor of its menu
	// buttons) is reached, beside the pages of the other platform bots.
	agentPages = "/platform-bots/nil"

	agentTime = 30 * time.Second
	// agentCheckTime covers the model, search and browser checks in a row.
	agentCheckTime = time.Minute
	// agentTryTime is a little over the agent's own limit of 3 minutes (a try,
	// or checking a knowledge entry again), so the
	// agent's answer about it arrives.
	agentTryTime = 3*time.Minute + 15*time.Second
	// agentTestTime is over the 30 seconds a provider is given to answer.
	agentTestTime = 45 * time.Second
)

type agentRoute struct {
	method, path string
	limit        time.Duration
}

// agentRoutes is everything of the agent's API the hub passes on.
func agentRoutes() []agentRoute {
	return []agentRoute{
		{"GET", "/status", agentTime},
		{"POST", "/check", agentCheckTime},
		{"GET", "/settings", agentTime},
		{"PUT", "/settings", agentTime},
		{"GET", "/models", agentTime},
		{"POST", "/try", agentTryTime},
		{"GET", "/people", agentTime},
		{"PUT", "/people/{id}", agentTime},
		{"DELETE", "/people/{id}/data", agentTime},
		{"GET", "/runs", agentTime},
		{"GET", "/groups", agentTime},
		{"GET", "/groups/{id}", agentTime},
		{"PUT", "/groups/{id}", agentTime},
		{"DELETE", "/groups/{id}", agentTime},
		{"GET", "/knowledge", agentTime},
		{"GET", "/knowledge/{id}", agentTime},
		{"PUT", "/knowledge/{id}", agentTime},
		{"DELETE", "/knowledge/{id}", agentTime},
		{"POST", "/knowledge/{id}/refresh", agentTryTime},
		{"GET", "/groups/{id}/requests", agentTime},
		{"DELETE", "/groups/{id}/requests/{rid}", agentTime},
		{"GET", "/people/{id}/requests", agentTime},
		{"DELETE", "/people/{id}/requests/{rid}", agentTime},
		{"GET", "/learned", agentTime},
		{"PUT", "/learned/{id}", agentTime},
		{"DELETE", "/learned/{id}", agentTime},
		{"DELETE", "/learned", agentTime},
		{"GET", "/providers", agentTime},
		{"POST", "/providers", agentTime},
		{"PUT", "/providers/{id}", agentTime},
		{"DELETE", "/providers/{id}", agentTime},
		{"POST", "/providers/{id}/test", agentTestTime},
	}
}

func (h *Hub) mountAgent() {
	h.mux.HandleFunc("/muse/v1/workspace", h.museStatus)
	h.mux.HandleFunc("/muse/v1/policy", h.museStatus)
	h.mux.HandleFunc("/muse/v1/chat", h.museStatus)
	h.mux.HandleFunc("/muse/v1/status", h.museStatus)
	h.mux.HandleFunc(agentPages+"/", func(w http.ResponseWriter, r *http.Request) {
		if h.user(r) == 0 {
			if _, ok := h.requireLogin(w, r); !ok {
				return
			}
		}
		h.operatorOnly(h.agentPage)(w, r)
	})
	for _, route := range agentRoutes() {
		h.mux.HandleFunc(route.method+" "+agentPrefix+route.path, h.operatorOnly(h.agentProxy(route.limit)))
	}
}

func (h *Hub) agentProxy(limit time.Duration) func(http.ResponseWriter, *http.Request, int64) {
	return func(w http.ResponseWriter, r *http.Request, operator int64) {
		if h.cfg.AgentURL == nil {
			fail(w, http.StatusServiceUnavailable, "the agent is not configured")
			return
		}
		path := strings.TrimPrefix(r.URL.Path, agentPrefix)
		for _, name := range []string{"id", "rid"} {
			if v := r.PathValue(name); v != "" {
				if _, err := strconv.ParseInt(v, 10, 64); err != nil {
					fail(w, http.StatusNotFound, "no such endpoint")
					return
				}
			}
		}
		r, cancel := within(r, limit)
		defer cancel()
		h.proxySigned(w, r, operator, signedService{
			name: "nilagent", target: h.cfg.AgentURL, instance: agentInstance,
			path: "/api" + path, prefix: agentPrefix,
			down: "the agent service is not reachable right now",
		})
	}
}

// agentPage passes a request of the agent's own app on; the agent verifies the
// signed operator and its own admin list again.
func (h *Hub) agentPage(w http.ResponseWriter, r *http.Request, operator int64) {
	if h.cfg.AgentURL == nil {
		fail(w, http.StatusServiceUnavailable, "the agent is not configured")
		return
	}
	r, cancel := within(r, agentTime)
	defer cancel()
	h.proxySigned(w, r, operator, signedService{
		name: "nilagent", target: h.cfg.AgentURL, instance: agentInstance,
		path: strings.TrimPrefix(r.URL.Path, agentPages), prefix: agentPages,
		down: "the agent service is not reachable right now",
	})
}
