package hub

import (
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	archivev1 "github.com/mrjvadi/platform-contracts/archive/v1"

	"github.com/mrjvadi/panel/internal/console"
)

// Pipeline items, the review queue and the catalog of the shared archive.

const maxArchiveReason = 200

var (
	archiveReasonRe = regexp.MustCompile(`^[a-z0-9_]{1,64}$`)
	archiveStates   = map[string]bool{
		archivev1.ItemQueued: true, archivev1.ItemFetching: true, archivev1.ItemReview: true, archivev1.ItemReady: true,
		archivev1.ItemPublished: true, archivev1.ItemSkipped: true, archivev1.ItemProtected: true,
		archivev1.ItemDuplicate: true, archivev1.ItemFailed: true, archivev1.ItemUncertain: true, archivev1.ItemRejected: true,
	}
)

func (h *Hub) mountArchiveItems(admin func(func(http.ResponseWriter, *http.Request, int64)) http.HandlerFunc) {
	const base = "/api/admin/archive"
	h.mux.HandleFunc("GET "+base+"/items", admin(h.archiveItems))
	h.mux.HandleFunc("POST "+base+"/items/{id}/retry", admin(h.archiveItemAct("retry")))
	h.mux.HandleFunc("POST "+base+"/items/reprocess", admin(h.archiveReprocess))
	h.mux.HandleFunc("GET "+base+"/reviews", admin(h.archiveReviews))
	h.mux.HandleFunc("POST "+base+"/reviews/{id}/fix", admin(h.archiveReviewFix))
	h.mux.HandleFunc("POST "+base+"/reviews/{id}/approve", admin(h.archiveItemAct("approve")))
	h.mux.HandleFunc("POST "+base+"/reviews/{id}/reject", admin(h.archiveItemAct("reject")))
	h.mux.HandleFunc("GET "+base+"/assets", admin(h.archiveAssets))
	h.mux.HandleFunc("POST "+base+"/assets/withdraw", admin(h.archiveWithdraw))
}

func paging(r *http.Request) archivev1.Paging {
	limit, offset := page(r)
	return archivev1.Paging{Limit: limit, Offset: offset}
}

// noNilItems answers [] and not null, so the page never has to guess.
func noNilItems(l archivev1.ItemsReply, err error) (any, error) {
	if err != nil {
		return nil, err
	}
	if l.Items == nil {
		l.Items = []archivev1.PipelineItem{}
	}
	return l, nil
}

func (h *Hub) archiveItems(w http.ResponseWriter, r *http.Request, op int64) {
	q := r.URL.Query()
	req := archivev1.ItemsRequest{Admin: asActor(op), Paging: paging(r), State: strings.TrimSpace(q.Get("state")), Reason: strings.TrimSpace(q.Get("reason"))}
	if req.State != "" && !archiveStates[req.State] {
		badField(w, "bad_state", "unknown state")
		return
	}
	if req.Reason != "" && !archiveReasonRe.MatchString(req.Reason) {
		badField(w, "bad_reason", "bad reason")
		return
	}
	if s := q.Get("source"); s != "" {
		id, err := strconv.ParseInt(s, 10, 64)
		if err != nil || id <= 0 {
			badField(w, "bad_source", "bad source")
			return
		}
		req.SourceID = id
	}
	h.archive(w, func(a console.ArchiveAdmin) (any, error) { return noNilItems(a.ArchiveItems(r.Context(), req)) })
}

func (h *Hub) archiveReviews(w http.ResponseWriter, r *http.Request, op int64) {
	req := archivev1.ReviewsRequest{Admin: asActor(op), Paging: paging(r)}
	h.archive(w, func(a console.ArchiveAdmin) (any, error) { return noNilItems(a.ArchiveReviews(r.Context(), req)) })
}

// archiveItemAct is retry, approve and reject: one item, no body.
func (h *Hub) archiveItemAct(act string) func(http.ResponseWriter, *http.Request, int64) {
	return func(w http.ResponseWriter, r *http.Request, op int64) {
		id, ok := positiveID(w, r, "id")
		if !ok {
			return
		}
		req := archivev1.ItemRequest{Admin: asActor(op), ItemID: id}
		h.archive(w, func(a console.ArchiveAdmin) (any, error) {
			switch act {
			case "retry":
				return a.ArchiveItemRetry(r.Context(), req)
			case "approve":
				return a.ArchiveReviewApprove(r.Context(), req)
			default:
				return a.ArchiveReviewReject(r.Context(), req)
			}
		})
	}
}

// archiveReprocess queues the posts skipped as having no file or bot link to be
// read again, of one source or of all. The service only reads them; nothing that
// was forwarded is repeated, so a second click queues nothing more.
func (h *Hub) archiveReprocess(w http.ResponseWriter, r *http.Request, op int64) {
	var body struct {
		SourceID int64 `json:"source_id"`
	}
	if !decode(w, r, &body) {
		return
	}
	req := archivev1.ReprocessRequest{Admin: asActor(op), SourceID: body.SourceID}
	if err := req.Validate(); err != nil {
		badField(w, "bad_source", err.Error())
		return
	}
	h.archive(w, func(a console.ArchiveAdmin) (any, error) { return a.ArchiveItemsReprocess(r.Context(), req) })
}

func (h *Hub) archiveReviewFix(w http.ResponseWriter, r *http.Request, op int64) {
	id, ok := positiveID(w, r, "id")
	if !ok {
		return
	}
	var body struct {
		Meta archivev1.Metadata `json:"meta"`
	}
	if !decode(w, r, &body) {
		return
	}
	body.Meta.Title = strings.TrimSpace(body.Meta.Title)
	body.Meta.Quality = strings.TrimSpace(body.Meta.Quality)
	req := archivev1.ReviewFixRequest{Admin: asActor(op), ItemID: id, Meta: body.Meta}
	if err := req.Validate(); err != nil {
		badField(w, "bad_meta", err.Error())
		return
	}
	h.archive(w, func(a console.ArchiveAdmin) (any, error) { return a.ArchiveReviewFix(r.Context(), req) })
}

func (h *Hub) archiveAssets(w http.ResponseWriter, r *http.Request, op int64) {
	q := r.URL.Query()
	req := archivev1.AssetsRequest{Admin: asActor(op), Paging: paging(r), Query: strings.TrimSpace(q.Get("q")), State: q.Get("state")}
	if req.State != "" && req.State != archivev1.StatePublished && req.State != archivev1.StateWithdrawn {
		badField(w, "bad_state", "unknown state")
		return
	}
	if utf8.RuneCountInString(req.Query) > 100 {
		badField(w, "bad_query", "the search is too long")
		return
	}
	h.archive(w, func(a console.ArchiveAdmin) (any, error) {
		l, err := a.ArchiveAssets(r.Context(), req)
		if err != nil {
			return nil, err
		}
		if l.Items == nil {
			l.Items = []archivev1.Item{}
		}
		return l, nil
	})
}

func (h *Hub) archiveWithdraw(w http.ResponseWriter, r *http.Request, op int64) {
	var body struct {
		Asset  string `json:"asset"`
		Reason string `json:"reason"`
	}
	if !decode(w, r, &body) {
		return
	}
	body.Asset, body.Reason = strings.TrimSpace(body.Asset), strings.TrimSpace(body.Reason)
	if body.Reason == "" {
		badField(w, "reason_required", "a withdrawal needs a reason")
		return
	}
	if utf8.RuneCountInString(body.Reason) > maxArchiveReason || len(body.Asset) > 128 {
		badField(w, "bad_note", "the reason is too long (200 characters at most)")
		return
	}
	req := archivev1.WithdrawRequest{Admin: asActor(op), Asset: body.Asset, Reason: body.Reason}
	if err := req.Validate(); err != nil {
		badField(w, "bad_asset", err.Error())
		return
	}
	h.archive(w, func(a console.ArchiveAdmin) (any, error) { return a.ArchiveWithdraw(r.Context(), req) })
}
