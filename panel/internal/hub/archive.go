package hub

import (
	"net/http"
	"strconv"
	"strings"

	archivev1 "github.com/mrjvadi/platform-contracts/archive/v1"
	tgagentv1 "github.com/mrjvadi/platform-contracts/tgagent/v1"

	"github.com/mrjvadi/panel/internal/console"
)

// The shared media archive, the operator's page. Admin only like every
// /api/admin route. Who acted is always the session's Telegram id, written
// into the request's Actor; a browser field cannot name it. The archive's
// commands replace or set state (they are "retry: safe" in the contract), so
// a repeated click changes nothing the second time and no idempotency key
// travels with them. The service audits what each operator did.

func (h *Hub) mountArchive(admin func(func(http.ResponseWriter, *http.Request, int64)) http.HandlerFunc) {
	const base = "/api/admin/archive"
	h.mux.HandleFunc("GET "+base+"/sources", admin(h.archiveSources))
	h.mux.HandleFunc("POST "+base+"/sources/save", admin(h.archiveSourceSave))
	h.mux.HandleFunc("POST "+base+"/sources/{id}/state", admin(h.archiveSourceState))
	h.mux.HandleFunc("POST "+base+"/sources/{id}/backfill", admin(h.archiveBackfill))
	h.mux.HandleFunc("GET "+base+"/stats", admin(h.archiveStats))
	h.mountArchiveItems(admin)
	h.mountArchiveGroups(admin)
}

// archive runs one call on the archive console, or answers 501 when this
// console has no archive.
func (h *Hub) archive(w http.ResponseWriter, f func(console.ArchiveAdmin) (any, error)) {
	a, ok := h.cfg.Console.(console.ArchiveAdmin)
	if !ok {
		fail(w, http.StatusNotImplemented, "the shared archive is not available")
		return
	}
	h.answer(w, func() (any, error) { return f(a) })
}

func asActor(op int64) archivev1.Admin { return archivev1.Admin{Actor: op} }

// pathID reads a positive number from the path.
func positiveID(w http.ResponseWriter, r *http.Request, name string) (int64, bool) {
	v, err := strconv.ParseInt(r.PathValue(name), 10, 64)
	if err != nil || v <= 0 {
		badField(w, "bad_id", "bad id")
		return 0, false
	}
	return v, true
}

func (h *Hub) archiveSources(w http.ResponseWriter, r *http.Request, op int64) {
	h.archive(w, func(a console.ArchiveAdmin) (any, error) {
		l, err := a.ArchiveSources(r.Context(), archivev1.SourcesRequest{Admin: asActor(op)})
		if err != nil {
			return nil, err
		}
		if l.Sources == nil {
			l.Sources = []archivev1.Source{}
		}
		return l, nil
	})
}

func (h *Hub) archiveSourceSave(w http.ResponseWriter, r *http.Request, op int64) {
	var body struct {
		ID         int64  `json:"id"`
		Handle     string `json:"handle"`
		Account    string `json:"account"`
		RatePerMin int    `json:"rate_per_min"`
	}
	if !decode(w, r, &body) {
		return
	}
	body.Handle, body.Account = strings.TrimSpace(body.Handle), strings.TrimSpace(body.Account)
	if !tgagentv1.ValidAccountName(body.Account) {
		badField(w, "bad_account", "bad account name")
		return
	}
	req := archivev1.SourceSaveRequest{Admin: asActor(op), ID: body.ID, Handle: body.Handle, Account: body.Account, RatePerMin: body.RatePerMin}
	if err := req.Validate(); err != nil {
		badField(w, "bad_source", err.Error())
		return
	}
	h.archive(w, func(a console.ArchiveAdmin) (any, error) { return a.ArchiveSourceSave(r.Context(), req) })
}

func (h *Hub) archiveSourceState(w http.ResponseWriter, r *http.Request, op int64) {
	id, ok := positiveID(w, r, "id")
	if !ok {
		return
	}
	var body struct {
		State string `json:"state"`
	}
	if !decode(w, r, &body) {
		return
	}
	req := archivev1.SourceStateRequest{Admin: asActor(op), ID: id, State: body.State}
	if err := req.Validate(); err != nil {
		badField(w, "bad_state", err.Error())
		return
	}
	h.archive(w, func(a console.ArchiveAdmin) (any, error) { return a.ArchiveSourceState(r.Context(), req) })
}

func (h *Hub) archiveBackfill(w http.ResponseWriter, r *http.Request, op int64) {
	id, ok := positiveID(w, r, "id")
	if !ok {
		return
	}
	var body struct {
		UntilID int64 `json:"until_id"`
		Off     bool  `json:"off"`
	}
	if !decode(w, r, &body) {
		return
	}
	req := archivev1.BackfillRequest{Admin: asActor(op), ID: id, UntilID: body.UntilID, Off: body.Off}
	if err := req.Validate(); err != nil {
		badField(w, "bad_backfill", err.Error())
		return
	}
	h.archive(w, func(a console.ArchiveAdmin) (any, error) { return a.ArchiveBackfill(r.Context(), req) })
}

func (h *Hub) archiveStats(w http.ResponseWriter, r *http.Request, op int64) {
	h.archive(w, func(a console.ArchiveAdmin) (any, error) {
		s, err := a.ArchiveStats(r.Context(), archivev1.StatsRequest{Admin: asActor(op)})
		if err != nil {
			return nil, err
		}
		if s.ByState == nil {
			s.ByState = map[string]int{}
		}
		return s, nil
	})
}
