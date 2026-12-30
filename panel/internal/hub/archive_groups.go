package hub

import (
	"net/http"
	"strings"
	"unicode/utf8"

	archivev1 "github.com/mrjvadi/platform-contracts/archive/v1"

	"github.com/mrjvadi/panel/internal/console"
)

// The shared archive by title: the review queue and the catalog with every
// season, episode and quality of a title under one entry. A group is named by
// its key in the body, never in the path: keys carry «|» and any script.

func (h *Hub) mountArchiveGroups(admin func(func(http.ResponseWriter, *http.Request, int64)) http.HandlerFunc) {
	const base = "/api/admin/archive"
	h.mux.HandleFunc("GET "+base+"/review-groups", admin(h.archiveReviewGroups))
	h.mux.HandleFunc("POST "+base+"/review-groups/fix", admin(h.archiveGroupFix))
	h.mux.HandleFunc("POST "+base+"/review-groups/approve", admin(h.archiveGroupDecide(true)))
	h.mux.HandleFunc("POST "+base+"/review-groups/reject", admin(h.archiveGroupDecide(false)))
	h.mux.HandleFunc("GET "+base+"/asset-groups", admin(h.archiveAssetGroups))
}

func (h *Hub) archiveReviewGroups(w http.ResponseWriter, r *http.Request, op int64) {
	req := archivev1.ReviewGroupsRequest{Admin: asActor(op), Paging: paging(r)}
	h.archive(w, func(a console.ArchiveAdmin) (any, error) {
		l, err := a.ArchiveReviewGroups(r.Context(), req)
		if err != nil {
			return nil, err
		}
		if l.Groups == nil {
			l.Groups = []archivev1.ReviewGroup{}
		}
		return l, nil
	})
}

func (h *Hub) archiveGroupFix(w http.ResponseWriter, r *http.Request, op int64) {
	var body struct {
		GroupKey  string `json:"group_key"`
		Title     string `json:"title"`
		Kind      string `json:"kind"`
		Year      int    `json:"year"`
		ClearYear bool   `json:"clear_year"`
	}
	if !decode(w, r, &body) {
		return
	}
	req := archivev1.GroupFixRequest{Admin: asActor(op), GroupKey: body.GroupKey, Title: strings.TrimSpace(body.Title),
		Kind: body.Kind, Year: body.Year, ClearYear: body.ClearYear}
	if err := req.Validate(); err != nil {
		badField(w, "bad_meta", err.Error())
		return
	}
	h.archive(w, func(a console.ArchiveAdmin) (any, error) { return a.ArchiveGroupFix(r.Context(), req) })
}

func (h *Hub) archiveGroupDecide(approve bool) func(http.ResponseWriter, *http.Request, int64) {
	return func(w http.ResponseWriter, r *http.Request, op int64) {
		var body struct {
			GroupKey string  `json:"group_key"`
			ItemIDs  []int64 `json:"item_ids"`
			All      bool    `json:"all"`
		}
		if !decode(w, r, &body) {
			return
		}
		req := archivev1.GroupDecideRequest{Admin: asActor(op), GroupKey: body.GroupKey, ItemIDs: body.ItemIDs, All: body.All}
		if err := req.Validate(); err != nil {
			badField(w, "bad_selection", err.Error())
			return
		}
		h.archive(w, func(a console.ArchiveAdmin) (any, error) {
			if approve {
				return a.ArchiveGroupApprove(r.Context(), req)
			}
			return a.ArchiveGroupReject(r.Context(), req)
		})
	}
}

func (h *Hub) archiveAssetGroups(w http.ResponseWriter, r *http.Request, op int64) {
	q := r.URL.Query()
	req := archivev1.AssetGroupsRequest{Admin: asActor(op), Paging: paging(r), Query: strings.TrimSpace(q.Get("q")), State: q.Get("state")}
	if utf8.RuneCountInString(req.Query) > 100 {
		badField(w, "bad_query", "the search is too long")
		return
	}
	if err := req.Validate(); err != nil {
		badField(w, "bad_state", err.Error())
		return
	}
	h.archive(w, func(a console.ArchiveAdmin) (any, error) {
		l, err := a.ArchiveAssetGroups(r.Context(), req)
		if err != nil {
			return nil, err
		}
		if l.Groups == nil {
			l.Groups = []archivev1.AssetGroup{}
		}
		return l, nil
	})
}
