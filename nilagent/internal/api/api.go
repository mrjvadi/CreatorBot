// Package api is what the platform's panel reads and changes. Every request
// needs the hub's signed identity for this instance and an id of
// PLATFORM_ADMINS. No message text passes through it, except the one an
// operator tries.
package api

import (
	"context"
	"crypto/ed25519"
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/mrjvadi/products/kit/panelapi"

	"github.com/mrjvadi/nilagent/internal/agent"
	"github.com/mrjvadi/nilagent/internal/bank"
	"github.com/mrjvadi/nilagent/internal/leak"
	"github.com/mrjvadi/nilagent/internal/probe"
	"github.com/mrjvadi/nilagent/internal/providers"
	"github.com/mrjvadi/nilagent/internal/settings"
	"github.com/mrjvadi/nilagent/internal/store"
	"github.com/mrjvadi/nilagent/internal/tools"
	"github.com/mrjvadi/nilagent/internal/transfer"
)

// Instance is the name the hub signs for this service's pages.
const Instance = "platform-nilagent"

// Models lists what the model endpoint offers.
type Models interface {
	Models(ctx context.Context) ([]string, error)
}

// API serves the panel.
type API struct {
	// MuseToken grants read-only aggregate status; independent from panel identity.
	MuseToken  string
	MuseEditor string
	Store      *store.Store
	Settings   func(context.Context) (settings.Settings, error)
	Model      agent.Model
	// Quota says since when the model's limit is reached; nil when nothing does.
	Quota  interface{ Since() time.Time }
	Models Models
	Tools  *tools.Box
	// Bank is the knowledge bank; nil when there is none.
	Bank  *bank.Bank
	Probe *probe.Probe
	// Identity is the bot's name, and why Telegram could not be asked.
	Identity func() (username string, ok bool, failure string)
	// ReadsAll reports whether Telegram's privacy mode is off.
	ReadsAll func() bool
	Leaks    *leak.Filter
	// Providers are the model services of the panel; Links are people's public
	// links, nil without a CDN.
	Providers *providers.Set
	Links     *transfer.Links
	Key       ed25519.PublicKey
	Admins    []int64
	Zone      *time.Location
	Now       func() time.Time
	Log       *slog.Logger

	// Buttons mounts the editor of the bot's fixed menus; nil without one.
	Buttons func(*http.ServeMux) error
	// Pages is the built app of that editor; nil without one.
	Pages fs.FS

	trying chan struct{}
}

var errNotAdmin = errors.New("api: not a platform admin")

// Handler is the whole API under /api, behind the identity check.
func (a *API) Handler() http.Handler {
	a.trying = make(chan struct{}, 2)
	m := http.NewServeMux()
	m.HandleFunc("GET /api/status", a.status)
	m.HandleFunc("POST /api/check", a.check)
	m.HandleFunc("GET /api/settings", a.getSettings)
	m.HandleFunc("PUT /api/settings", a.putSettings)
	m.HandleFunc("GET /api/models", a.models)
	m.HandleFunc("POST /api/try", a.try)
	m.HandleFunc("GET /api/people", a.people)
	m.HandleFunc("PUT /api/people/{id}", a.putPerson)
	m.HandleFunc("DELETE /api/people/{id}/data", a.erase)
	m.HandleFunc("GET /api/runs", a.runs)
	m.HandleFunc("GET /api/groups", a.groups)
	m.HandleFunc("GET /api/groups/{id}", a.group)
	m.HandleFunc("PUT /api/groups/{id}", a.putGroup)
	m.HandleFunc("DELETE /api/groups/{id}", a.deleteGroup)
	m.HandleFunc("GET /api/knowledge", a.knowledge)
	m.HandleFunc("GET /api/knowledge/{id}", a.entry)
	m.HandleFunc("PUT /api/knowledge/{id}", a.putEntry)
	m.HandleFunc("DELETE /api/knowledge/{id}", a.deleteEntry)
	m.HandleFunc("POST /api/knowledge/{id}/refresh", a.refreshEntry)
	m.HandleFunc("GET /api/groups/{id}/requests", a.listRequests(ofGroup))
	m.HandleFunc("DELETE /api/groups/{id}/requests/{rid}", a.removeRequest(ofGroup))
	m.HandleFunc("GET /api/people/{id}/requests", a.listRequests(ofPerson))
	m.HandleFunc("DELETE /api/people/{id}/requests/{rid}", a.removeRequest(ofPerson))
	m.HandleFunc("GET /api/learned", a.listLearned)
	m.HandleFunc("PUT /api/learned/{id}", a.putLearned)
	m.HandleFunc("DELETE /api/learned/{id}", a.deleteLearned)
	m.HandleFunc("DELETE /api/learned", a.deleteAllLearned)
	if a.Providers != nil {
		m.HandleFunc("GET /api/providers", a.listProviders)
		m.HandleFunc("POST /api/providers", a.postProvider)
		m.HandleFunc("PUT /api/providers/{id}", a.putProvider)
		m.HandleFunc("DELETE /api/providers/{id}", a.deleteProvider)
		m.HandleFunc("POST /api/providers/{id}/test", a.testProvider)
	}
	if a.Buttons != nil {
		if err := a.Buttons(m); err != nil {
			a.Log.Error("button editor not served", "err", err)
		}
	}
	a.pages(m)
	return panelapi.Gate[int64]{
		Key: a.Key, Instance: Instance, Now: a.Now, Log: a.Log, Next: m,
		Resolve: func(_ context.Context, id int64) (int64, error) {
			if !slices.Contains(a.Admins, id) {
				return 0, errNotAdmin
			}
			return id, nil
		},
	}
}

// pages serves the app behind the same gate as the API. A path under /api
// that no handler took is still a 404 in JSON.
func (a *API) pages(m *http.ServeMux) {
	unknown := func(w http.ResponseWriter, _ *http.Request) { panelapi.Fail(w, http.StatusNotFound, "not_found") }
	if a.Pages == nil {
		m.HandleFunc("/", unknown)
		return
	}
	files := http.FileServerFS(a.Pages)
	// The app asks who is signed in before it draws anything.
	m.HandleFunc("GET /api/me", func(w http.ResponseWriter, r *http.Request) {
		panelapi.Reply(w, http.StatusOK, map[string]any{"telegram_id": panelapi.From[int64](r), "owner": true,
			"instance": "Nil", "bot_username": "", "perms": map[string]bool{}})
	})
	for _, method := range []string{"GET", "POST", "PUT", "DELETE"} {
		m.HandleFunc(method+" /api/", unknown)
	}
	m.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-cache")
		files.ServeHTTP(w, r)
	})
}

func (a *API) fail(w http.ResponseWriter, what string, err error) {
	a.Log.Warn(what, "err", err)
	panelapi.Fail(w, http.StatusInternalServerError, "internal")
}

// page reads limit and offset.
func page(r *http.Request) (limit, offset int) {
	limit, _ = strconv.Atoi(r.URL.Query().Get("limit"))
	offset, _ = strconv.Atoi(r.URL.Query().Get("offset"))
	if limit <= 0 {
		limit = 50
	}
	return min(limit, 200), min(max(offset, 0), 1_000_000)
}

// person reads the {id} of a route; Telegram people have positive ids.
func person(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, ok := panelapi.PathID(w, r)
	if ok && id < 0 {
		panelapi.Fail(w, http.StatusBadRequest, "bad id")
		return 0, false
	}
	return id, ok
}
